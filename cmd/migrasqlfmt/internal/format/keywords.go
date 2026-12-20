// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package format

import "strings"

// keywords are the words printed in upper case wherever they are in keyword
// position. Data types, function names and words which are commonly also
// table or column names are left out, or listed in softKeywords, so that the
// formatter doesn't change their case: MySQL table names are case sensitive
// on most systems, unlike its keywords.
var keywords = wordSet(`
	ABORT ADD AFTER AGGREGATE ALGORITHM ALL ALTER ALWAYS ANALYZE AND ANY ARRAY AS ASC
	ASYMMETRIC ATOMIC ATTACH AUTHORIZATION AUTO_INCREMENT AUTOINCREMENT
	BEFORE BEGIN BETWEEN BOTH BY
	CALL CALLED CASCADE CASE CAST CHARSET CHECK CLUSTER COLLATE COLUMN COMMIT CONCURRENTLY
	CONFLICT CONSTRAINT CONSTRAINTS CONTINUE COPY CREATE CROSS CURRENT_DATE CURRENT_ROLE
	CURRENT_TIME CURRENT_TIMESTAMP CURRENT_USER CURSOR CYCLE
	DEALLOCATE DECLARE DEFAULT DEFERRABLE DEFERRED DEFINER DELETE DESC DETACH DETERMINISTIC
	DISABLE DISTINCT DO DROP DUPLICATE
	EACH ELSE ELSEIF ELSIF ENABLE END ENGINE ESCAPE EXCEPT EXCLUDE EXCLUDING EXECUTE
	EXISTS EXIT EXPLAIN
	FAIL FALSE FETCH FILTER FIRST FOLLOWING FOR FORCE FOREIGN FROM FULL FULLTEXT FUNCTION
	GENERATED GLOB GLOBAL GRANT GROUP GROUPS
	HANDLER HAVING
	IDENTITY IF IGNORE ILIKE IMMEDIATE IMMUTABLE IN INCLUDE INCLUDING INCREMENT INDEX
	INHERITS INITIALLY INNER INOUT INSERT INSTEAD INTERSECT INTO INVOKER IS ISNULL ITERATE
	JOIN
	LAST LATERAL LEADING LEAKPROOF LEAVE LEFT LIKE LIMIT LOCAL LOCALTIME LOCALTIMESTAMP
	LOCK LOOP
	MATCHED MATERIALIZED MAXVALUE MERGE MINVALUE MODIFIES MODIFY
	NATURAL NO NOT NOTHING NOTNULL NOWAIT NULL NULLS
	OF OFFSET ON ONLY OR ORDER OUT OUTER OVER OVERRIDING OWNED
	PARALLEL PARTITION PERMISSIVE PRAGMA PRECEDING PREPARE PRIMARY PRIVILEGES PROCEDURE
	RANGE READS RECURSIVE REFERENCES REFERENCING REFRESH REINDEX RELEASE RENAME REPEAT
	REPLACE RESTART RESTRICT RESTRICTIVE RETURN RETURNING RETURNS REVOKE RIGHT ROLLBACK ROW
	ROWS
	SAVEPOINT SECURITY SELECT SESSION_USER SET SETOF SHARE SIGNAL SIMILAR SKIP SOME SPATIAL STRAIGHT_JOIN
	SQLEXCEPTION SQLSTATE SQLWARNING STABLE START STATEMENT STORED STRICT SYMMETRIC
	TABLE TABLESAMPLE TABLESPACE TEMP TEMPORARY THEN TIES TO TRAILING TRIGGER TRUE TRUNCATE
	UNBOUNDED UNION UNIQUE UNLOGGED UNTIL UPDATE USAGE USING
	VACUUM VALID VALIDATE VALUES VARIADIC VERBOSE VIRTUAL VOLATILE
	WHEN WHERE WHILE WINDOW WITH WITHIN WITHOUT
`)

// context is what surrounds a word: the significant atoms before and after
// it, as upper case words, or "" for anything else.
type context struct {
	prev, prev2, next string
	nextKind          kind
}

// softKeywords are words which are keywords only in some places, because
// they are also common names. Each reports whether its word is a keyword in
// the given context.
var softKeywords = map[string]func(c context) bool{
	"ACTION":    func(c context) bool { return c.prev == "NO" },
	"CACHE":     func(c context) bool { return c.nextKind == kindNumber },
	"CHARACTER": func(c context) bool { return c.next == "SET" },
	"COMMENT":   func(c context) bool { return c.next == "ON" || c.nextKind == kindString || c.next == "=" },
	"CONTAINS":  func(c context) bool { return c.next == "SQL" },
	"COST":      func(c context) bool { return c.nextKind == kindNumber },
	"CURRENT":   func(c context) bool { return c.next == "ROW" || c.next == "OF" },
	"DATA": func(c context) bool {
		return c.next == "TYPE" || c.prev == "NO" || (c.prev == "WITH" && c.next != "AS" && c.nextKind != kindOpen)
	},
	"DATABASE":  objectType,
	"DOMAIN":    objectType,
	"EVENT":     func(c context) bool { return objectType(c) || c.next == "TRIGGER" },
	"EVERY":     func(c context) bool { return c.prev == "SCHEDULE" },
	"EXTENSION": objectType,
	"FOUND":     func(c context) bool { return c.prev == "NOT" && c.prev2 == "FOR" },
	"SCHEDULE":  func(c context) bool { return c.prev == "ON" },
	"STARTS":    func(c context) bool { return c.nextKind == kindString },
	"ENDS":      func(c context) bool { return c.nextKind == kindString },
	"KEY": func(c context) bool {
		return c.prev == "PRIMARY" || c.prev == "FOREIGN" || c.prev == "UNIQUE" || c.prev == "DUPLICATE"
	},
	"LANGUAGE": func(c context) bool {
		return objectType(c) || c.nextKind == kindString || (c.nextKind == kindWord && !keywords[c.next])
	},
	"LEVEL":      func(c context) bool { return c.prev == "ROW" || c.prev == "ISOLATION" },
	"NEXT":       func(c context) bool { return c.prev == "FETCH" },
	"OPTION":     func(c context) bool { return c.prev == "CHECK" || c.prev == "GRANT" || c.prev == "ADMIN" },
	"OWNER":      func(c context) bool { return c.next == "TO" },
	"POLICY":     objectType,
	"RESTRICTED": func(c context) bool { return c.prev == "PARALLEL" },
	"ROLE":       func(c context) bool { return objectType(c) || c.prev == "SET" },
	"SAFE":       func(c context) bool { return c.prev == "PARALLEL" },
	"SCHEMA":     objectType,
	"SEQUENCE":   objectType,
	"SQL": func(c context) bool {
		return c.next == "SECURITY" || c.prev == "NO" || c.prev == "CONTAINS" || c.prev == "READS" || c.prev == "MODIFIES"
	},
	"TABLES":     allObjects,
	"SEQUENCES":  allObjects,
	"FUNCTIONS":  allObjects,
	"PROCEDURES": allObjects,
	"ROUTINES":   allObjects,
	"TIME":       func(c context) bool { return c.prev == "AT" },
	"TYPE": func(c context) bool {
		return objectType(c) || c.prev == "DATA" || ((c.prev2 == "COLUMN" || c.prev2 == "ALTER") && c.prev != "COLUMN" && c.prev != "ALTER")
	},
	"UNSAFE": func(c context) bool { return c.prev == "PARALLEL" },
	"USER":   objectType,
	"VIEW": func(c context) bool {
		return objectType(c) || c.prev == "REPLACE" || c.prev == "MATERIALIZED" || c.prev == "RECURSIVE"
	},
	"ZONE": func(c context) bool { return c.prev == "TIME" && c.prev2 == "AT" },
}

// allObjects reports whether a word follows ALL, as in GRANT ... ON ALL
// TABLES IN SCHEMA.
func allObjects(c context) bool {
	return c.prev == "ALL"
}

// objectType reports whether a word names the type of object of a CREATE,
// ALTER or DROP statement, or follows ON as in COMMENT ON or GRANT ... ON.
func objectType(c context) bool {
	switch c.prev {
	case "CREATE", "ALTER", "DROP":
		return c.prev2 == ""
	case "ON", "IN", "TEMP", "TEMPORARY", "UNLOGGED":
		return true
	}
	return false
}

// afterAS are the keywords which may follow AS. Any other word there is an
// alias, whatever it is called.
var afterAS = wordSet(`
	ASSIGNMENT ENUM IDENTITY IMPLICIT MATERIALIZED NOT ON PERMISSIVE RANGE RESTRICTIVE ROW
	SELECT TABLE VALUES WITH
`)

// functionLike are keywords which are also function names, so they keep their
// case when called, as in left(name, 3).
var functionLike = wordSet(`CHAR FORMAT IF INSERT LEFT MATCH MOD REPEAT REPLACE RIGHT TRUNCATE`)

func wordSet(s string) map[string]bool {
	set := make(map[string]bool)
	for w := range strings.FieldsSeq(s) {
		set[w] = true
	}
	return set
}

// blockWords are keywords only outside parentheses, where a routine's body
// is; inside them they are names, as in a parameter called begin.
var blockWords = wordSet(`BEGIN CONTINUE DECLARE ELSEIF ELSIF EXIT HANDLER ITERATE LEAVE LOOP SIGNAL UNTIL WHILE`)

// casing upper-cases the words of atoms which are keywords where they are.
// object is the index of the word which names the type of object a CREATE
// or ALTER statement is for, or -1.
func casing(atoms []atom, object int) {
	depth := 0
	for i := range atoms {
		switch a := &atoms[i]; {
		case a.kind == kindOpen:
			depth++
		case a.kind == kindClose && depth > 0:
			depth--
		case a.kind != kindWord:
		case i == object && softKeywords[a.word] != nil:
			// The type of object a CREATE or ALTER statement is for is a
			// keyword even if it is often a name, as EVENT and VIEW are.
			a.text, a.keyword = a.word, true
		case (depth == 0 || !blockWords[a.word]) && keywordAt(atoms, i):
			a.text, a.keyword = a.word, true
		}
	}
}

// keywordAt reports whether the word atoms[i] is a keyword in its place.
func keywordAt(atoms []atom, i int) bool {
	a := &atoms[i]
	prev, next := significant(atoms, i, -1), significant(atoms, i, 1)
	if a.glued() && prev >= 0 {
		switch p := &atoms[prev]; {
		case p.kind == kindPunct && (p.text == "." || p.text == "$"),
			p.kind == kindOperator && (p.text == "@" || p.text == ":" || p.text == "@@"):
			return false
		case p.kind == kindPunct && p.text == "[" && next >= 0 && atoms[next].text == "]":
			return false
		}
	}
	if next >= 0 && atoms[next].glued() {
		switch n := &atoms[next]; {
		case n.kind == kindPunct && n.text == ".":
			return false
		case n.kind == kindOpen && functionLike[a.word]:
			return false
		}
	}
	c := context{nextKind: -1}
	if prev >= 0 {
		c.prev = atoms[prev].word
		if p2 := significant(atoms, prev, -1); p2 >= 0 {
			c.prev2 = atoms[p2].word
		}
	}
	if next >= 0 {
		c.next, c.nextKind = atoms[next].word, atoms[next].kind
		if atoms[next].kind == kindOperator {
			c.next = atoms[next].text
		}
	}
	if c.prev == "AS" && prev >= 0 && atoms[prev].kind == kindWord {
		return afterAS[a.word]
	}
	if c.prev == "RETURNS" && a.word != "TABLE" && a.word != "SETOF" && a.word != "NULL" {
		return false // a data type, such as trigger
	}
	switch a.word {
	case "WITH", "WITHOUT":
		// The types timestamp WITH TIME ZONE and time WITHOUT TIME ZONE
		// keep the case of the rest of the type.
		if c.next == "TIME" || c.next == "LOCAL" {
			return false
		}
	}
	if keywords[a.word] {
		return true
	}
	if rule := softKeywords[a.word]; rule != nil {
		return rule(c)
	}
	return false
}

// significant returns the index of the nearest atom before (step -1) or
// after (step 1) atoms[i] which isn't a comment, or -1.
func significant(atoms []atom, i, step int) int {
	for i += step; i >= 0 && i < len(atoms); i += step {
		if !atoms[i].isComment() {
			return i
		}
	}
	return -1
}
