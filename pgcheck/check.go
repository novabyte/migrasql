// Copyright 2026 Christopher Molozian, and contributors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package pgcheck

import (
	"fmt"
	"slices"
	"strings"

	"github.com/novabyte/migrasql"
	"github.com/novabyte/migrasql/internal/parse"
)

// Warning is a likely problem with a statement in a migration, found by Check
// without a database.
type Warning struct {
	// ID is the ID of the migration.
	ID string
	// Direction is the section of the migration the statement is in.
	Direction migrasql.MigrationDirection
	// Statement is the position of the statement in its section, counting
	// from 1.
	Statement int
	// Line is the line of the statement in its migration file, or zero when
	// it is not known.
	Line int
	// SQL is the text of the statement.
	SQL string
	// Message describes the problem and how to fix it.
	Message string
}

// String returns the warning as one line of text, without its SQL.
func (w Warning) String() string {
	location := fmt.Sprintf("statement %d", w.Statement)
	if w.Line > 0 {
		location += fmt.Sprintf(" on line %d", w.Line)
	}
	return fmt.Sprintf("%s %s %s: %s", w.ID, w.Direction, location, w.Message)
}

// Check reports statements which PostgreSQL refuses to run inside a
// transaction block, such as CREATE INDEX CONCURRENTLY or VACUUM, in a section
// of a migration which runs in a transaction, so the migration would fail when
// it is applied or rolled back. Adding notransaction to the section's
// directive fixes each one. Warnings are returned in the order of migrations,
// with Up before Down. Call it in a test to catch these before a migration
// reaches a database:
//
//	migrations, err := source.Load()
//	...
//	for _, warning := range pgcheck.Check(migrations) {
//		t.Error(warning)
//	}
//
// Statements are recognized by their keywords, so the check is not
// exhaustive: it cannot see statements run by a DO block or a function, or
// ones which are only refused for some objects, such as REINDEX TABLE of a
// partitioned table.
func Check(migrations []*migrasql.Migration) []Warning {
	var warnings []Warning
	for _, migration := range migrations {
		if migration == nil {
			continue
		}
		for _, direction := range []migrasql.MigrationDirection{migrasql.Up, migrasql.Down} {
			statements, noTransaction := migration.UpStatements, migration.NoTransactionUp
			if direction == migrasql.Down {
				statements, noTransaction = migration.DownStatements, migration.NoTransactionDown
			}
			if noTransaction {
				continue
			}
			for i, statement := range statements {
				command := noTransactionCommand(statement)
				if command == "" {
					continue
				}
				warnings = append(warnings, Warning{
					ID:        migration.ID,
					Direction: direction,
					Statement: i + 1,
					Line:      migration.StatementLine(direction, i),
					SQL:       statement,
					Message:   fmt.Sprintf("%s cannot run inside a transaction block on PostgreSQL, add notransaction to the \"+migrate %s\" directive", command, directiveName(direction)),
				})
			}
		}
	}
	return warnings
}

func directiveName(direction migrasql.MigrationDirection) string {
	if direction == migrasql.Down {
		return "Down"
	}
	return "Up"
}

// noTransactionCommand returns the name of the command if PostgreSQL refuses
// to run the statement inside a transaction block, or "" otherwise. The rules
// follow the calls to PreventInTransactionBlock in the PostgreSQL server.
func noTransactionCommand(statement string) string {
	top, all := statementWords(statement)
	at := func(i int, want ...string) bool {
		return i+len(want) <= len(top) && slices.Equal(top[i:i+len(want)], want)
	}
	if len(top) == 0 {
		return ""
	}
	switch top[0] {
	case "CREATE":
		switch {
		case at(1, "INDEX", "CONCURRENTLY"), at(1, "UNIQUE", "INDEX", "CONCURRENTLY"):
			return "CREATE INDEX CONCURRENTLY"
		case at(1, "DATABASE"):
			return "CREATE DATABASE"
		case at(1, "TABLESPACE"):
			return "CREATE TABLESPACE"
		case at(1, "SUBSCRIPTION"):
			// Only creating a replication slot is refused, which
			// connect = false also turns off.
			if optionFalse(all, "CREATE_SLOT") || optionFalse(all, "CONNECT") {
				return ""
			}
			return "CREATE SUBSCRIPTION"
		}
	case "DROP":
		switch {
		case at(1, "INDEX", "CONCURRENTLY"):
			return "DROP INDEX CONCURRENTLY"
		case at(1, "DATABASE"):
			return "DROP DATABASE"
		case at(1, "TABLESPACE"):
			return "DROP TABLESPACE"
		case at(1, "SUBSCRIPTION"):
			return "DROP SUBSCRIPTION"
		}
	case "ALTER":
		switch {
		case at(1, "SYSTEM"):
			return "ALTER SYSTEM"
		case at(1, "DATABASE") && at(3, "SET", "TABLESPACE"):
			return "ALTER DATABASE ... SET TABLESPACE"
		case at(1, "TABLE"):
			// ALTER TABLE [IF EXISTS] name DETACH PARTITION partition CONCURRENTLY,
			// where the names may be schema qualified.
			for i := 2; i+1 < len(top); i++ {
				if at(i, "DETACH", "PARTITION") && slices.Contains(top[min(i+3, len(top)):], "CONCURRENTLY") {
					return "ALTER TABLE ... DETACH PARTITION ... CONCURRENTLY"
				}
			}
		}
	case "REINDEX":
		// CONCURRENTLY may also be an option in parentheses:
		// REINDEX (CONCURRENTLY) TABLE t.
		for i, word := range all {
			turnedOff := i+1 < len(all) && isFalse(all[i+1])
			if word == "CONCURRENTLY" && !turnedOff {
				return "REINDEX CONCURRENTLY"
			}
		}
		if len(top) > 1 && (top[1] == "SCHEMA" || top[1] == "DATABASE" || top[1] == "SYSTEM") {
			return "REINDEX " + top[1]
		}
	case "VACUUM":
		return "VACUUM"
	case "CLUSTER":
		if !slices.ContainsFunc(top[1:], func(word string) bool { return word != "VERBOSE" }) {
			return "CLUSTER without a table name"
		}
	}
	return ""
}

// statementWords returns the tokens of a SQL statement, without comments, as
// top, the ones outside parentheses, and all of them. A word which isn't
// quoted is in upper case, so it can be compared with a keyword, and any other
// token is its source text, such as a quoted name, a string or a symbol, which
// can never equal a keyword.
func statementWords(statement string) (top, all []string) {
	lexer := parse.NewLexer(statement)
	depth := 0
	for {
		t := lexer.NextToken()
		switch t.Type {
		case parse.EOF, parse.Error:
			// The lexer stops after either, so it doesn't need draining.
			return top, all
		case parse.Comment, parse.Hint:
			continue
		}
		text := t.Val
		if t.Type != parse.String && t.Type != parse.OtherChar && t.Type != parse.Semicolon && !strings.HasPrefix(text, `"`) {
			text = strings.ToUpper(text)
		}
		all = append(all, text)
		switch {
		case t.Type == parse.OtherChar && text == "(":
			depth++
		case t.Type == parse.OtherChar && text == ")":
			depth = max(depth-1, 0)
		case depth == 0:
			top = append(top, text)
		}
	}
}

// optionFalse reports whether words set the option name to false, as in
// WITH (name = false).
func optionFalse(words []string, name string) bool {
	for i := 0; i+2 < len(words); i++ {
		if words[i] == name && words[i+1] == "=" && isFalse(words[i+2]) {
			return true
		}
	}
	return false
}

// isFalse reports whether a word is a false boolean option value, which may
// also be written as a string.
func isFalse(word string) bool {
	switch strings.ToUpper(strings.Trim(word, "'")) {
	case "FALSE", "OFF", "0", "NO":
		return true
	}
	return false
}
