// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"strings"
	"unicode/utf8"
)

// columnOptions are the keywords which end the data type in a column's
// definition: its constraints and options start with one of them.
var columnOptions = wordSet(`
	AS AUTO_INCREMENT AUTOINCREMENT CHARACTER CHECK COLLATE COMMENT CONSTRAINT DEFAULT GENERATED
	NOT NULL ON PRIMARY REFERENCES UNIQUE
`)

// tableConstraints are the keywords which start a definition in a table's
// column list which isn't a column's: a constraint, an index, or LIKE.
var tableConstraints = wordSet(`CHECK CONSTRAINT EXCLUDE FOREIGN FULLTEXT LIKE PRIMARY SPATIAL UNIQUE`)

// columnList returns the index of the node which lists the columns of the
// CREATE TABLE statement whose TABLE is nodes[object], or -1.
func columnList(nodes []node, object int) int {
	i := object + 1
	for i < len(nodes) && (nodes[i].isKeyword("IF") || nodes[i].isKeyword("NOT") || nodes[i].isKeyword("EXISTS")) {
		i++
	}
	if i >= len(nodes) || nodes[i].open {
		return -1
	}
	if i = nameEnd(nodes, i); i < len(nodes) && nodes[i].open && !nodes[i].isCase() {
		return i
	}
	return -1
}

// column is one definition in a table's column list.
type column struct {
	lead []node // the comments on the lines before it
	core []node // the definition, which starts with the column's name
	tail []node // the comments after it, before its comma
	// nameEnd and typeEnd are the indexes in core of the ends of the name
	// and of the data type, which the constraints follow.
	nameEnd, typeEnd int
	// nameText and typeText are the name and the data type on one line.
	nameText, typeText string
	// nameWidth, typeWidth and restWidth are the widths of the name, the
	// data type and the constraints on one line. restWidth is -1 if the
	// constraints can't be on one line.
	nameWidth, typeWidth, restWidth int
	// endWidth is the width of what follows the definition on its line: its
	// comma, and the comments around that.
	endWidth int
	// aligned means this is the definition of a column, to align with the
	// others. A constraint, or a definition with a comment inside it, is
	// laid out as running text instead.
	aligned bool
	// typed means its constraints are aligned with the others too.
	typed bool
}

// column reads one definition of a table's column list.
func (f *formatter) column(nodes []node) column {
	i, j := 0, len(nodes)
	for i < j && nodes[i].atom.isComment() {
		i++
	}
	for j > i && nodes[j-1].atom.isComment() {
		j--
	}
	c := column{lead: nodes[:i], core: nodes[i:j], tail: nodes[j:], restWidth: -1}
	core := c.core
	switch {
	case len(core) == 0, core[0].open, !startsName(core[0].atom):
		return c
	case i > 0 && nodes[i-1].atom.kind != kindLineComment:
		return c // a comment on the name's line, which the name follows
	case tableConstraint(core):
		return c
	}
	c.nameEnd = nameEnd(core, 0)
	c.typeEnd = len(core)
	for k := len(core) - 1; k >= c.nameEnd; k-- {
		switch n := &core[k]; {
		case n.atom.isComment():
			return c
		case !n.open && n.atom.keyword && columnOptions[n.atom.word]:
			c.typeEnd = k
		}
	}
	if (c.nameEnd < len(core) && core[c.nameEnd].atom.gap != gapAny) || (c.typeEnd < len(core) && core[c.typeEnd].atom.gap != gapAny) {
		return c
	}
	var ok bool
	if c.nameText, ok = flat(f.flow(core[:c.nameEnd])); !ok {
		return c
	}
	if c.typeText, ok = flat(f.flow(core[c.nameEnd:c.typeEnd])); !ok {
		return c
	}
	c.nameWidth, c.typeWidth = utf8.RuneCountInString(c.nameText), utf8.RuneCountInString(c.typeText)
	if f.step+c.nameWidth+cell(c.typeWidth)+1 > f.width {
		return c // the type has to wrap
	}
	if rest, ok := flat(f.flow(core[c.typeEnd:])); ok {
		c.restWidth = utf8.RuneCountInString(rest)
	}
	c.aligned, c.typed = true, c.typeEnd < len(core)
	return c
}

// startsName reports whether a can start the name of a column: a word, a
// quoted name, or the bracket of a name such as [order].
func startsName(a *atom) bool {
	return a.kind == kindWord || a.kind == kindQuoted || (a.kind == kindPunct && a.text == "[")
}

// tableConstraint reports whether a definition in a table's column list
// which starts with a word is a constraint, an index or LIKE, rather than a
// column.
func tableConstraint(nodes []node) bool {
	if nodes[0].atom.keyword && tableConstraints[nodes[0].atom.word] {
		return true
	}
	if !nodes[0].isWord("KEY") && !nodes[0].isWord("INDEX") {
		return false
	}
	// MySQL's KEY and INDEX are also names a column may have. An index has
	// a list of columns, after its name if it has one, where a column has
	// its data type, whose parentheses hold numbers or strings.
	for i := 1; i < len(nodes) && i <= 2; i++ {
		switch n := &nodes[i]; {
		case n.isKeyword("USING"):
			return true
		case n.open:
			return len(n.kids) > 0 && (n.kids[0].open || (n.kids[0].atom.kind != kindNumber && n.kids[0].atom.kind != kindString))
		}
	}
	return false
}

// lineEnd returns the width of what follows the definition c of the item it
// on its line: its comma, and the comments before and after that.
func lineEnd(c *column, it *item) int {
	width := 0
	// comments adds the comments of nodes which are on the line, and
	// reports whether the line goes on after them.
	comments := func(nodes []node) bool {
		for i := range nodes {
			a := nodes[i].atom
			if a.gap == gapLine {
				return false
			}
			end := strings.IndexAny(a.text, "\n\r")
			if end < 0 {
				end = len(a.text)
			}
			width += 1 + utf8.RuneCountInString(a.text[:end])
			if end < len(a.text) || a.kind == kindLineComment {
				return false
			}
		}
		return true
	}
	if !comments(c.tail) {
		return width
	}
	if it.comma != nil {
		width++
	}
	comments(it.trailing)
	return width
}

// cell returns the width of a column of text which is width wide, with the
// space before it, or nothing if it is empty.
func cell(width int) int {
	if width == 0 {
		return 0
	}
	return width + 1
}

// columns lays out the definitions of a table's column list: on one line if
// they fit, and otherwise one per line, with the names, the data types and
// the constraints of the columns each aligned, as gofmt aligns the fields of
// a struct.
func (f *formatter) columns(nodes []node) doc {
	items := splitList(nodes)
	cols := make([]column, len(items))
	found := false
	for i := range items {
		cols[i] = f.column(items[i].nodes)
		cols[i].endWidth = lineEnd(&cols[i], &items[i])
		found = found || (cols[i].aligned && cols[i].nameEnd < len(cols[i].core))
	}
	if !found {
		return f.list(nodes, true)
	}
	var nameWidth, typeWidth int
	for {
		nameWidth, typeWidth = 0, 0
		widest := -1
		for i := range cols {
			c := &cols[i]
			if !c.aligned || c.nameEnd == len(c.core) {
				continue
			}
			nameWidth = max(nameWidth, c.nameWidth)
			if c.typed && c.typeWidth > typeWidth {
				typeWidth, widest = c.typeWidth, i
			}
		}
		// The widest data type isn't aligned with if that pushes the
		// constraints of another column, which fit on its line, off it.
		pushed := false
		for i := range cols {
			if c := &cols[i]; c.typed && c.restWidth >= 0 {
				before := f.step + nameWidth + cell(c.typeWidth)
				after := f.step + nameWidth + cell(typeWidth)
				room := f.width - cell(c.restWidth) - c.endWidth
				pushed = pushed || (before <= room && after > room)
			}
		}
		if !pushed || widest < 0 {
			break
		}
		cols[widest].typed = false
	}
	return f.items(items, false, func(i int) doc {
		c := &cols[i]
		if !c.aligned {
			return f.flow(items[i].nodes)
		}
		var out concat
		if len(c.lead) > 0 {
			out = append(out, f.flow(c.lead), sep(&c.lead[len(c.lead)-1], &c.core[0]))
		}
		out = append(out, text(c.nameText))
		if c.nameEnd < len(c.core) {
			out = append(out, pad(nameWidth-c.nameWidth))
		}
		if c.typeText != "" {
			out = append(out, space, text(c.typeText))
		}
		if rest := c.core[c.typeEnd:]; len(rest) > 0 {
			if c.typed {
				out = append(out, pad(cell(typeWidth)-cell(c.typeWidth)))
			}
			out = append(out, f.flowAfter(rest, true))
		}
		prev := &c.core[len(c.core)-1]
		for j := range c.tail {
			out = append(out, sep(prev, &c.tail[j]), f.node(&c.tail[j], nil))
			prev = &c.tail[j]
		}
		return out
	})
}
