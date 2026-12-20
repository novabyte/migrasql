// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package format

import "strings"

type bodyKind int

const (
	bodyFlow       bodyKind = iota // running text after the keyword
	bodyList                       // comma separated items, one per line
	bodyConditions                 // operands of AND and OR, one per line
	bodyFrom                       // tables and joins, one per line
	bodyWith                       // common table expressions
)

// verb is the kind of statement a query is, as a set of bits.
type verb uint8

const (
	verbSelect verb = 1 << iota
	verbInsert
	verbUpdate
	verbDelete
	verbMerge
)

// clauseDef describes a clause of a query, which starts with the words of
// its keyword.
type clauseDef struct {
	words []string
	body  bodyKind
	// only limits the clause to these kinds of statement, if it isn't zero.
	only verb
}

// clauseDefs lists the clauses, longest keyword first where one keyword
// starts another.
var clauseDefs = func() []clauseDef {
	defs := []struct {
		words string
		body  bodyKind
		only  verb
	}{
		{"WITH RECURSIVE", bodyWith, 0},
		{"WITH", bodyWith, 0},
		{"SELECT DISTINCT ON", bodyList, 0},
		{"SELECT DISTINCT", bodyList, 0},
		{"SELECT ALL", bodyList, 0},
		{"SELECT", bodyList, 0},
		{"INSERT OR REPLACE INTO", bodyFlow, 0},
		{"INSERT OR IGNORE INTO", bodyFlow, 0},
		{"INSERT IGNORE INTO", bodyFlow, 0},
		{"INSERT INTO", bodyFlow, 0},
		{"REPLACE INTO", bodyFlow, 0},
		{"MERGE INTO", bodyFlow, 0},
		{"DELETE FROM", bodyFlow, 0},
		{"UPDATE", bodyFlow, 0},
		{"DO UPDATE SET", bodyList, 0},
		{"DO NOTHING", bodyFlow, 0},
		{"ON DUPLICATE KEY UPDATE", bodyList, 0},
		{"ON CONFLICT", bodyFlow, 0},
		{"SET", bodyList, verbInsert | verbUpdate},
		{"FROM", bodyFrom, 0},
		{"USING", bodyFrom, verbDelete | verbMerge},
		{"ON", bodyConditions, verbMerge},
		{"WHEN", bodyFlow, verbMerge},
		{"INTO", bodyFlow, verbSelect},
		{"WHERE", bodyConditions, 0},
		{"GROUP BY", bodyList, 0},
		{"HAVING", bodyConditions, 0},
		{"WINDOW", bodyList, 0},
		{"UNION ALL", bodyFlow, 0},
		{"UNION DISTINCT", bodyFlow, 0},
		{"UNION", bodyFlow, 0},
		{"INTERSECT ALL", bodyFlow, 0},
		{"INTERSECT", bodyFlow, 0},
		{"EXCEPT ALL", bodyFlow, 0},
		{"EXCEPT", bodyFlow, 0},
		{"ORDER BY", bodyList, 0},
		{"LIMIT", bodyFlow, 0},
		{"OFFSET", bodyFlow, 0},
		{"FETCH", bodyFlow, 0},
		{"FOR NO KEY UPDATE", bodyFlow, 0},
		{"FOR KEY SHARE", bodyFlow, 0},
		{"FOR UPDATE", bodyFlow, 0},
		{"FOR SHARE", bodyFlow, 0},
		{"RETURNING", bodyList, 0},
		{"DEFAULT VALUES", bodyFlow, 0},
		{"VALUES", bodyList, 0},
	}
	out := make([]clauseDef, len(defs))
	for i, d := range defs {
		out[i] = clauseDef{strings.Fields(d.words), d.body, d.only}
	}
	return out
}()

type clause struct {
	def  *clauseDef
	kw   []node // the keyword's words, and the DISTINCT ON list
	body []node
}

// clause lays out a clause. In a river, its keyword is right aligned to
// width, the width of the longest keyword in the query.
func (f *formatter) clause(c *clause, width int) doc {
	head := concat{f.flow(c.kw)}
	if f.align && !c.kw[0].atom.glued() {
		head = concat{pad(width - len(keywordText(c.kw))), head}
	}
	body := c.body
	// Comments on the keyword's line stay there. In a river they start the
	// body instead, which keeps it in the river's column.
	for !f.align && len(body) > 0 && body[0].trailingComment() {
		head = append(head, before(body[0].atom, space), atomDoc(body[0].atom))
		body = body[1:]
	}
	if len(body) == 0 {
		return head
	}
	// inline separates the keyword from a body on its line, and line from a
	// body indented below it.
	inline, line := before(body[0].atom, space), before(body[0].atom, spaceLine)
	if _, ok := inline.(hardLine); ok && f.align {
		inline = concat{inline, pad(width + 1)} // the body stays in the river's column
	}
	switch c.def.body {
	case bodyWith:
		return concat{head, inline, f.list(body, false)}
	case bodyFlow:
		if f.align {
			return concat{head, inline, align{f.flow(body)}}
		}
		return concat{head, inline, f.flow(body)}
	case bodyConditions:
		if f.align {
			return concat{head, inline, f.riverConditions(body, width)}
		}
		return concat{head, nest{concat{line, f.conditions(body)}}}
	}
	var d doc
	if c.def.body == bodyFrom {
		d = f.from(body)
	} else {
		d = f.list(body, false)
	}
	if f.align {
		return concat{head, inline, align{d}}
	}
	return concat{head, nest{concat{line, d}}}
}

// queryKind returns the kind of statement the query is, for the clauses
// which apply to some kinds only.
func queryKind(nodes []node) verb {
	for i := range nodes {
		n := &nodes[i]
		if n.open || !n.atom.keyword {
			continue
		}
		if i > 0 {
			// An action of MERGE, ON CONFLICT DO UPDATE, MySQL's ON
			// DUPLICATE KEY UPDATE, or FOR UPDATE.
			p := &nodes[i-1]
			if p.isWord("THEN") || (n.atom.word == "UPDATE" && (p.isWord("FOR") || p.isWord("DO") || p.isWord("KEY"))) {
				continue
			}
		}
		switch n.atom.word {
		case "INSERT", "REPLACE":
			return verbInsert
		case "UPDATE":
			return verbUpdate
		case "DELETE":
			return verbDelete
		case "MERGE":
			return verbMerge
		}
	}
	return verbSelect
}

// splitClauses splits the nodes of a query into the nodes before its first
// clause, if any, and its clauses.
func splitClauses(nodes []node) ([]node, []clause) {
	kind := queryKind(nodes)
	var (
		pre     []node
		clauses []clause
	)
	for i := 0; i < len(nodes); {
		def, n := matchClause(nodes, i, kind)
		switch {
		case def != nil:
			if def.words[0] == "SELECT" && def.words[n-1] == "ON" && i+n < len(nodes) && nodes[i+n].open {
				n++ // the list of DISTINCT ON stays with the keyword
			}
			clauses = append(clauses, clause{def: def, kw: nodes[i : i+n]})
			i += n
			continue
		case len(clauses) == 0:
			pre = append(pre, nodes[i])
		default:
			c := &clauses[len(clauses)-1]
			c.body = append(c.body, nodes[i])
		}
		i++
	}
	return pre, clauses
}

// matchClause returns the clause which starts at nodes[i], and the number of
// its keyword's words.
func matchClause(nodes []node, i int, kind verb) (*clauseDef, int) {
	if nodes[i].open || !nodes[i].atom.keyword {
		return nil, 0
	}
	if i > 0 {
		p := &nodes[i-1]
		switch {
		case p.isWord("THEN"):
			return nil, 0 // a MERGE action
		case !p.open && ((p.atom.kind == kindOperator && p.atom.text != "*") || p.atom.kind == kindComma):
			return nil, 0 // an expression, as in MySQL's VALUES(column)
		}
	}
	for d := range clauseDefs {
		def := &clauseDefs[d]
		switch {
		case def.only != 0 && def.only&kind == 0:
		case def.words[0] == "WITH" && i != 0:
		case def.words[0] == "FROM" && i >= 2 && nodes[i-1].isWord("DISTINCT") && nodes[i-2].isWord("IS"):
		case matchWords(nodes, i, def.words):
			return def, len(def.words)
		}
	}
	return nil, 0
}

func matchWords(nodes []node, i int, words []string) bool {
	if i+len(words) > len(nodes) {
		return false
	}
	for j, w := range words {
		if !nodes[i+j].isKeyword(w) {
			return false
		}
	}
	return true
}

// query lays out a query clause by clause: on one line if it fits, and
// otherwise with each clause on its own line.
func (f *formatter) query(nodes []node) doc {
	pre, clauses := splitClauses(nodes)
	width := 0
	for i := range clauses {
		if !outsideRiver(&clauses[i]) {
			width = max(width, len(keywordText(clauses[i].kw)))
		}
	}
	var out concat
	if len(pre) > 0 {
		out = append(out, f.flow(pre))
	}
	for i := range clauses {
		c := &clauses[i]
		if len(out) > 0 {
			out = append(out, before(c.kw[0].atom, spaceLine))
		}
		if outsideRiver(c) {
			out = append(out, f.clause(c, len(keywordText(c.kw))))
		} else {
			out = append(out, f.clause(c, width))
		}
	}
	if f.align {
		return group{align{out}}
	}
	return group{out}
}

// outsideRiver reports whether a clause starts at the left of a river rather
// than being aligned in it: WITH, which comes before the query, and UNION,
// INTERSECT and EXCEPT, which come between two.
func outsideRiver(c *clause) bool {
	switch c.def.words[0] {
	case "WITH", "UNION", "INTERSECT", "EXCEPT":
		return true
	}
	return false
}

// keywordText returns the text of a clause keyword as printed on one line.
func keywordText(kw []node) string {
	words := make([]string, 0, len(kw))
	for i := range kw {
		if kw[i].open {
			break
		}
		words = append(words, kw[i].atom.text)
	}
	return strings.Join(words, " ")
}

// riverConditions lays out the operands of AND and OR with each operator
// right aligned in the river.
func (f *formatter) riverConditions(nodes []node, width int) doc {
	terms := splitConditions(nodes)
	out := concat{align{f.flow(terms[0].nodes)}}
	for i, t := range terms[1:] {
		if !t.op.glued() && (i > 0 || len(terms[0].nodes) > 0) {
			out = append(out, spaceLine, pad(width-len(t.op.text)))
		}
		out = append(out, atomDoc(t.op), opSep(t.nodes), align{f.flow(t.nodes)})
	}
	return out
}

// joinWords are the words a join can start with.
var joinWords = wordSet(`JOIN LEFT RIGHT FULL INNER CROSS NATURAL STRAIGHT_JOIN`)

// from lays out the tables of a FROM clause, with each join on its own line,
// and the conditions of a join indented below it when they don't fit.
func (f *formatter) from(nodes []node) doc {
	var (
		items [][]node
		cur   []node
	)
	for i := range nodes {
		n := &nodes[i]
		switch {
		case !n.open && n.atom.kind == kindComma:
			items = append(items, append(cur, *n))
			cur = nil
			continue
		case startsJoin(nodes[i:]) && len(cur) > 0 && (!startsJoin(cur) || joinEnded(cur)):
			items = append(items, cur)
			cur = nil
		}
		cur = append(cur, *n)
	}
	if len(cur) > 0 {
		items = append(items, cur)
	}
	var out concat
	for i, it := range items {
		if i > 0 {
			out = append(out, before(it[0].atom, spaceLine))
		}
		out = append(out, f.fromItem(it))
	}
	return out
}

// startsJoin reports whether nodes start with a join keyword.
func startsJoin(nodes []node) bool {
	return len(nodes) > 0 && !nodes[0].open && nodes[0].atom.keyword && joinWords[nodes[0].atom.word]
}

// joinEnded reports whether a join's own keywords are complete, so that a
// following join word starts another join.
func joinEnded(nodes []node) bool {
	for i := range nodes {
		if nodes[i].isWord("JOIN") || nodes[i].isWord("STRAIGHT_JOIN") {
			return true
		}
	}
	return false
}

// fromItem lays out a table or a join, with the condition after ON indented
// below it when it doesn't fit on the line.
func (f *formatter) fromItem(nodes []node) doc {
	for i := range nodes {
		if nodes[i].isKeyword("ON") && i+1 < len(nodes) {
			return group{concat{f.flow(nodes[:i+1]), opSep(nodes[i+1:]), nest{f.conditions(nodes[i+1:])}}}
		}
	}
	return f.flow(nodes)
}
