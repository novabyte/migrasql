// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

// Package format lays out SQL migration files.
//
// The formatter works on the token stream of migrasql's SQL parser rather
// than on a grammar, so it formats any statement the parser accepts. It only
// changes whitespace between tokens and the case of keywords, and it checks
// its own output: the formatted text must parse into the same statements and
// tokens as the input, with the same tokens adjacent, or Format returns an
// error rather than text which might mean something else.
package format

import (
	"errors"
	"fmt"
	"strings"

	"github.com/novabyte/migrasql/internal/parse"
)

// Options control the layout.
type Options struct {
	// Width is the line width to fit statements in; 80 if zero.
	Width int
	// Indent is the number of spaces in one level of indentation; 4 if
	// zero.
	Indent int
	// Tabs indents with tabs instead of spaces. A tab counts as Indent
	// columns when fitting lines in Width.
	Tabs bool
	// River right-aligns the clause keywords of each query in a river, as
	// in Joe Celko's style, rather than putting each keyword on a line of
	// its own.
	River bool
}

// Format formats the SQL in src. It returns an error if src doesn't parse.
func Format(src []byte, opts Options) ([]byte, error) {
	if opts.Width <= 0 {
		opts.Width = 80
	}
	if opts.Indent <= 0 {
		opts.Indent = 4
	}
	input := string(src)
	stmts, err := parse.Parse(input)
	if err != nil {
		return nil, err
	}
	out := formatStatements(input, stmts, opts)
	if err := verify(input, stmts, out); err != nil {
		return nil, err
	}
	return []byte(out), nil
}

func formatStatements(input string, stmts []parse.Statement, opts Options) string {
	w := &writer{input: input, opts: opts, f: formatter{river: opts.River, width: opts.Width, step: opts.Indent}}
	for k, s := range stmts {
		w.comments(s.Comments)
		if len(s.Tokens) > 0 {
			next := k + 1
			keepComments := next < len(stmts) && len(stmts[next].Comments) == 0 && startsLineSensitive(stmts[next])
			w.statement(s, keepComments)
		}
	}
	if w.buf.Len() > 0 {
		w.buf.WriteByte('\n')
	}
	return w.buf.String()
}

// writer prints statements, and the comments and empty lines between them.
type writer struct {
	input string
	opts  Options
	f     formatter
	buf   strings.Builder
	// prevEnd is the offset in input of the end of the last token printed.
	prevEnd int
	// owed means an empty line is still owed after the last statement.
	owed bool
	// lineComment means the output ends with a line comment.
	lineComment bool
	// semicolonLine means the output ends on the line of a statement's
	// semicolon, where comments from that line in the input stay.
	semicolonLine bool
}

// newline starts a new line for what starts at offset start in the input,
// after an empty line if one is owed or the input has one there.
func (w *writer) newline(start int) {
	switch {
	case w.buf.Len() == 0:
	case w.owed || blankLineBetween(w.input, w.prevEnd, start):
		w.buf.WriteString("\n\n")
	default:
		w.buf.WriteByte('\n')
	}
	w.owed, w.semicolonLine = false, false
}

// comments prints comments which follow a statement or come before one.
func (w *writer) comments(cs []parse.Token) {
	for _, c := range cs {
		switch {
		case w.semicolonLine && !w.lineComment && c.Gap != parse.GapNewline:
			w.buf.WriteByte(' ')
		case w.owed && statementEnd(c) && !blankLineBetween(w.input, w.prevEnd, c.Start):
			// sql-migrate's StatementEnd directive closes the statement
			// before it.
			w.buf.WriteByte('\n')
			w.semicolonLine = false
		default:
			w.newline(c.Start)
		}
		w.buf.WriteString(commentText(w.input, c))
		w.prevEnd = c.End
		w.lineComment = !strings.HasPrefix(w.input[c.Start:], "/*")
	}
}

// statement prints s and its semicolon, and the comments after its last
// token. They follow the semicolon, unless keepComments is set because the
// next statement starts with a '#' or '\', which has to stay on the
// semicolon's line. A migration directive doesn't move either: after the
// semicolon it would start a section, and a file with one inside a
// statement doesn't migrate, and still won't.
func (w *writer) statement(s parse.Statement, keepComments bool) {
	if w.buf.Len() > 0 && !w.lineComment && startsLineSensitive(s) {
		// At the start of a line, it would start a comment or a psql
		// meta-command. In the input it didn't start a line either.
		w.buf.WriteByte(' ')
		w.owed, w.semicolonLine = false, false
	} else {
		w.newline(s.Tokens[0].Start)
	}
	end := len(s.Tokens)
	for !keepComments && end > 0 && s.Tokens[end-1].Type == parse.Comment && !directive(s.Tokens[end-1]) {
		end--
	}
	atoms, object := atomize(w.input, s.Tokens[:end])
	casing(atoms, object)
	p := &printer{width: w.opts.Width, step: w.opts.Indent, tabs: w.opts.Tabs}
	w.buf.WriteString(p.print(concat{w.f.statement(atoms, object), text(";")}))
	w.prevEnd = s.Tokens[end-1].End
	w.owed, w.lineComment, w.semicolonLine = true, false, true
	w.comments(s.Tokens[end:])
}

// startsLineSensitive reports whether s starts with a '#' or '\', which would
// start a comment or a psql meta-command at the start of a line.
func startsLineSensitive(s parse.Statement) bool {
	return len(s.Tokens) > 0 && (s.Tokens[0].Val == "#" || s.Tokens[0].Val == `\`)
}

// statementEnd reports whether a comment is sql-migrate's
// "+migrate StatementEnd" directive.
func statementEnd(c parse.Token) bool {
	d, ok, _ := parse.ParseDirective(c.Val)
	return ok && d.Name == "StatementEnd"
}

// directive reports whether a comment starts with "+migrate", as a migration
// directive does, whether or not it is a valid one.
func directive(c parse.Token) bool {
	_, ok, err := parse.ParseDirective(c.Val)
	return ok || err != nil
}

// commentText returns the source of a comment without trailing spaces.
func commentText(input string, t parse.Token) string {
	return strings.TrimRight(input[t.Start:t.End], " \t")
}

// blankLineBetween reports whether input has an empty line between the
// offsets start and end.
func blankLineBetween(input string, start, end int) bool {
	s := strings.ReplaceAll(input[start:end], "\r\n", "\n")
	return strings.Count(strings.ReplaceAll(s, "\r", "\n"), "\n") >= 2
}

// errChanged is returned when the formatted output would not mean the same
// as the input, which is a bug in the formatter.
var errChanged = errors.New("migrasqlfmt: formatting would change the SQL, which is a bug; please report it with the input")

// verify checks that output has the same statements, tokens and comments as
// stmts, which were parsed from input, with the same tokens adjacent. It
// decides which tokens may be separated on its own, rather than with the
// formatter's atoms, so that it can catch the formatter's mistakes.
func verify(input string, stmts []parse.Statement, output string) error {
	out, err := parse.Parse(output)
	if err != nil {
		return fmt.Errorf("%w: %v", errChanged, err)
	}
	a, b := flatten(input, stmts), flatten(output, out)
	for i := range min(len(a), len(b)) {
		if !sameEntry(a[i], b[i]) {
			return fmt.Errorf("%w: line %d of the input, near %q", errChanged, a[i].tok.Line, a[i].text)
		}
	}
	if len(a) != len(b) {
		return fmt.Errorf("%w: the number of tokens differs", errChanged)
	}
	return nil
}

// entry is a token of a flattened file, or the end of a statement.
type entry struct {
	tok   parse.Token
	text  string // the source of a comment, or the value of another token
	end   bool   // the end of a statement
	first bool   // the first token of a statement, whose gap doesn't matter
	// afterString means the previous token of the statement is a string.
	afterString bool
	// splittable means the token directly follows the previous one in the
	// input, but the formatter may put a space or a line break between them.
	splittable bool
	// joinable means whitespace separates the token from the previous one
	// in the input, but the formatter may remove it: after an opening
	// parenthesis, and before a closing parenthesis, a comma or a
	// semicolon, which the lexer never reads as part of another token.
	joinable bool
}

// flatten lists the tokens of statements in order, with comments after the
// last token of a statement moved after its end, where the formatter prints
// them.
func flatten(src string, stmts []parse.Statement) []entry {
	var out []entry
	for _, s := range stmts {
		for _, c := range s.Comments {
			out = append(out, entry{tok: c, text: commentText(src, c)})
		}
		end := len(s.Tokens)
		for end > 0 && s.Tokens[end-1].Type == parse.Comment {
			end--
		}
		var prev *parse.Token
		for i, t := range s.Tokens[:end] {
			e := entry{tok: t, text: t.Val, first: prev == nil}
			if t.Type == parse.Comment {
				e.text = commentText(src, t)
			} else {
				e.afterString = prev != nil && prev.Type == parse.String
				e.splittable = prev != nil && t.Gap == parse.GapNone && splittable(s.Tokens, i)
				e.joinable = prev != nil && (isChar(*prev, "(") || isChar(t, ")") || isChar(t, ",") || t.Type == parse.Semicolon)
				prev = &s.Tokens[i]
			}
			out = append(out, e)
		}
		if len(s.Tokens) > 0 {
			out = append(out, entry{end: true})
		}
		for _, c := range s.Tokens[end:] {
			out = append(out, entry{tok: c, text: commentText(src, c)})
		}
	}
	return out
}

// splittable reports whether the formatter may separate tokens[i] from the
// token before it, which it directly follows: after an opening parenthesis,
// a comma or a semicolon, before a closing parenthesis, and on either side
// of an operator it spaces, but not inside an operator or a number.
func splittable(tokens []parse.Token, i int) bool {
	p, t := tokens[i-1], tokens[i]
	switch {
	case p.Type == parse.Semicolon, isChar(p, "("), isChar(p, ","), isChar(t, ")"):
		return true
	case isOperatorChar(p) == isOperatorChar(t), exponentSign(tokens, i-1), exponentSign(tokens, i):
		return false
	case isOperatorChar(t):
		return spacedOperators[operatorAt(tokens, i)]
	}
	start := i - 1
	for start > 0 && tokens[start].Gap == parse.GapNone && isOperatorChar(tokens[start-1]) {
		start--
	}
	return spacedOperators[operatorAt(tokens, start)]
}

// operatorAt returns the operator which starts at tokens[i].
func operatorAt(tokens []parse.Token, i int) string {
	var op strings.Builder
	for j := i; j < len(tokens) && isOperatorChar(tokens[j]) && (j == i || tokens[j].Gap == parse.GapNone); j++ {
		op.WriteString(tokens[j].Val)
	}
	return op.String()
}

// exponentSign reports whether tokens[i] is the sign of the exponent of a
// number, as in 1.5e-3.
func exponentSign(tokens []parse.Token, i int) bool {
	if i < 2 || i+1 >= len(tokens) || (!isChar(tokens[i], "+") && !isChar(tokens[i], "-")) {
		return false
	}
	e, digit := tokens[i-1], tokens[i-2]
	return e.Type == parse.Ident && e.Gap == parse.GapNone && strings.HasSuffix(strings.ToLower(e.Val), "e") &&
		digit.Type == parse.OtherChar && isDigit(digit.Val) &&
		tokens[i].Gap == parse.GapNone && digitFollows(tokens, i+1)
}

func isChar(t parse.Token, ch string) bool {
	return t.Type == parse.OtherChar && t.Val == ch
}

func sameEntry(a, b entry) bool {
	switch {
	case a.end || b.end:
		return a.end == b.end
	case a.tok.Type != b.tok.Type:
		return false
	case a.tok.Type == parse.Ident && a.text[0] != '"' && a.text[0] != '`':
		if !strings.EqualFold(a.text, b.text) {
			return false
		}
	case a.text != b.text:
		return false
	}
	if a.tok.Type == parse.Comment || a.first || b.first {
		return true
	}
	inGlued, outGlued := a.tok.Gap == parse.GapNone, b.tok.Gap == parse.GapNone
	if (inGlued && !outGlued && !a.splittable) || (!inGlued && outGlued && !a.joinable) {
		return false
	}
	if a.afterString && a.tok.Type == parse.String {
		return (a.tok.Gap == parse.GapNewline) == (b.tok.Gap == parse.GapNewline)
	}
	return true
}
