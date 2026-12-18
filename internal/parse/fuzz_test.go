// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package parse

import (
	"slices"
	"strings"
	"testing"
)

// FuzzParse checks that Parse doesn't panic or hang, and that Body() is a
// faithful rendering of each statement: lexing it gives back the statement's
// tokens, with the same tokens adjacent, and parsing it gives back one
// statement with the same Body() and the same TransactionControl result.
func FuzzParse(f *testing.F) {
	seeds := []string{
		"",
		"SELECT 1;",
		"-- +migrate Up\nCREATE TABLE users (\n    id bigint PRIMARY KEY, -- the key\n    name text NOT NULL\n);\n\n-- +migrate Down\nDROP TABLE users;\n",
		"-- +migrate Up notransaction\nCREATE INDEX CONCURRENTLY users_name_idx ON users (name);\n\n-- +migrate Down notransaction\nDROP INDEX CONCURRENTLY users_name_idx;\n",
		"-- +migrate Up\nCREATE FUNCTION add(a integer, b integer) RETURNS integer AS $$\nBEGIN\n    RETURN a + b; -- kept\nEND;\n$$ LANGUAGE plpgsql;\nINSERT INTO users (id, name) VALUES (1, 'semi;colon');\n",
		"DO $tag$ BEGIN PERFORM 1; END $tag$; SELECT a$b$, $1, E'x\\'y' FROM \"t;\";",
		"CREATE TRIGGER t AFTER UPDATE ON users BEGIN UPDATE users SET a = NEW.end; END;",
		"CREATE DEFINER=`root`@`%` PROCEDURE p() BEGIN IF x THEN SELECT CASE WHEN 1 THEN 2 END; END IF; LOOP LEAVE l; END LOOP; CASE x WHEN 1 THEN BEGIN END; END CASE; END;",
		"CREATE OR REPLACE FUNCTION f() RETURNS int LANGUAGE sql BEGIN ATOMIC SELECT 1; SELECT 2; END;",
		"BEGIN; CREATE TABLE t (id int); COMMIT;",
		"/*!40101 SET NAMES utf8mb4 */;\nSELECT /*+ INDEX(t idx) */ a FROM t /* plain /* nested */ */;",
		"# +migrate Up\n# it's a comment\nSELECT data\n#>> '{a}' FROM t;\nSELECT 'a'\n'b';",
		"COPY t FROM '/tmp/x'; COPY t TO STDOUT;",
		"SELECT 1;# x\n",
		"CREATE RULE r AS ON INSERT TO v DO INSTEAD (INSERT INTO a VALUES (NEW.x); NOTIFY v);\nCREATE FUNCTION f(begin date) RETURNS TABLE (begin date) LANGUAGE sql BEGIN ATOMIC SELECT begin; END;",
		"BEGIN NOT ATOMIC FOR i IN 1..3 DO SELECT CASE WHEN i THEN 1 END FOR UPDATE; END FOR; SET @end = 1; END;",
		"\ufeff-- +migrate Up\r\nSELECT 'a'\r'b';\f\vSELECT été, $é$;$é$, [end] FROM t;\n\\N",
		"/*+migrate Up*/\nCREATE TABLE `a;b` (`my  table` int, `c--d` int, `e``f` text);\nDO $é$ BEGIN NULL; END $é$;\nSELECT 1;",
		"-- +Migrate Up\nALTER DEFINER=`u`@`%` EVENT e DO BEGIN UPDATE t SET delimiter = ';'; END;\n/*+MIGRATE Down*/\nALTER EVENT e DISABLE;\n",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		stmts, err := Parse(input)
		if err != nil {
			return
		}
		for i := range stmts {
			stmt := &stmts[i]
			// Each token's offsets give its source text. A line comment's
			// value leaves out its "--" or "#".
			for _, token := range slices.Concat(stmt.Comments, stmt.Tokens) {
				if token.Start < 0 || token.Start > token.End || token.End > len(input) {
					t.Fatalf("statement %d: %s has offsets %d-%d, input is %d bytes", i, token, token.Start, token.End, len(input))
				}
				source := input[token.Start:token.End]
				if source != token.Val && (token.Type != Comment || !strings.HasSuffix(source, token.Val)) {
					t.Fatalf("statement %d: %s has source %q", i, token, source)
				}
			}
			if len(stmt.Tokens) == 0 {
				continue
			}
			body := stmt.Body()
			want := significant(stmt.Tokens)

			// A leading ';' stops a '#' at the start of the body from being
			// read as a line comment. The source had something before it on
			// the same line, which is why it was lexed as an operator there.
			tokens := lex(";" + body)
			if last := tokens[len(tokens)-1]; last.Type != EOF {
				t.Fatalf("statement %d: lexing body %q: %s", i, body, last)
			}
			got := significant(tokens[1 : len(tokens)-1])
			if len(got) != len(want) {
				t.Fatalf("statement %d: body %q lexes to %d tokens, want %d\ngot  %v\nwant %v", i, body, len(got), len(want), got, want)
			}
			for j := range want {
				if got[j].Type != want[j].Type || got[j].Val != want[j].Val {
					t.Fatalf("statement %d: body %q token %d: got %s, want %s", i, body, j, got[j], want[j])
				}
				if j > 0 && (got[j].Gap == GapNone) != (want[j].Gap == GapNone) {
					t.Fatalf("statement %d: body %q token %d %s: got gap %d, want %d", i, body, j, got[j], got[j].Gap, want[j].Gap)
				}
			}

			// Like '#', a leading byte order mark and a '\' which starts a
			// line are only special at the start of the input.
			if strings.HasPrefix(body, "#") || strings.HasPrefix(body, "\\") || strings.HasPrefix(body, byteOrderMark) {
				continue
			}
			again, err := Parse(body + ";")
			if err != nil {
				t.Fatalf("statement %d: Parse(%q): %v", i, body+";", err)
			}
			if len(again) != 1 {
				t.Fatalf("statement %d: Parse(%q): got %d statements, want 1", i, body+";", len(again))
			}
			if got := again[0].Body(); got != body {
				t.Fatalf("statement %d: Parse(%q): got body %q, want %q", i, body+";", got, body)
			}
			// Whether a statement begins or ends a transaction doesn't
			// depend on the comments and spacing which Body() changes.
			word, begins, ends := TransactionControl(stmt.Tokens)
			if againWord, againBegins, againEnds := TransactionControl(again[0].Tokens); againWord != word || againBegins != begins || againEnds != ends {
				t.Fatalf("statement %d: TransactionControl() = %q, %t, %t, but %q, %t, %t for its body %q", i, word, begins, ends, againWord, againBegins, againEnds, body)
			}
		}
	})
}

func significant(tokens []Token) []Token {
	var out []Token
	for _, t := range tokens {
		if t.Type != Comment {
			out = append(out, t)
		}
	}
	return out
}
