// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package format

import "slices"

type formatter struct {
	// river right-aligns the clause keywords of each query.
	river bool
	// width is the line width, and step the width of one level of
	// indentation, in columns.
	width, step int
}

// statement lays out the atoms of one statement, without its semicolon.
// object is the index of the atom which names the type of object a CREATE
// or ALTER statement is for, or -1.
func (f *formatter) statement(atoms []atom, object int) doc {
	nodes := buildNodes(atoms)
	if len(nodes) == 0 {
		return nil
	}
	switch first := firstWord(nodes); {
	case first == "" && nodes[0].open, dmlStart[first]:
		return f.query(nodes)
	case first == "BEGIN" && wordAt(nodes, 1, "NOT"):
		return f.block(atoms)
	case first == "ALTER" && wordAt(nodes, 1, "TABLE"):
		return f.alterTable(nodes)
	case object >= 0:
		return f.create(atoms, nodes, object)
	}
	return f.flow(nodes)
}

// substatement lays out a statement inside another one, as in a routine's
// body.
func (f *formatter) substatement(atoms []atom) doc {
	return f.statement(atoms, scanHead(atoms).object)
}

// wordAt reports whether the i-th node which isn't a comment is the keyword
// word.
func wordAt(nodes []node, i int, word string) bool {
	for j := range nodes {
		if nodes[j].atom.isComment() {
			continue
		}
		if i == 0 {
			return nodes[j].isKeyword(word)
		}
		i--
	}
	return false
}

// create lays out a CREATE or ALTER statement whose object type is named by
// atoms[object].
func (f *formatter) create(atoms []atom, nodes []node, object int) doc {
	i := slices.IndexFunc(nodes, func(n node) bool { return n.atom == &atoms[object] })
	if i < 0 {
		return f.flow(nodes)
	}
	word := atoms[object].word
	if nodes[0].atom.word == "ALTER" && word != "EVENT" {
		return f.flow(nodes)
	}
	switch word {
	case "TABLE", "VIEW":
		if as := asQuery(nodes); as >= 0 {
			return group{concat{f.flow(nodes[:as+1]), before(nodes[as+1].atom, spaceLine), f.query(nodes[as+1:])}}
		}
		if c := columnList(nodes, i); word == "TABLE" && c >= 0 {
			nodes[c].columns = true
		}
	case "INDEX":
		return f.index(nodes, i)
	case "FUNCTION", "PROCEDURE":
		return f.routine(atoms, nodes, i, routineOptions)
	case "TRIGGER":
		return f.routine(atoms, nodes, i, triggerOptions)
	case "EVENT":
		return f.routine(atoms, nodes, i, eventOptions)
	case "POLICY":
		return f.routine(atoms, nodes, i, policyOptions)
	}
	return f.flow(nodes)
}

// asQuery returns the index of the AS which a query follows, as in CREATE
// VIEW v AS SELECT, or -1.
func asQuery(nodes []node) int {
	for i := 0; i+1 < len(nodes); i++ {
		if !nodes[i].isKeyword("AS") {
			continue
		}
		if n := &nodes[i+1]; (n.open && queryStart[firstWord(n.kids)]) || (!n.open && n.atom.keyword && queryStart[n.atom.word]) {
			return i
		}
	}
	return -1
}

// indexClauses are the keywords which start a clause of CREATE INDEX.
var indexClauses = wordSet(`ON USING INCLUDE NULLS WITH TABLESPACE WHERE`)

// index lays out CREATE INDEX, whose INDEX is nodes[object]: on one line if
// it fits, and otherwise with each clause, from the table after ON to the
// condition after WHERE, on a line of its own, indented.
func (f *formatter) index(nodes []node, object int) doc {
	parts := [][]node{nil}
	where := false
	for i := range nodes {
		n := &nodes[i]
		if i > object && !where && !n.open && n.atom.keyword && indexClauses[n.atom.word] && n.atom.gap == gapAny {
			parts = append(parts, nil)
			where = n.atom.word == "WHERE"
		}
		parts[len(parts)-1] = append(parts[len(parts)-1], *n)
	}
	var clauses concat
	for _, p := range parts[1:] {
		clauses = append(clauses, spaceLine)
		if p[0].isWord("WHERE") && len(p) > 1 {
			clauses = append(clauses, group{concat{atomDoc(p[0].atom), nest{concat{before(p[1].atom, spaceLine), f.conditions(p[1:])}}}})
		} else {
			clauses = append(clauses, f.flow(p))
		}
	}
	return group{concat{f.flow(parts[0]), nest{clauses}}}
}

// alterTable lays out ALTER TABLE with one action per line when they don't
// fit on one line.
func (f *formatter) alterTable(nodes []node) doc {
	i := 0
	for i < len(nodes) && !nodes[i].isWord("TABLE") {
		i++
	}
	i++
	for i < len(nodes) && (nodes[i].isKeyword("IF") || nodes[i].isKeyword("EXISTS") || nodes[i].isKeyword("ONLY")) {
		i++
	}
	// The table's name, which may be several atoms, as in a.b.
	if i < len(nodes) {
		i++
		for i < len(nodes) && nodes[i].atom.glued() {
			i++
		}
	}
	if i >= len(nodes) {
		return f.flow(nodes)
	}
	return group{concat{f.flow(nodes[:i]), nest{concat{before(nodes[i].atom, spaceLine), f.list(nodes[i:], false)}}}}
}

var (
	routineOptions = wordSet(`
		RETURNS LANGUAGE AS IMMUTABLE STABLE VOLATILE STRICT CALLED SECURITY PARALLEL COST ROWS SET
		LEAKPROOF NOT WINDOW SUPPORT RETURN DETERMINISTIC NO READS MODIFIES CONTAINS COMMENT SQL
		TRANSFORM EXTERNAL
	`)
	triggerOptions = wordSet(`BEFORE AFTER INSTEAD FOR WHEN EXECUTE REFERENCING FROM DEFERRABLE NOT INITIALLY FOLLOWS PRECEDES`)
	eventOptions   = wordSet(`ON COMMENT ENABLE DISABLE DO`)
	policyOptions  = wordSet(`AS FOR TO USING WITH`)
)

// routine lays out CREATE FUNCTION, PROCEDURE, TRIGGER, EVENT or POLICY: its
// name and parameters, then its options, one per line and indented when
// they don't fit on one line, then any body below them.
func (f *formatter) routine(atoms []atom, nodes []node, object int, options map[string]bool) doc {
	// The head runs to the name, and the parameter list if there is one.
	i := object + 1
	for i < len(nodes) && (nodes[i].isKeyword("IF") || nodes[i].isKeyword("NOT") || nodes[i].isKeyword("EXISTS")) {
		i++
	}
	if i < len(nodes) {
		i = nameEnd(nodes, i)
		if i < len(nodes) && nodes[i].open && !nodes[i].isCase() {
			i++
		}
		// A policy's table is part of its name.
		if nodes[object].atom.word == "POLICY" && i+1 < len(nodes) && nodes[i].isWord("ON") {
			i = nameEnd(nodes, i+1)
		}
	}
	head := nodes[:min(i, len(nodes))]
	var (
		opts [][]node
		body []atom // a BEGIN ... END body
		rest []node // a body of one statement
		do   *atom  // the DO before an event's body
	)
	for ; i < len(nodes); i++ {
		n := &nodes[i]
		if n.isKeyword("BEGIN") {
			body = tail(atoms, n.atom)
			break
		}
		if !n.open && n.atom.keyword && options[n.atom.word] && !continuesOption(opts, n) {
			if n.atom.word == "DO" {
				do, rest = n.atom, nodes[i+1:]
				break
			}
			opts = append(opts, nil)
		}
		if len(opts) == 0 {
			opts = append(opts, nil)
		}
		opts[len(opts)-1] = append(opts[len(opts)-1], *n)
		if options["EXECUTE"] && forEachRowDone(opts[len(opts)-1]) && i+1 < len(nodes) && !nodes[i+1].open && !continuesTrigger(&nodes[i+1]) {
			rest = nodes[i+1:]
			break
		}
	}
	var optDocs concat
	for _, o := range opts {
		optDocs = append(optDocs, before(o[0].atom, spaceLine), f.flow(o))
	}
	out := concat{group{concat{f.flow(head), nest{optDocs}}}}
	switch {
	case do != nil:
		// An event's body follows DO, on a line of its own.
		out = append(out, before(do, hardLine{}), atomDoc(do))
		switch {
		case len(rest) == 0:
		case rest[0].isKeyword("BEGIN"):
			out = append(out, before(rest[0].atom, hardLine{}), f.block(tail(atoms, rest[0].atom)))
		default:
			out = append(out, group{nest{concat{before(rest[0].atom, spaceLine), f.substatement(tail(atoms, rest[0].atom))}}})
		}
	case body != nil:
		out = append(out, before(&body[0], hardLine{}), f.block(body))
	case len(rest) > 0:
		out = append(out, nest{concat{before(rest[0].atom, hardLine{}), f.substatement(tail(atoms, rest[0].atom))}})
	}
	return out
}

// nameEnd returns the index of the node after the name which starts at
// nodes[i], which may be several atoms, as in a.b.
func nameEnd(nodes []node, i int) int {
	for i++; i < len(nodes) && nodes[i].atom.glued() && !nodes[i].open; i++ {
	}
	return i
}

// continuesOption reports whether n belongs to the option before it rather
// than starting another, as the SET of CHARACTER SET or the NOT of RETURNS
// NOT NULL.
func continuesOption(opts [][]node, n *node) bool {
	if len(opts) == 0 {
		return false
	}
	o := opts[len(opts)-1]
	last := &o[len(o)-1]
	switch n.atom.word {
	case "NOT", "NO":
		return last.isWord("RETURNS") || (n.atom.word == "NOT" && last.isWord("IS"))
	case "SET":
		return last.isWord("CHARACTER")
	case "SQL":
		return last.isWord("NO") || last.isWord("CONTAINS") || last.isWord("READS") || last.isWord("MODIFIES")
	case "AS":
		return last.isWord("RETURNS") || (o[0].isWord("RETURNS") && last.isWord("TABLE"))
	case "FROM", "ROWS":
		return o[0].isWord("SET")
	case "INITIALLY":
		return o[0].isWord("DEFERRABLE") || o[0].isWord("NOT")
	}
	return false
}

// forEachRowDone reports whether a trigger option is a complete FOR EACH ROW
// or FOR EACH STATEMENT, or a FOLLOWS or PRECEDES clause after it.
func forEachRowDone(opt []node) bool {
	last := &opt[len(opt)-1]
	switch {
	case opt[0].isWord("FOR"):
		return last.isWord("ROW") || last.isWord("STATEMENT")
	case opt[0].isWord("FOLLOWS"), opt[0].isWord("PRECEDES"):
		return len(opt) >= 2
	}
	return false
}

// continuesTrigger reports whether n continues a trigger's options rather
// than starting the single statement of a MySQL trigger's body.
func continuesTrigger(n *node) bool {
	if n.atom.isComment() {
		return true
	}
	return n.isKeyword("WHEN") || n.isKeyword("EXECUTE") || n.isKeyword("BEGIN") || n.isKeyword("FOLLOWS") || n.isKeyword("PRECEDES")
}
