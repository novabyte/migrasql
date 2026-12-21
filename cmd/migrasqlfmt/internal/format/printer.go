// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"math"
	"slices"
	"strings"
	"unicode/utf8"
)

type (
	// doc is a layout document in the style of Wadler's "A prettier
	// printer": a tree of text and line breaks in which each group is
	// printed on one line if it fits in the remaining width, and broken
	// otherwise.
	doc any

	// text is printed as is. It is never empty, never contains a newline,
	// and never starts or ends with a space.
	text string
	// spaces is n spaces. Spaces which end a line are never printed.
	spaces int
	// lineComment is the text of a line comment. Whatever text follows it
	// starts a new line, so it breaks every group around it.
	lineComment string
	// verbatim is text which may contain newlines, such as a block comment
	// or a dollar-quoted string. Its lines are printed unchanged, so a group
	// containing a newline never fits on one line.
	verbatim string
	// line is a space in a flat group and a newline in a broken one. A soft
	// line is printed as nothing in a flat group.
	line struct{ soft bool }
	// hardLine is always a newline, and breaks every group around it.
	hardLine struct{}
	// pad is n spaces in a broken group and nothing in a flat one. It
	// right-aligns keywords in a river, and aligns the columns of a table.
	pad    int
	concat []doc
	// nest indents the lines in d by one more level.
	nest struct{ d doc }
	// align indents the lines in d to the column where d starts.
	align struct{ d doc }
	group struct{ d doc }
	// fillGroup is a place where running text may wrap: sep, which is a
	// line, then d. It is flat if all of d fits on the line. Otherwise, if d
	// fits on a line of its own, sep breaks the line; if not, and d fits up
	// to the first place where it can break, as in a table's name and the
	// opening parenthesis of its columns, sep is a space and d breaks
	// inside; if not, sep breaks the line.
	fillGroup struct{ sep, d doc }
)

var (
	space     = spaces(1)
	softLine  = line{soft: true}
	spaceLine = line{}
)

// indent is the indentation of a line: whole levels, followed by spaces for
// alignment.
type indent struct {
	levels int
	spaces int
}

type printer struct {
	width int
	step  int  // the width of one level, in columns
	tabs  bool // indent levels with tabs rather than step spaces
	buf   strings.Builder
	// blank is the whitespace to write before the next text on the line,
	// so that no line ends with whitespace.
	blank string
	col   int
	// comment means the line ends with a line comment.
	comment bool
	stack   []printCmd
}

type printCmd struct {
	ind  indent
	flat bool
	d    doc
}

// flat returns d printed on one line, and whether it can be: a line comment
// or text of several lines can't.
func flat(d doc) (string, bool) {
	p := &printer{width: math.MaxInt, step: 1}
	s := p.print(group{d})
	return s, !p.comment && !strings.ContainsAny(s, "\n\r")
}

func (p *printer) columns(ind indent) int {
	return ind.levels*p.step + ind.spaces
}

// print lays out d and returns the text.
func (p *printer) print(d doc) string {
	p.stack = append(p.stack[:0], printCmd{d: d})
	for len(p.stack) > 0 {
		c := p.stack[len(p.stack)-1]
		p.stack = p.stack[:len(p.stack)-1]
		switch d := c.d.(type) {
		case nil:
		case text:
			p.write(c.ind, string(d))
		case verbatim:
			p.write(c.ind, string(d))
		case lineComment:
			p.write(c.ind, string(d))
			p.comment = true
		case spaces:
			p.blanks(int(d))
		case line:
			switch {
			case !c.flat:
				p.newline(c.ind)
			case !d.soft:
				p.blanks(1)
			}
		case hardLine:
			p.newline(c.ind)
		case pad:
			if !c.flat {
				p.blanks(int(d))
			}
		case concat:
			for _, x := range slices.Backward(d) {
				p.push(c.ind, c.flat, x)
			}
		case nest:
			p.push(indent{c.ind.levels + 1, c.ind.spaces}, c.flat, d.d)
		case align:
			p.push(indent{c.ind.levels, max(p.col-c.ind.levels*p.step, 0)}, c.flat, d.d)
		case group:
			p.push(c.ind, c.flat || p.fits(p.col, printCmd{c.ind, true, d.d}), d.d)
		case fillGroup:
			flat, hug := concat{d.sep, d.d}, concat{space, d.d}
			switch {
			case c.flat || p.fits(p.col, printCmd{c.ind, true, flat}):
				p.push(c.ind, true, flat)
			case p.fits(p.columns(indent{c.ind.levels + 1, c.ind.spaces}), printCmd{c.ind, true, d.d}):
				p.push(c.ind, true, d.d)
				p.push(c.ind, false, d.sep)
			case p.fits(p.col, printCmd{c.ind, false, hug}):
				p.push(c.ind, false, hug)
			default:
				p.push(c.ind, false, flat)
			}
		default:
			panic("format: unknown doc type")
		}
	}
	return p.buf.String()
}

func (p *printer) push(ind indent, flat bool, d doc) {
	p.stack = append(p.stack, printCmd{ind, flat, d})
}

// write writes s. Text after a line comment starts a new line.
func (p *printer) write(ind indent, s string) {
	if p.comment {
		p.newline(ind)
	}
	p.buf.WriteString(p.blank)
	p.buf.WriteString(s)
	p.blank = ""
	if i := strings.LastIndexAny(s, "\n\r"); i >= 0 {
		p.col = utf8.RuneCountInString(s[i+1:])
	} else {
		p.col += utf8.RuneCountInString(s)
	}
}

// blanks adds n spaces, which wait for the next text so that no line ends
// with spaces. None follow a line comment, which a new line follows.
func (p *printer) blanks(n int) {
	if !p.comment {
		p.blank += strings.Repeat(" ", n)
		p.col += n
	}
}

func (p *printer) newline(ind indent) {
	p.buf.WriteByte('\n')
	p.blank = strings.Repeat(" ", p.columns(ind))
	if p.tabs {
		p.blank = strings.Repeat("\t", ind.levels) + strings.Repeat(" ", ind.spaces)
	}
	p.col = p.columns(ind)
	p.comment = false
}

// fits reports whether first, followed by the commands on the stack up to
// their next line break, fits in the rest of a line from column col.
func (p *printer) fits(col int, first printCmd) bool {
	remaining := p.width - col
	stack := []printCmd{first}
	rest := len(p.stack)
	for remaining >= 0 {
		if len(stack) == 0 {
			if rest == 0 {
				return true
			}
			rest--
			stack = append(stack, p.stack[rest])
		}
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch d := c.d.(type) {
		case text:
			remaining -= utf8.RuneCountInString(string(d))
		case spaces:
			remaining -= int(d)
		case lineComment:
			return !c.flat && utf8.RuneCountInString(string(d)) <= remaining
		case verbatim:
			s := string(d)
			if i := strings.IndexAny(s, "\n\r"); i >= 0 {
				return !c.flat && utf8.RuneCountInString(s[:i]) <= remaining
			}
			remaining -= utf8.RuneCountInString(s)
		case line:
			switch {
			case !c.flat:
				return true
			case !d.soft:
				remaining--
			}
		case hardLine:
			return !c.flat
		case pad:
			if !c.flat {
				remaining -= int(d)
			}
		case concat:
			for _, x := range slices.Backward(d) {
				stack = append(stack, printCmd{c.ind, c.flat, x})
			}
		case nest:
			stack = append(stack, printCmd{c.ind, c.flat, d.d})
		case align:
			stack = append(stack, printCmd{c.ind, c.flat, d.d})
		case group:
			stack = append(stack, printCmd{c.ind, c.flat, d.d})
		case fillGroup:
			stack = append(stack, printCmd{c.ind, c.flat, concat{d.sep, d.d}})
		}
	}
	return false
}
