// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"slices"
	"strings"

	"github.com/novabyte/migrasql/internal/parse"
)

type kind int

const (
	kindWord kind = iota // an unquoted word, which may be a keyword
	kindQuoted
	kindString
	kindNumber // a number, or a parameter such as $1
	kindOperator
	kindOpen
	kindClose
	kindComma
	kindSemicolon // inside a routine body
	kindPunct     // any other character, such as . [ ] or $
	kindHint
	kindLineComment
	kindBlockComment
)

// gap says what may separate an atom from the one before it. It is decided
// once, from the input, so that formatting the output again decides the same.
type gap int

const (
	// gapAny is a space or a line break, as the layout chooses, or nothing
	// where the atoms can't run together: after an opening parenthesis, a
	// comma or a semicolon, and before a closing parenthesis.
	gapAny gap = iota
	// gapNone is nothing: the atoms touch in the input, and would read
	// differently apart, as in count(*) or a.b.
	gapNone
	// gapSpace is one space, never a line break and never nothing.
	gapSpace
	// gapLine is a line break.
	gapLine
)

// atom is the unit of layout: one token, or several adjacent tokens which
// must stay together, such as the digits of a number or the characters of an
// operator.
type atom struct {
	kind kind
	text string
	// word is the upper case form of an unquoted word, for matching.
	word string
	// keyword means the word is a keyword where it is.
	keyword bool
	gap     gap
	// pos is the index of the atom in its statement.
	pos int
	// start and end are the byte offsets of the atom in the input.
	start, end int
}

func (a *atom) is(word string) bool {
	return a.kind == kindWord && a.word == word
}

func (a *atom) isComment() bool {
	return a.kind == kindLineComment || a.kind == kindBlockComment
}

func (a *atom) glued() bool {
	return a.gap == gapNone
}

// trailingComment reports whether a is a comment on the line of the atom
// before it.
func (a *atom) trailingComment() bool {
	return a.isComment() && a.gap != gapLine
}

// lineSensitive reports whether a would read differently at the start of a
// line: a '#' followed by whitespace there starts a MySQL comment, and a '\'
// followed by letters a psql meta-command. Such an atom is never put at the
// start of a line.
func lineSensitive(a *atom) bool {
	return (a.kind == kindOperator || a.kind == kindPunct) && (a.text[0] == '#' || a.text[0] == '\\')
}

// operatorChars are the characters PostgreSQL and MySQL build operators
// from, plus ':' for "::" and ":=".
const operatorChars = "+-*/<>=~!@#%^&|`?:"

// spacedOperators are printed with a space on each side when they join two
// operands. Splitting any other run of operator characters could change how
// the database reads it.
var spacedOperators = map[string]bool{
	"=": true, "<>": true, "!=": true, "<": true, ">": true, "<=": true, ">=": true, "<=>": true,
	"||": true, "+": true, "-": true, "*": true, "/": true, "%": true, "^": true,
	"->": true, "->>": true, "#>": true, "#>>": true, "@>": true, "<@": true, "&&": true,
	"~": true, "~*": true, "!~": true, "!~*": true, ":=": true, "=>": true,
}

// atomize turns the tokens of a statement into atoms. It returns them with
// the index of the atom which names the type of object, if the statement is
// a CREATE or ALTER statement, or -1. src is the input the tokens were read
// from.
func atomize(src string, tokens []parse.Token) ([]atom, int) {
	atoms := make([]atom, 0, len(tokens))
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		a := atom{start: t.Start, end: t.End}
		switch t.Type {
		case parse.Comment:
			a.text = strings.TrimRight(src[t.Start:t.End], " \t")
			a.kind = kindLineComment
			if strings.HasPrefix(a.text, "/*") {
				a.kind = kindBlockComment
			}
		case parse.Hint:
			a.kind, a.text = kindHint, t.Val
		case parse.String:
			a.kind, a.text = kindString, t.Val
		case parse.Ident:
			a.kind, a.text = kindQuoted, t.Val
			if c := t.Val[0]; c != '"' && c != '`' {
				a.kind, a.word = kindWord, upper(t.Val)
			}
		case parse.Semicolon:
			a.kind, a.text = kindSemicolon, ";"
		case parse.OtherChar:
			n := 1
			switch v := t.Val; {
			case isDigit(v) || (v == "." && !afterOperand(atoms, t) && digitFollows(tokens, i+1)):
				a.kind = kindNumber
				n = numberLength(tokens, i)
			case v == "$" && digitFollows(tokens, i+1):
				a.kind = kindNumber
				n = 1 + numberLength(tokens, i+1)
			case strings.Contains(operatorChars, v):
				a.kind = kindOperator
				for i+n < len(tokens) && tokens[i+n].Gap == parse.GapNone && isOperatorChar(tokens[i+n]) {
					n++
				}
			case v == "(":
				a.kind = kindOpen
			case v == ")":
				a.kind = kindClose
			case v == ",":
				a.kind = kindComma
			default:
				a.kind = kindPunct
			}
			i += n - 1
			a.end = tokens[i].End
			a.text = src[a.start:a.end]
		}
		a.gap = gapBefore(src, atoms, &a, t)
		a.pos = len(atoms)
		atoms = append(atoms, a)
	}
	h := scanHead(atoms)
	atoms = mergeHosts(src, atoms, h.hosts)
	spaceOperators(atoms)
	if h.object >= 0 {
		// The hosts come before the object's word.
		for _, span := range h.hosts {
			h.object -= span[1] - span[0]
		}
	}
	return atoms, h.object
}

// upper returns s with its ASCII letters in upper case. The databases fold
// only those to match keywords, so ıf is not IF, whatever strings.ToUpper
// makes of it.
func upper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'a' <= c && c <= 'z' {
			b[i] = c - 'a' + 'A'
		}
	}
	return string(b)
}

// gapBefore decides the gap of a, read from token t of src, after atoms.
func gapBefore(src string, atoms []atom, a *atom, t parse.Token) gap {
	if len(atoms) == 0 {
		return gapAny
	}
	p := &atoms[len(atoms)-1]
	touching := a.start == p.end
	switch {
	case touching && p.text == "#":
		// Whitespace after a '#' at the start of a line would make it a
		// comment.
		return gapNone
	case a.isComment():
		if strings.ContainsAny(src[p.end:a.start], "\n\r") {
			return gapLine
		}
		return gapSpace
	case a.kind == kindComma || a.kind == kindSemicolon:
		return gapNone
	case a.kind == kindClose:
		return gapAny
	case t.Gap == parse.GapNone && !separable(p):
		return gapNone
	case lineSensitive(a):
		if touching {
			return gapNone
		}
		return gapSpace
	case a.kind == kindString:
		// PostgreSQL joins two strings only when a newline separates them.
		if s := significant(atoms, len(atoms), -1); s >= 0 && atoms[s].kind == kindString {
			if t.Gap == parse.GapNewline {
				return gapLine
			}
			return gapSpace
		}
	}
	return gapAny
}

// separable reports whether nothing can join an atom to the one after it,
// whatever separates them: a comment, an opening parenthesis, a comma or a
// semicolon.
func separable(a *atom) bool {
	switch a.kind {
	case kindLineComment, kindBlockComment, kindOpen, kindComma, kindSemicolon:
		return true
	}
	return false
}

func isDigit(v string) bool {
	return len(v) == 1 && v[0] >= '0' && v[0] <= '9'
}

func digitFollows(tokens []parse.Token, i int) bool {
	return i < len(tokens) && tokens[i].Gap == parse.GapNone && tokens[i].Type == parse.OtherChar && isDigit(tokens[i].Val)
}

func isOperatorChar(t parse.Token) bool {
	return t.Type == parse.OtherChar && len(t.Val) == 1 && strings.Contains(operatorChars, t.Val)
}

// numberLength returns how many adjacent tokens from i make up a number, such
// as 1.5e-3, 0x1F or 1_000, which the lexer reads one character or word at a
// time.
func numberLength(tokens []parse.Token, i int) int {
	n := 1
	for ; i+n < len(tokens) && tokens[i+n].Gap == parse.GapNone; n++ {
		t, prev := tokens[i+n], tokens[i+n-1]
		switch {
		case t.Type == parse.OtherChar && (isDigit(t.Val) || t.Val == "."):
		case t.Type == parse.Ident && t.Val[0] != '"' && t.Val[0] != '`':
		case (t.Val == "+" || t.Val == "-") && t.Type == parse.OtherChar && prev.Type == parse.Ident &&
			strings.HasSuffix(strings.ToLower(prev.Val), "e") && digitFollows(tokens, i+n+1):
			// The sign of an exponent.
		default:
			return n
		}
	}
	return n
}

// afterOperand reports whether token t directly follows an operand, so that
// a '.' there qualifies a name rather than starting a number such as .5.
func afterOperand(atoms []atom, t parse.Token) bool {
	return len(atoms) > 0 && t.Gap == parse.GapNone && isOperandEnd(&atoms[len(atoms)-1])
}

func isOperandEnd(a *atom) bool {
	switch a.kind {
	case kindQuoted, kindString, kindNumber, kindClose:
		return true
	case kindWord:
		return !keywords[a.word]
	case kindPunct:
		return a.text == "]"
	}
	return false
}

func isOperandStart(a *atom) bool {
	switch a.kind {
	case kindQuoted, kindString, kindNumber, kindOpen:
		return true
	case kindWord:
		return !keywords[a.word]
	}
	return false
}

// spaceOperators puts spaces around binary operators, such as a=b, where it
// can't change what the database reads. It looks only at the kinds of the
// atoms around each operator, so formatting its output again decides the
// same.
func spaceOperators(atoms []atom) {
	for i := 1; i+1 < len(atoms); i++ {
		op := &atoms[i]
		if op.kind == kindOperator && spacedOperators[op.text] && isOperandEnd(&atoms[i-1]) && isOperandStart(&atoms[i+1]) {
			unglue(op)
			unglue(&atoms[i+1])
		}
	}
}

func unglue(a *atom) {
	switch {
	case a.gap != gapNone:
	case lineSensitive(a):
		a.gap = gapSpace
	default:
		a.gap = gapAny
	}
}

// head describes the start of a CREATE or ALTER statement.
type head struct {
	// object is the index of the atom which names the type of object, such
	// as TABLE or EVENT, after modifiers such as OR REPLACE, TEMPORARY or a
	// MySQL DEFINER clause, or -1.
	object int
	// hosts are the spans of atoms, from span[0] to span[1], of the
	// unquoted hosts in DEFINER clauses, as in DEFINER = root@127.0.0.1.
	hosts [][2]int
}

// scanHead reads the start of a CREATE or ALTER statement.
func scanHead(atoms []atom) head {
	h := head{object: -1}
	i := significant(atoms, -1, 1)
	if i < 0 || (!atoms[i].is("CREATE") && !atoms[i].is("ALTER")) {
		return h
	}
	for i = significant(atoms, i, 1); i >= 0; i = significant(atoms, i, 1) {
		switch atoms[i].word {
		case "OR", "REPLACE", "TEMP", "TEMPORARY", "UNLOGGED", "GLOBAL", "LOCAL", "UNIQUE",
			"MATERIALIZED", "RECURSIVE", "CONSTRAINT", "SQL":
		case "ALGORITHM", "SECURITY":
			// MySQL's ALGORITHM = MERGE and SQL SECURITY INVOKER.
			i = significant(atoms, skipEquals(atoms, i), 1)
		case "DEFINER":
			i = scanDefiner(atoms, i, &h)
		case "":
			return h
		default:
			h.object = i
			return h
		}
		if i < 0 {
			return h
		}
	}
	return h
}

// scanDefiner reads the MySQL clause DEFINER [=] user[@host], or
// CURRENT_USER[()], which starts at atoms[i], records an unquoted host in h,
// and returns the index of the clause's last atom, or -1 if it isn't one.
func scanDefiner(atoms []atom, i int, h *head) int {
	if i = significant(atoms, skipEquals(atoms, i), 1); i < 0 {
		return -1
	}
	switch {
	case atoms[i].is("CURRENT_USER"):
		if n := significant(atoms, i, 1); n >= 0 && atoms[n].kind == kindOpen && n+1 < len(atoms) && atoms[n+1].kind == kindClose {
			return n + 1
		}
		return i
	case atoms[i].kind != kindWord && atoms[i].kind != kindQuoted && atoms[i].kind != kindString:
		return -1
	}
	at := significant(atoms, i, 1)
	if at < 0 || atoms[at].kind != kindOperator || atoms[at].text[0] != '@' {
		return i
	}
	// The host starts after the '@', or inside its atom, as in root@%, where
	// the '@' and the '%' form one operator.
	first := at
	if atoms[at].text == "@" {
		if first = significant(atoms, at, 1); first < 0 || !hostAtom(&atoms[first]) {
			return first
		}
	}
	// As in migrasql's parser, every word or character which touches the
	// host is part of it, so the host must stay one atom.
	last := first
	for last+1 < len(atoms) && atoms[last+1].start == atoms[last].end && hostAtom(&atoms[last+1]) {
		last++
	}
	h.hosts = append(h.hosts, [2]int{first, last})
	return last
}

// hostAtom reports whether a is made of the words and characters which
// migrasql's parser reads as part of an unquoted MySQL host.
func hostAtom(a *atom) bool {
	switch a.kind {
	case kindString, kindSemicolon, kindHint, kindLineComment, kindBlockComment:
		return false
	}
	return true
}

func skipEquals(atoms []atom, i int) int {
	if n := significant(atoms, i, 1); n >= 0 && atoms[n].kind == kindOperator && atoms[n].text == "=" {
		return n
	}
	return i
}

// mergeHosts joins the atoms of each unquoted host in a DEFINER clause, the
// spans in hosts, into one, which the layout never splits. The parser
// decides from what follows the hosts whether the statement is a routine
// with a BEGIN ... END body, so nothing may join a host either.
func mergeHosts(src string, atoms []atom, hosts [][2]int) []atom {
	for _, span := range slices.Backward(hosts) {
		first, last := span[0], span[1]
		if n := last + 1; n < len(atoms) && atoms[n].start != atoms[last].end && (atoms[n].glued() || atoms[n].kind == kindClose) {
			atoms[n].gap = gapSpace
		}
		host := &atoms[first]
		host.kind, host.word, host.end = kindPunct, "", atoms[last].end
		host.text = src[host.start:host.end]
		atoms = append(atoms[:first+1], atoms[last+1:]...)
	}
	if len(hosts) > 0 {
		for i := range atoms {
			atoms[i].pos = i
		}
	}
	return atoms
}
