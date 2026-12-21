// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package format

import "strings"

// node is an atom, or a group of nodes between an opening atom and its
// closing atom: parentheses, or CASE ... END.
type node struct {
	atom *atom // the atom, or the opening atom of a group
	kids []node
	end  *atom // the closing atom of a group; nil if it is missing
	open bool  // whether this is a group
	// columns means this group lists the columns of a CREATE TABLE.
	columns bool
}

func (n *node) isWord(word string) bool {
	return !n.open && n.atom.is(word)
}

func (n *node) isKeyword(word string) bool {
	return n.isWord(word) && n.atom.keyword
}

// isCase reports whether n is a CASE ... END group.
func (n *node) isCase() bool {
	return n.open && n.atom.kind == kindWord
}

func (n *node) trailingComment() bool {
	return !n.open && n.atom.trailingComment()
}

// last returns the last atom of n.
func (n *node) last() *atom {
	if n.open && n.end != nil {
		return n.end
	}
	if n.open && len(n.kids) > 0 {
		return n.kids[len(n.kids)-1].last()
	}
	return n.atom
}

// buildNodes groups atoms into nodes.
func buildNodes(atoms []atom) []node {
	nodes, _ := buildUntil(atoms, 0, nil)
	return nodes
}

// buildUntil reads nodes from atoms[i] until an atom for which end returns
// true, and returns them with the index of that atom (or len(atoms)).
func buildUntil(atoms []atom, i int, end func(*atom) bool) ([]node, int) {
	var nodes []node
	for i < len(atoms) {
		a := &atoms[i]
		if end != nil && end(a) {
			return nodes, i
		}
		switch {
		case a.kind == kindOpen:
			kids, j := buildUntil(atoms, i+1, func(a *atom) bool { return a.kind == kindClose })
			n := node{atom: a, kids: kids, open: true}
			if j < len(atoms) {
				n.end = &atoms[j]
			}
			nodes = append(nodes, n)
			i = min(j+1, len(atoms))
		case a.is("CASE"):
			// A ')' which isn't the CASE's own closes a group around it, so
			// it ends the CASE too.
			kids, j := buildUntil(atoms, i+1, func(a *atom) bool { return a.is("END") || a.kind == kindClose })
			if j == len(atoms) || !atoms[j].is("END") {
				// No END: leave the words as they are.
				nodes = append(nodes, node{atom: a})
				i++
				continue
			}
			nodes = append(nodes, node{atom: a, kids: kids, end: &atoms[j], open: true})
			i = j + 1
		default:
			nodes = append(nodes, node{atom: a})
			i++
		}
	}
	return nodes, i
}

// firstWord returns the upper case first word of nodes, skipping comments.
func firstWord(nodes []node) string {
	for i := range nodes {
		switch {
		case nodes[i].atom.isComment():
		case nodes[i].open:
			return ""
		default:
			return nodes[i].atom.word
		}
	}
	return ""
}

// atomDoc returns the doc for a single atom.
func atomDoc(a *atom) doc {
	switch {
	case a.kind == kindLineComment:
		return lineComment(a.text)
	case strings.ContainsAny(a.text, "\n\r"):
		return verbatim(a.text)
	}
	return text(a.text)
}

// before returns what to print before a: d, which the layout prefers, if a
// may follow the atom before it at a space or a line break, and otherwise
// what its gap allows.
func before(a *atom, d doc) doc {
	switch a.gap {
	case gapNone:
		return nil
	case gapSpace:
		return space
	case gapLine:
		return hardLine{}
	}
	return d
}

// sep returns what separates two adjacent nodes in a flow: nothing, a space,
// a line break, or a line where the flow may wrap.
func sep(prev, next *node) doc {
	switch n := next.atom; {
	case prev.last().kind == kindLineComment:
		return hardLine{}
	case n.gap != gapAny:
		return before(n, nil)
	case prev.last().isComment(), next.open, n.is("AS") && n.keyword:
		// A parenthesis or CASE stays on the line, and breaks inside
		// instead, and an alias stays with what it names.
		return space
	}
	return spaceLine
}

// flow lays out nodes as running text which wraps where it must, with
// continuation lines indented one level.
func (f *formatter) flow(nodes []node) doc {
	return f.flowAfter(nodes, false)
}

// flowAfter lays out nodes as flow does. With wrap, they follow other text
// on their line, from which a space separates them, or a line break if they
// have to wrap.
func (f *formatter) flowAfter(nodes []node, wrap bool) doc {
	var (
		out   concat
		chunk concat
		fill  = wrap // whether chunk follows a place where the flow may wrap
	)
	flush := func() {
		switch {
		case len(chunk) == 0:
		case fill:
			out = append(out, fillGroup{nest{spaceLine}, chunk})
		default:
			out = append(out, chunk...)
		}
		chunk = nil
	}
	var prev *node // the last node which isn't a comment
	for i := range nodes {
		if i > 0 {
			switch s := sep(&nodes[i-1], &nodes[i]); s {
			case nil:
			case spaceLine:
				flush()
				fill = true
			default:
				chunk = append(chunk, s)
			}
		}
		chunk = append(chunk, f.node(&nodes[i], prev))
		if !nodes[i].atom.isComment() {
			prev = &nodes[i]
		}
	}
	flush()
	return out
}

// node lays out n, which follows prev, or nothing if prev is nil.
func (f *formatter) node(n, prev *node) doc {
	switch {
	case !n.open:
		return atomDoc(n.atom)
	case n.isCase():
		return f.caseExpr(n)
	}
	// In a river, a query in parentheses is aligned to them, except the
	// query of a common table expression, after AS, whose parenthesis can be
	// far to the right.
	return f.paren(n, f.river && (prev == nil || !prev.isKeyword("AS")))
}

func closing(n *node, d doc) doc {
	if n.end == nil {
		return nil
	}
	return concat{before(n.end, d), atomDoc(n.end)}
}

// paren lays out a parenthesized group: on one line if it fits, and otherwise
// with its contents indented on the lines between the parentheses. With
// alignQuery, a query inside starts right after the opening parenthesis and
// is aligned to it instead.
func (f *formatter) paren(n *node, alignQuery bool) doc {
	if len(n.kids) == 0 {
		return concat{atomDoc(n.atom), closing(n, nil)}
	}
	kids := n.kids
	// Comments on the line of the opening parenthesis stay there.
	open := concat{atomDoc(n.atom)}
	for len(kids) > 0 && kids[0].trailingComment() {
		open = append(open, before(kids[0].atom, space), atomDoc(kids[0].atom))
		kids = kids[1:]
	}
	if len(kids) == 0 {
		return group{concat{open, closing(n, softLine)}}
	}
	var inner doc
	switch first := firstWord(kids); {
	case queryStart[first]:
		if alignQuery && len(open) == 1 {
			return concat{open, align{f.query(kids)}, closing(n, nil)}
		}
		inner = f.query(kids)
	case n.columns && hasKind(kids, kindComma):
		inner = f.columns(kids)
	case first == "PARTITION" || first == "ORDER":
		inner = f.windowSpec(kids)
	case hasKind(kids, kindSemicolon):
		inner = f.statementList(kids)
	case hasKind(kids, kindComma):
		inner = f.list(kids, true)
	case hasCondition(kids):
		inner = f.conditions(kids)
	default:
		inner = f.flow(kids)
	}
	return group{concat{open, nest{concat{before(kids[0].atom, softLine), inner}}, closing(n, softLine)}}
}

// windowSpec lays out a window definition with PARTITION BY, ORDER BY and the
// frame each on its own line when they don't fit on one line.
func (f *formatter) windowSpec(nodes []node) doc {
	var out concat
	start := 0
	for i := 1; i <= len(nodes); i++ {
		if i < len(nodes) && !windowClause(&nodes[i]) {
			continue
		}
		if start > 0 {
			out = append(out, before(nodes[start].atom, spaceLine))
		}
		out = append(out, f.flow(nodes[start:i]))
		start = i
	}
	return out
}

// windowClause reports whether n starts a part of a window definition after
// its PARTITION BY: ORDER BY, or a frame in ROWS, RANGE or GROUPS.
func windowClause(n *node) bool {
	return n.isKeyword("ORDER") || n.isKeyword("ROWS") || n.isKeyword("RANGE") || n.isKeyword("GROUPS")
}

// queryStart are the words which start a query.
var queryStart = wordSet(`SELECT WITH VALUES TABLE`)

// dmlStart are the words which start a statement laid out as a query.
var dmlStart = wordSet(`SELECT WITH VALUES TABLE INSERT REPLACE UPDATE DELETE MERGE`)

func hasKind(nodes []node, k kind) bool {
	for i := range nodes {
		if !nodes[i].open && nodes[i].atom.kind == k {
			return true
		}
	}
	return false
}

// opSep returns the space after an operator such as AND, or nothing if the
// nodes which follow it touch it.
func opSep(nodes []node) doc {
	if len(nodes) == 0 {
		return nil
	}
	return before(nodes[0].atom, space)
}

// statementList lays out statements separated by semicolons inside
// parentheses, as in the actions of a PostgreSQL rule, one per line.
func (f *formatter) statementList(nodes []node) doc {
	var out concat
	start := 0
	for i := 0; i <= len(nodes); i++ {
		if i < len(nodes) && (nodes[i].open || nodes[i].atom.kind != kindSemicolon) {
			continue
		}
		part := nodes[start:i]
		if len(part) > 0 {
			if start > 0 {
				out = append(out, before(part[0].atom, hardLine{}))
			}
			if dmlStart[firstWord(part)] {
				out = append(out, f.query(part))
			} else {
				out = append(out, f.flow(part))
			}
		}
		if i < len(nodes) {
			out = append(out, atomDoc(nodes[i].atom))
		}
		start = i + 1
	}
	return out
}

// item is one element of a comma separated list, with the comma which ends
// it and any comments on the same line after that comma.
type item struct {
	nodes    []node
	comma    *atom
	trailing []node
}

// first returns the first atom of the item.
func (it *item) first() *atom {
	if len(it.nodes) > 0 {
		return it.nodes[0].atom
	}
	return it.comma
}

func splitList(nodes []node) []item {
	var (
		items []item
		cur   item
	)
	for i := 0; i < len(nodes); i++ {
		n := &nodes[i]
		if n.open || n.atom.kind != kindComma {
			cur.nodes = append(cur.nodes, *n)
			continue
		}
		cur.comma = n.atom
		if len(items) > 0 && onlyComments(cur.nodes) {
			// An item of nothing but comments, as in a, /* x */, b: they
			// follow the comma before them, where formatting puts them.
			prev := &items[len(items)-1]
			prev.trailing = append(prev.trailing, cur.nodes...)
			cur.nodes = nil
		}
		for i+1 < len(nodes) && nodes[i+1].trailingComment() {
			i++
			cur.trailing = append(cur.trailing, nodes[i])
		}
		items = append(items, cur)
		cur = item{}
	}
	if len(cur.nodes) > 0 || len(items) == 0 {
		items = append(items, cur)
	}
	return items
}

// onlyComments reports whether nodes are one or more comments and nothing
// else.
func onlyComments(nodes []node) bool {
	for i := range nodes {
		if nodes[i].open || !nodes[i].atom.isComment() {
			return false
		}
	}
	return len(nodes) > 0
}

// list lays out a comma separated list with one item per line when it
// doesn't fit. A list of single words or literals, without comments, fills
// lines instead when fill is set.
func (f *formatter) list(nodes []node, fill bool) doc {
	items := splitList(nodes)
	for i := range items {
		it := &items[i]
		if len(it.nodes) != 1 || len(it.trailing) > 0 || it.nodes[0].open || it.nodes[0].atom.isComment() {
			fill = false
		}
	}
	return f.items(items, fill, func(i int) doc { return f.flow(items[i].nodes) })
}

// items lays out the items of a list, each as body returns it, followed by
// its comma and the comments after that: one per line when they don't fit on
// one line, or filling lines when fill is set.
func (f *formatter) items(items []item, fill bool, body func(i int) doc) doc {
	var out concat
	for i := range items {
		it := &items[i]
		d := concat{body(i)}
		if it.comma != nil {
			d = append(d, before(it.comma, nil), atomDoc(it.comma))
		}
		for j := range it.trailing {
			if j == 0 {
				d = append(d, before(it.trailing[j].atom, space))
			} else {
				d = append(d, sep(&it.trailing[j-1], &it.trailing[j]))
			}
			d = append(d, f.node(&it.trailing[j], nil))
		}
		switch br := before(it.first(), spaceLine); {
		case i == 0:
			out = append(out, d...)
		case fill:
			out = append(out, group{concat{br, d}})
		default:
			out = append(out, br, d)
		}
	}
	return out
}

// hasCondition reports whether nodes are joined by AND or OR.
func hasCondition(nodes []node) bool {
	return len(splitConditions(nodes)) > 1
}

// term is an operand of AND or OR, with the operator before it.
type term struct {
	op    *atom
	nodes []node
}

// splitConditions splits nodes at each AND and OR, except the AND of
// BETWEEN ... AND.
func splitConditions(nodes []node) []term {
	terms := []term{{}}
	between := false
	for i := range nodes {
		n := &nodes[i]
		switch {
		case n.isWord("BETWEEN"):
			between = true
		case n.isWord("AND") && between:
			between = false
		case n.isWord("AND") || n.isWord("OR"):
			terms = append(terms, term{op: n.atom})
			continue
		}
		t := &terms[len(terms)-1]
		t.nodes = append(t.nodes, *n)
	}
	return terms
}

// conditions lays out operands joined by AND and OR with one operand per
// line, each after its operator, when they don't fit on one line.
func (f *formatter) conditions(nodes []node) doc {
	terms := splitConditions(nodes)
	out := concat{f.flow(terms[0].nodes)}
	for i, t := range terms[1:] {
		if i > 0 || len(terms[0].nodes) > 0 {
			out = append(out, before(t.op, spaceLine))
		}
		out = append(out, atomDoc(t.op), opSep(t.nodes), f.flow(t.nodes))
	}
	return out
}

// caseExpr lays out CASE ... END with each WHEN and ELSE on its own line,
// indented, when it doesn't fit on one line.
func (f *formatter) caseExpr(n *node) doc {
	var (
		arms [][]node
		head []node
	)
	for i := range n.kids {
		k := &n.kids[i]
		if k.isWord("WHEN") || k.isWord("ELSE") {
			arms = append(arms, nil)
		}
		if len(arms) == 0 {
			head = append(head, *k)
		} else {
			arms[len(arms)-1] = append(arms[len(arms)-1], *k)
		}
	}
	out := concat{atomDoc(n.atom)}
	if len(head) > 0 {
		out = append(out, before(head[0].atom, space), f.flow(head))
	}
	var body concat
	for _, arm := range arms {
		body = append(body, before(arm[0].atom, spaceLine), f.flow(arm))
	}
	return group{append(out, nest{body}, closing(n, spaceLine))}
}
