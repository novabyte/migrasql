// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package format

import "slices"

// block lays out a routine body which starts with BEGIN: the statements of
// each BEGIN ... END, IF, CASE, LOOP, WHILE or REPEAT block on their own lines,
// indented one level.
func (f *formatter) block(atoms []atom) doc {
	b := &blockParser{f: f, atoms: atoms}
	return b.statements(func(string) bool { return false })
}

// tail returns the atoms from a to the end of atoms, which must contain it.
func tail(atoms []atom, a *atom) []atom {
	return atoms[a.pos-atoms[0].pos:]
}

type blockParser struct {
	f     *formatter
	atoms []atom
	i     int
}

func (b *blockParser) at(word string) bool {
	return b.i < len(b.atoms) && b.atoms[b.i].keyword && b.atoms[b.i].word == word
}

// isWord returns a function which reports whether a word is one of words.
func isWord(words ...string) func(string) bool {
	return func(w string) bool {
		return slices.Contains(words, w)
	}
}

// statements lays out statements until one starts with a keyword for which
// stop returns true, or the atoms end.
func (b *blockParser) statements(stop func(string) bool) concat {
	var out concat
	for b.i < len(b.atoms) {
		a := &b.atoms[b.i]
		if a.keyword && stop(a.word) {
			break
		}
		if len(out) > 0 {
			out = append(out, b.br())
		}
		if a.isComment() {
			out = append(out, atomDoc(a))
			b.i++
		} else {
			out = append(out, b.statement())
		}
	}
	return out
}

// statement lays out the statement at b.i, and moves past it and its
// semicolon.
func (b *blockParser) statement() doc {
	var label concat
	if b.i+2 < len(b.atoms) && b.atoms[b.i].kind == kindWord && !b.atoms[b.i].keyword &&
		b.atoms[b.i+1].text == ":" && b.atoms[b.i+1].glued() {
		label = concat{text(b.atoms[b.i].text + ":"), before(&b.atoms[b.i+2], space)}
		b.i += 2
	}
	switch {
	case b.at("BEGIN"):
		head := b.until(func(i int) bool {
			a := &b.atoms[i]
			return !a.keyword || (a.word != "BEGIN" && a.word != "NOT" && a.word != "ATOMIC")
		})
		return concat{label, head, b.body(isWord("END")), b.end()}
	case b.at("IF") && b.hasBefore("THEN"):
		out := concat{label}
		for {
			out = append(out, b.header("THEN"), b.body(isWord("ELSEIF", "ELSIF", "ELSE", "END")))
			if b.at("ELSE") {
				out = append(out, b.br(), text(b.atoms[b.i].text))
				b.i++
				out = append(out, b.body(isWord("END")))
			}
			if !b.at("ELSEIF") && !b.at("ELSIF") {
				return append(out, b.end())
			}
			out = append(out, b.br())
		}
	case b.at("CASE"):
		out := concat{label, b.headerBefore("WHEN")}
		var arms concat
		for b.at("WHEN") || b.at("ELSE") {
			arms = append(arms, b.br())
			if b.at("WHEN") {
				arms = append(arms, b.header("THEN"))
			} else {
				arms = append(arms, text(b.atoms[b.i].text))
				b.i++
			}
			arms = append(arms, b.body(isWord("WHEN", "ELSE", "END")))
		}
		return append(out, nest{arms}, b.end())
	case b.at("LOOP"):
		return concat{label, b.header("LOOP"), b.body(isWord("END")), b.end()}
	case (b.at("WHILE") || b.at("FOR")) && b.hasBefore("DO"):
		return concat{label, b.header("DO"), b.body(isWord("END")), b.end()}
	case b.at("REPEAT"):
		out := concat{label, b.header("REPEAT"), b.body(isWord("UNTIL"))}
		if b.at("UNTIL") {
			out = append(out, b.br(), b.headerBefore("END"))
		}
		return append(out, b.end())
	}
	return append(label, b.simple())
}

// body lays out the statements of a block, until one starts with a keyword
// for which stop returns true, on the lines after its header, indented.
func (b *blockParser) body(stop func(string) bool) doc {
	br := b.br()
	body := b.statements(stop)
	if len(body) == 0 {
		return nil
	}
	return nest{concat{br, body}}
}

// br returns the line break before the atom at b.i, or what its gap allows.
func (b *blockParser) br() doc {
	if b.i < len(b.atoms) {
		return before(&b.atoms[b.i], hardLine{})
	}
	return hardLine{}
}

// scan returns the index of the first atom after b.i, outside parentheses
// and CASE expressions, for which stop returns true, or len(b.atoms). The
// atom at b.i is a block's keyword, so it doesn't start a CASE expression,
// and neither does the CASE of END CASE.
func (b *blockParser) scan(stop func(i int) bool) int {
	parens, cases := 0, 0
	for i := b.i; i < len(b.atoms); i++ {
		if i > b.i && parens == 0 && cases == 0 && stop(i) {
			return i
		}
		switch a := &b.atoms[i]; {
		case a.kind == kindOpen:
			parens++
		case a.kind == kindClose && parens > 0:
			parens--
		case parens > 0 || !a.keyword:
		case a.word == "CASE" && i > b.i:
			if p := significant(b.atoms, i, -1); !b.atoms[p].is("END") {
				cases++
			}
		case a.word == "END" && cases > 0:
			cases--
		}
	}
	return len(b.atoms)
}

// until lays out the atoms from b.i to the first for which stop returns
// true, and moves past them.
func (b *blockParser) until(stop func(i int) bool) doc {
	start := b.i
	b.i = b.scan(stop)
	return b.f.flow(buildNodes(b.atoms[start:b.i]))
}

// header lays out a block's header up to and including the keyword word.
func (b *blockParser) header(word string) doc {
	return b.until(func(i int) bool { return b.atoms[i-1].keyword && b.atoms[i-1].word == word })
}

// headerBefore lays out a block's header up to the keyword word.
func (b *blockParser) headerBefore(word string) doc {
	return b.until(func(i int) bool { return b.atoms[i].keyword && b.atoms[i].word == word })
}

// hasBefore reports whether the keyword word comes before the next
// semicolon.
func (b *blockParser) hasBefore(word string) bool {
	i := b.scan(func(i int) bool {
		a := &b.atoms[i]
		return a.kind == kindSemicolon || (a.keyword && a.word == word)
	})
	return i < len(b.atoms) && b.atoms[i].kind != kindSemicolon
}

// end lays out the END which closes a block, the words after it, as in END
// IF, and its semicolon, and moves past them.
func (b *blockParser) end() doc {
	if b.i >= len(b.atoms) {
		return nil
	}
	br := b.br()
	d := b.until(func(i int) bool { return b.atoms[i].kind == kindSemicolon || b.atoms[i].isComment() })
	return concat{br, d, b.semicolon()}
}

func (b *blockParser) semicolon() doc {
	if b.i < len(b.atoms) && b.atoms[b.i].kind == kindSemicolon {
		b.i++
		return text(";")
	}
	return nil
}

// simple lays out a statement which isn't a block, up to its semicolon or the
// END of the block it is in. A statement which ends in a block, such as a
// MySQL handler, has the block below it.
func (b *blockParser) simple() doc {
	start := b.i
	b.i = b.scan(func(i int) bool {
		a := &b.atoms[i]
		return a.kind == kindSemicolon || (a.keyword && (a.word == "END" || a.word == "BEGIN"))
	})
	d := b.f.substatement(b.atoms[start:b.i])
	if b.at("BEGIN") {
		return concat{d, b.br(), b.statement()}
	}
	return concat{d, b.semicolon()}
}
