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

package parse

import "testing"

func TestParseDirectives(t *testing.T) {
	cases := []struct {
		name              string
		input             string
		wantDirective     string
		wantRemainder     string
		wantNoTransaction bool
		wantSkipped       bool
		wantErr           bool
	}{
		{
			name:        "empty comment",
			input:       "-- ",
			wantSkipped: true,
		}, {
			name:          "plain comment",
			input:         "-- some comment.",
			wantRemainder: "some comment.",
			wantSkipped:   true,
		}, {
			name:          "migrate up single comment",
			input:         "-- +migrate Up",
			wantDirective: "Up",
		}, {
			name:          "migrate up hash comment",
			input:         "# +migrate Up",
			wantDirective: "Up",
		}, {
			name:          "migrate up single comment without prefix",
			input:         " +migrate Up",
			wantDirective: "Up",
		}, {
			name:    "migrate missing directive single comment",
			input:   "-- +migrate",
			wantErr: true,
		}, {
			name:    "migrate unknown directive single comment",
			input:   "-- +migrate Sideways",
			wantErr: true,
		}, {
			name:    "migrate directive with semicolon",
			input:   "-- +migrate Down;",
			wantErr: true,
		}, {
			name:              "migrate up notransaction single comment",
			input:             "-- +migrate Up notransaction",
			wantDirective:     "Up",
			wantNoTransaction: true,
		}, {
			name:              "migrate up notransaction single comment extra",
			input:             "-- +migrate Up notransaction some other unrelated text",
			wantDirective:     "Up",
			wantRemainder:     "some other unrelated text",
			wantNoTransaction: true,
		}, {
			name:          "migrate up single comment extra",
			input:         "-- +migrate Up some other unrelated text",
			wantDirective: "Up",
			wantRemainder: "some other unrelated text",
		}, {
			name:        "empty block comment",
			input:       "/* */",
			wantSkipped: true,
		}, {
			name:          "migrate up block comment",
			input:         "/* +migrate Up */",
			wantDirective: "Up",
		}, {
			name:              "migrate up notransaction block comment",
			input:             "/* +migrate Up notransaction */",
			wantDirective:     "Up",
			wantNoTransaction: true,
		}, {
			name:          "migrate down single comment",
			input:         "-- +migrate Down",
			wantDirective: "Down",
		}, {
			name:          "migrate down lowercase single comment",
			input:         "-- +migrate down",
			wantDirective: "Down",
		}, {
			name:              "migrate down notransaction single comment",
			input:             "-- +migrate Down notransaction",
			wantDirective:     "Down",
			wantNoTransaction: true,
		}, {
			name:          "migrate statement begin",
			input:         "-- +migrate StatementBegin",
			wantDirective: "StatementBegin",
		}, {
			name:          "migrate statement end",
			input:         "-- +migrate StatementEnd",
			wantDirective: "StatementEnd",
		}, {
			name:          "migrate statement begin lowercase",
			input:         "-- +migrate statementbegin",
			wantDirective: "StatementBegin",
		}, {
			name:          "migrate statement end uppercase hash comment",
			input:         "# +migrate STATEMENTEND",
			wantDirective: "StatementEnd",
		}, {
			name:          "migrate statement begin block comment",
			input:         "/* +migrate StatementBegin */",
			wantDirective: "StatementBegin",
		}, {
			name:          "migrate statement end extra",
			input:         "-- +migrate StatementEnd  some other text ",
			wantDirective: "StatementEnd",
			wantRemainder: "some other text",
		}, {
			name:          "migrate statement begin notransaction is not an option",
			input:         "-- +migrate StatementBegin notransaction",
			wantDirective: "StatementBegin",
			wantRemainder: "notransaction",
		}, {
			name:    "migrate statement end with semicolon",
			input:   "-- +migrate StatementEnd;",
			wantErr: true,
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			directive, remainder, notransaction, skipped, err := ParseDirective(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ParseDirective(%q): got nil, want error", tt.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseDirective(%q): %v", tt.input, err)
			}
			if directive != tt.wantDirective {
				t.Errorf("got directive %q, want %q", directive, tt.wantDirective)
			}
			if remainder != tt.wantRemainder {
				t.Errorf("got remainder %q, want %q", remainder, tt.wantRemainder)
			}
			if notransaction != tt.wantNoTransaction {
				t.Errorf("got notransaction %t, want %t", notransaction, tt.wantNoTransaction)
			}
			if skipped != tt.wantSkipped {
				t.Errorf("got skipped %t, want %t", skipped, tt.wantSkipped)
			}
		})
	}
}

func TestParseKinds(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  Kind
	}{
		{
			name:  "Alter statement",
			input: "ALTER TABLE t ADD n text;",
			want:  KindAlter,
		}, {
			name:  "Comment statement",
			input: "COMMENT ON TABLE t IS 'x';",
			want:  KindComment,
		}, {
			name:  "Create statement",
			input: "CREATE TABLE t (id int);",
			want:  KindCreate,
		}, {
			name:  "Delete statement",
			input: "DELETE FROM t;",
			want:  KindDelete,
		}, {
			name:  "Do statement",
			input: "DO $$ BEGIN PERFORM 1; END $$;",
			want:  KindDo,
		}, {
			name:  "Drop statement",
			input: "DROP TABLE t CASCADE;",
			want:  KindDrop,
		}, {
			name:  "Grant statement",
			input: "GRANT SELECT ON t TO app;",
			want:  KindGrant,
		}, {
			name:  "Insert statement",
			input: "INSERT INTO t VALUES (1);",
			want:  KindInsert,
		}, {
			name:  "Select statement",
			input: "SELECT setval('s',1);",
			want:  KindSelect,
		}, {
			name:  "Truncate statement",
			input: "TRUNCATE t;",
			want:  KindTruncate,
		}, {
			name:  "Update statement",
			input: "UPDATE t SET n='x';",
			want:  KindUpdate,
		}, {
			name:  "With statement",
			input: "WITH x AS (SELECT 1) INSERT INTO t SELECT * FROM x;",
			want:  KindWith,
		}, {
			name:  "Hint before statement",
			input: "/*+ SET_VAR(foreign_key_checks=OFF) */ INSERT INTO t VALUES (1);",
			want:  KindInsert,
		}, {
			name:  "Executable comment statement",
			input: "/*!40101 SET NAMES utf8mb4 */;",
			want:  KindUnknown,
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			stmts, err := Parse(tt.input)
			if err != nil {
				t.Fatalf("Parse(%q): %v", tt.input, err)
			}
			if len(stmts) != 1 {
				t.Fatalf("got %d statements, want 1", len(stmts))
			}
			if stmts[0].Kind != tt.want {
				t.Errorf("got kind %q, want %q", stmts[0].Kind, tt.want)
			}
		})
	}
}

func TestParseStatements(t *testing.T) {
	cases := []struct {
		name       string
		input      string
		wantErr    bool
		wants      []Kind
		wantBodies []string
	}{
		{
			name: "migrate up/down",
			input: `
				-- +migrate Up

				CREATE TABLE IF NOT EXISTS users (
					create_time TIMESTAMPTZ NOT NULL DEFAULT now(),
					id          UUID        NOT NULL,

					PRIMARY KEY (id)
				);

				-- +migrate Down

				DROP TABLE IF EXISTS users;
			`,
			wants: []Kind{KindCreate, KindDrop},
		}, {
			name: "migrate up only",
			input: `
				-- +migrate Up
				SELECT 1;
			`,
			wants: []Kind{KindSelect},
		}, {
			name: "migrate down only",
			input: `
				-- +migrate Down
				TRUNCATE users;
			`,
			wants: []Kind{KindTruncate},
		}, {
			name:  "empty script",
			input: ``,
			wants: []Kind{},
		}, {
			name: "only comments",
			input: `
				-- +migrate Up
				-- some comment.
				-- +migrate Down
				-- some other comment.
			`,
			wants: []Kind{KindUnknown},
		}, {
			name: "semicolon in comment directive",
			input: `
				-- +migrate Up

				CREATE TABLE foo ( id UUID PRIMARY KEY );

				-- +migrate Down;

				DROP TABLE foo;
			`,
			wants:   []Kind{KindCreate, KindDrop},
			wantErr: true,
		}, {
			name:    "unexpected semicolon with remaining input",
			input:   `; SELECT 1; SELECT 2;`,
			wantErr: true,
		}, {
			name: "invalid directive with remaining input",
			input: `
				-- +migrate Sideways
				SELECT 1;
				SELECT 2;
			`,
			wantErr: true,
		}, {
			name: "block comment directives",
			input: `
				/* +migrate Up notransaction */
				CREATE INDEX CONCURRENTLY idx ON users (id);
				/* +migrate Down */
				DROP INDEX idx;
			`,
			wants: []Kind{KindCreate, KindDrop},
		}, {
			name: "hash comments with apostrophes",
			input: `
				# +migrate Up
				# don't split this
				CREATE TABLE a (id int);
				# it's fine
				CREATE TABLE b (id int);
			`,
			wants: []Kind{KindCreate, KindCreate},
		}, {
			name: "hash comment directive is validated",
			input: `
				# +migrate Down;
				TRUNCATE a;
			`,
			wantErr: true,
		}, {
			name: "postgres hash operators at line start",
			input: `
				SELECT data
				#>> '{a}' FROM t;
				SELECT 1;
			`,
			wants: []Kind{KindSelect, KindSelect},
		}, {
			name: "mysqldump executable comments",
			input: `
				/*!40101 SET NAMES utf8mb4 */;
				CREATE TABLE t (id int) ENGINE=InnoDB /*!50100 PARTITION BY HASH(id) PARTITIONS 4 */;
				/*!40101 SET character_set_client = @saved_cs_client */;
			`,
			wants: []Kind{KindUnknown, KindCreate, KindUnknown},
		}, {
			name: "sqlite trigger body",
			input: `
				CREATE TRIGGER t AFTER UPDATE ON users BEGIN UPDATE users SET a = 1; END;
				SELECT 1;
			`,
			wants:      []Kind{KindCreate, KindSelect},
			wantBodies: []string{"CREATE TRIGGER t AFTER UPDATE ON users BEGIN UPDATE users SET a = 1; END", "SELECT 1"},
		}, {
			name: "sqlite temp trigger with case expression",
			input: `
				create temp trigger if not exists t before insert on users
				begin
					select case when new.a < 0 then raise(abort, 'negative') end;
					insert into log values (new.a);
				end;
				select 1;
			`,
			wants: []Kind{KindCreate, KindSelect},
		}, {
			name: "mysql procedure with definer and nested blocks",
			input: `
				CREATE DEFINER=` + "`root`@`%`" + ` PROCEDURE p(IN n INT)
				BEGIN
					DECLARE i INT DEFAULT 0;
					outer_loop: LOOP
						SET i = i + 1;
						IF i > n THEN
							LEAVE outer_loop;
						END IF;
					END LOOP outer_loop;
					CASE n
						WHEN 1 THEN SELECT 'one';
						ELSE BEGIN
							SELECT CASE WHEN i > 1 THEN 'many' ELSE 'few' END;
						END;
					END CASE;
					WHILE i > 0 DO
						SET i = i - 1;
					END WHILE;
					REPEAT
						SET i = IF(i > 0, i, 0) + 1;
					UNTIL i >= n END /* done */ REPEAT;
				END;
				SELECT 1;
			`,
			wants: []Kind{KindCreate, KindSelect},
		}, {
			name: "mysql definer forms",
			input: `
				CREATE DEFINER='root'@'localhost' TRIGGER a BEFORE INSERT ON t FOR EACH ROW BEGIN SET NEW.x = 1; END;
				CREATE DEFINER = root@localhost PROCEDURE b() BEGIN SELECT 1; END;
				CREATE DEFINER=app@127.0.0.1 FUNCTION c() RETURNS INT DETERMINISTIC BEGIN RETURN 1; END;
				CREATE DEFINER=CURRENT_USER EVENT d ON SCHEDULE EVERY 1 DAY DO BEGIN DELETE FROM t; DELETE FROM u; END;
				CREATE OR REPLACE DEFINER=CURRENT_USER() AGGREGATE FUNCTION e(x INT) RETURNS INT BEGIN RETURN 1; END;
				CREATE DEFINER="root"@"%" PROCEDURE f() BEGIN SELECT 1; END;
			`,
			wants: []Kind{KindCreate, KindCreate, KindCreate, KindCreate, KindCreate, KindCreate},
		}, {
			name: "definer view is not a routine",
			input: `
				CREATE DEFINER=root@localhost SQL SECURITY DEFINER VIEW v AS SELECT 1 AS begin_at;
				SELECT 2;
			`,
			wants: []Kind{KindCreate, KindSelect},
		}, {
			name: "postgres begin atomic",
			input: `
				CREATE FUNCTION f() RETURNS int LANGUAGE sql BEGIN ATOMIC SELECT 1; SELECT 2; END;
				CREATE OR REPLACE PROCEDURE p() LANGUAGE sql
				BEGIN ATOMIC
					INSERT INTO t VALUES (1);
				END;
			`,
			wants: []Kind{KindCreate, KindCreate},
			wantBodies: []string{
				"CREATE FUNCTION f() RETURNS int LANGUAGE sql BEGIN ATOMIC SELECT 1; SELECT 2; END",
				"CREATE OR REPLACE PROCEDURE p() LANGUAGE sql BEGIN ATOMIC INSERT INTO t VALUES (1); END",
			},
		}, {
			name: "postgres return case",
			input: `
				CREATE FUNCTION f(x int) RETURNS int LANGUAGE sql RETURN CASE WHEN x > 0 THEN 1 ELSE 0 END;
				SELECT 1;
			`,
			wants: []Kind{KindCreate, KindSelect},
		}, {
			name: "postgres triggers without bodies",
			input: `
				CREATE TRIGGER a BEFORE UPDATE ON t FOR EACH ROW EXECUTE FUNCTION f();
				CREATE CONSTRAINT TRIGGER b AFTER INSERT ON t DEFERRABLE FOR EACH ROW EXECUTE FUNCTION f();
				CREATE EVENT TRIGGER c ON ddl_command_start EXECUTE FUNCTION f();
				SELECT 1;
			`,
			wants: []Kind{KindCreate, KindCreate, KindCreate, KindSelect},
		}, {
			name: "postgres dollar-quoted function",
			input: `
				CREATE FUNCTION add(a integer, b integer) RETURNS integer AS $$
				BEGIN
					RETURN a + b;
				END;
				$$ LANGUAGE plpgsql;
				SELECT 1;
			`,
			wants: []Kind{KindCreate, KindSelect},
		}, {
			name: "top-level transaction statements split",
			input: `
				BEGIN;
				CREATE TABLE t (id int);
				COMMIT;
				begin;
				SELECT CASE WHEN true THEN 1 END;
				END;
			`,
			wants:      []Kind{KindUnknown, KindCreate, KindUnknown, KindUnknown, KindSelect, KindUnknown},
			wantBodies: []string{"BEGIN", "CREATE TABLE t (id int)", "COMMIT", "begin", "SELECT CASE WHEN true THEN 1 END", "END"},
		}, {
			name: "end after dot or backtick is a name",
			input: `
				CREATE TRIGGER t AFTER INSERT ON x BEGIN UPDATE y SET a = NEW.end, ` + "`end`" + ` = 1; END;
				SELECT 1;
			`,
			wants: []Kind{KindCreate, KindSelect},
		}, {
			name:    "unclosed trigger body",
			input:   "CREATE TRIGGER t AFTER INSERT ON x BEGIN SELECT 1;",
			wantErr: true,
		}, {
			name: "unclosed case in procedure body",
			input: `
				CREATE PROCEDURE p() BEGIN CASE x WHEN 1 THEN SELECT 1; END;
				SELECT 1;
			`,
			wantErr: true,
		}, {
			name: "copy from stdin",
			input: `
				COPY t (a, b) FROM STDIN WITH (FORMAT csv);
				1,2
				\.
			`,
			wantErr: true,
		}, {
			name:    "copy from stdin lowercase at end of input",
			input:   "copy t from stdin",
			wantErr: true,
		}, {
			name: "copy from file and to stdout",
			input: `
				COPY t FROM '/tmp/t.csv';
				COPY t TO STDOUT;
				COPY (SELECT * FROM stdin) TO STDOUT;
			`,
			wants: []Kind{KindUnknown, KindUnknown, KindUnknown},
		}, {
			name:       "dollar inside identifier",
			input:      "SELECT a$b$ FROM t; SELECT $$a$$;",
			wants:      []Kind{KindSelect, KindSelect},
			wantBodies: []string{"SELECT a$b$ FROM t", "SELECT $$a$$"},
		}, {
			name: "postgres rule with several actions",
			input: `
				CREATE RULE r AS ON INSERT TO v DO INSTEAD (
					INSERT INTO a VALUES (NEW.x);
					INSERT INTO b VALUES (NEW.y)
				);
				CREATE RULE n AS ON UPDATE TO v DO ALSO (NOTIFY v; SELECT 1);
				SELECT 1;
			`,
			wants: []Kind{KindCreate, KindCreate, KindSelect},
			wantBodies: []string{
				"CREATE RULE r AS ON INSERT TO v DO INSTEAD ( INSERT INTO a VALUES (NEW.x); INSERT INTO b VALUES (NEW.y) )",
				"CREATE RULE n AS ON UPDATE TO v DO ALSO (NOTIFY v; SELECT 1)",
				"SELECT 1",
			},
		}, {
			name:       "unmatched close parenthesis is ignored",
			input:      "SELECT 1); SELECT (2);",
			wants:      []Kind{KindSelect, KindSelect},
			wantBodies: []string{"SELECT 1)", "SELECT (2)"},
		}, {
			name: "begin as a parameter or column name",
			input: `
				CREATE FUNCTION overlaps(begin timestamptz, finish timestamptz) RETURNS boolean AS $$ SELECT true $$ LANGUAGE sql;
				CREATE PROCEDURE p(begin int, "end" int) LANGUAGE sql AS $$ SELECT 1 $$;
				CREATE FUNCTION spans() RETURNS TABLE (begin date, stop date) LANGUAGE sql
				BEGIN ATOMIC
					SELECT current_date, (CASE WHEN true THEN current_date END);
				END;
				SELECT 1;
			`,
			wants: []Kind{KindCreate, KindCreate, KindCreate, KindSelect},
		}, {
			name: "case inside an array subscript",
			input: `
				CREATE FUNCTION f() RETURNS int LANGUAGE sql
				BEGIN ATOMIC
					SELECT (ARRAY[1, 2])[CASE WHEN true THEN 1 END];
				END;
				SELECT 1;
			`,
			wants: []Kind{KindCreate, KindSelect},
		}, {
			name: "mariadb for loop",
			input: `
				CREATE PROCEDURE p()
				BEGIN
					FOR i IN 1..10 DO
						INSERT INTO t VALUES (i);
					END FOR;
					lbl: FOR j IN 1..2 DO SELECT j; END FOR lbl;
					SELECT 1;
				END;
				SELECT 2;
			`,
			wants: []Kind{KindCreate, KindSelect},
		}, {
			name: "case before a locking clause",
			input: `
				CREATE PROCEDURE p()
				BEGIN
					SELECT id INTO v FROM t WHERE s = CASE WHEN x THEN 'a' ELSE 'b' END FOR UPDATE;
					SELECT id INTO v FROM t WHERE s = CASE WHEN x THEN 'a' END FOR SHARE;
				END;
				CREATE FUNCTION f() RETURNS int LANGUAGE sql
				BEGIN ATOMIC
					SELECT 1 FROM t WHERE s = CASE WHEN true THEN 'a' END FOR NO KEY UPDATE;
					SELECT 1 FROM t WHERE s = CASE WHEN true THEN 'a' END FOR KEY SHARE;
				END;
				SELECT 1;
			`,
			wants: []Kind{KindCreate, KindCreate, KindSelect},
		}, {
			name: "names after @ or inside [] are not keywords",
			input: `
				CREATE PROCEDURE p()
				BEGIN
					SET @end = NOW();
					SET @begin = NOW(), @case = 1;
					SELECT 1;
				END;
				CREATE TRIGGER tr AFTER INSERT ON t
				BEGIN
					UPDATE periods SET [end] = 1, [begin] = 2, [case] = 3 WHERE id = NEW.id;
				END;
				SELECT 1;
			`,
			wants: []Kind{KindCreate, KindCreate, KindSelect},
		}, {
			name: "non-ascii names are not keywords",
			input: `
				CREATE TRIGGER tr AFTER INSERT ON t BEGIN UPDATE t SET éend = 1, beginé = 2; END;
				SELECT 1;
			`,
			wants: []Kind{KindCreate, KindSelect},
		}, {
			name: "mariadb begin not atomic",
			input: `
				BEGIN NOT ATOMIC
					DECLARE x INT;
					IF x IS NULL THEN SET x = 1; END IF;
					BEGIN SELECT x; END;
				END;
				begin not atomic select 1; end;
				BEGIN READ ONLY, NOT DEFERRABLE;
				COMMIT;
			`,
			wants: []Kind{KindUnknown, KindUnknown, KindUnknown, KindUnknown},
			wantBodies: []string{
				"BEGIN NOT ATOMIC DECLARE x INT; IF x IS NULL THEN SET x = 1; END IF; BEGIN SELECT x; END; END",
				"begin not atomic select 1; end",
				"BEGIN READ ONLY, NOT DEFERRABLE",
				"COMMIT",
			},
		}, {
			name:       "byte order mark",
			input:      "\ufeff-- +migrate Up\nCREATE TABLE t (a int);",
			wants:      []Kind{KindCreate},
			wantBodies: []string{"CREATE TABLE t (a int)"},
		}, {
			name:       "form feed and vertical tab are whitespace",
			input:      "SELECT 1;\n\f\n-- +migrate Down\nSELECT\v2;",
			wants:      []Kind{KindSelect, KindSelect},
			wantBodies: []string{"SELECT 1", "SELECT 2"},
		}, {
			name:       "carriage return line endings",
			input:      "-- +migrate Up\rSELECT 1; -- one\rSELECT 'a'\r'b';\r",
			wants:      []Kind{KindSelect, KindSelect},
			wantBodies: []string{"SELECT 1", "SELECT 'a'\n'b'"},
		}, {
			name:       "mysql null escape at the start of a line",
			input:      "INSERT INTO t VALUES (1,\n\\N);",
			wants:      []Kind{KindInsert},
			wantBodies: []string{"INSERT INTO t VALUES (1, \\N)"},
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			stmts, err := Parse(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Errorf("%s", stmts)
					t.Fatalf("Parse(%q): got nil, want error", tt.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse(%q): %v", tt.input, err)
			}
			if len(stmts) != len(tt.wants) {
				t.Fatalf("got %d statements, want %d", len(stmts), len(tt.wants))
			}
			for i, want := range tt.wants {
				if stmts[i].Kind != want {
					t.Errorf("got kind %q, want %q", stmts[i].Kind, want)
				}
			}
			for i, want := range tt.wantBodies {
				if got := stmts[i].Body(); got != want {
					t.Errorf("statement %d: got body %q, want %q", i, got, want)
				}
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "unclosed begin",
			input: "SELECT 1;\nCREATE TRIGGER t AFTER INSERT ON x\nBEGIN\n  SELECT 1;\n",
			want:  "parse: unclosed BEGIN or CASE block starting on line 3",
		}, {
			name:  "unclosed innermost block",
			input: "CREATE PROCEDURE p()\nBEGIN\n  CASE x\n  WHEN 1 THEN SELECT 1;\n  END;\n",
			want:  "parse: unclosed BEGIN or CASE block starting on line 2",
		}, {
			name:  "unclosed nested begin",
			input: "CREATE PROCEDURE p()\nBEGIN\n  BEGIN\n    SELECT 1;\nEND;\n",
			want:  "parse: unclosed BEGIN or CASE block starting on line 2",
		}, {
			name:  "copy from stdin",
			input: "SELECT 1;\nCOPY t FROM STDIN;\n1\tfoo\n\\.\n",
			want:  "parse: COPY ... FROM STDIN on line 2 is not supported, its data rows are not SQL",
		}, {
			name:  "unclosed parenthesis",
			input: "SELECT 1;\nCREATE TABLE t (\n  a int;\n-- +migrate Down\nDROP TABLE t;\n",
			want:  "parse: unclosed parenthesis starting on line 2",
		}, {
			name:  "unclosed innermost parenthesis",
			input: "INSERT INTO t VALUES ((1, 2);\nSELECT (3);\n",
			want:  "parse: unclosed parenthesis starting on line 1",
		}, {
			name:  "unclosed parenthesis inside a routine body",
			input: "CREATE TRIGGER t AFTER INSERT ON x\nBEGIN\n  UPDATE y SET a = (1;\nEND;\n",
			want:  "parse: unclosed parenthesis starting on line 3",
		}, {
			name:  "unclosed string",
			input: "SELECT 1;\nSELECT 'abc;\nSELECT 2;\n",
			want:  "parse: unclosed string starting on line 2",
		}, {
			name:  "unclosed dollar-quoted string",
			input: "-- +migrate Up\nCREATE FUNCTION f() RETURNS int AS $body$\nSELECT 1;\n",
			want:  "parse: unclosed dollar-quoted string starting on line 2",
		}, {
			name:  "unclosed block comment",
			input: "SELECT 1;\n/* note\nSELECT 2;\n",
			want:  "parse: unclosed block comment starting on line 2",
		}, {
			name:  "psql meta-command",
			input: "-- +migrate Up\n\\set ON_ERROR_STOP on\nCREATE TABLE t (a int);\n",
			want:  "parse: psql meta-command \\set on line 2 is not supported, migrations are sent to the database as SQL",
		}, {
			name:  "unclosed begin not atomic",
			input: "SELECT 1;\nBEGIN NOT ATOMIC\n  SELECT 2;\n",
			want:  "parse: unclosed BEGIN or CASE block starting on line 2",
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.input)
			if err == nil {
				t.Fatalf("Parse(%q): got nil, want error %q", tt.input, tt.want)
			}
			if err.Error() != tt.want {
				t.Errorf("got error %q, want %q", err, tt.want)
			}
		})
	}
}

func TestStatementBody(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "single line",
			input: "SELECT 1;",
			want:  "SELECT 1",
		}, {
			name: "multi-line whitespace collapses",
			input: `
				CREATE TABLE IF NOT EXISTS users (
					create_time TIMESTAMPTZ NOT NULL DEFAULT now(),
					id          UUID        NOT NULL,

					PRIMARY KEY (id)
				);
			`,
			want: "CREATE TABLE IF NOT EXISTS users ( create_time TIMESTAMPTZ NOT NULL DEFAULT now(), id UUID NOT NULL, PRIMARY KEY (id) )",
		}, {
			name:  "line comment inside statement is dropped",
			input: "CREATE TABLE t ( -- the id\n id int );",
			want:  "CREATE TABLE t ( id int )",
		}, {
			name:  "line comment before separator is dropped",
			input: "SELECT 1 -- , 2\n;",
			want:  "SELECT 1",
		}, {
			name:  "block comment inside statement is dropped",
			input: "SELECT /* columns */ a, /* nested /* comment */ */ b FROM t;",
			want:  "SELECT a, b FROM t",
		}, {
			name:  "block comment between adjacent tokens keeps a separator",
			input: "SELECT a/**/b FROM t;",
			want:  "SELECT a b FROM t",
		}, {
			name:  "block comment between operator characters keeps a separator",
			input: "SELECT 1 -/**/-1;",
			want:  "SELECT 1 - -1",
		}, {
			name:  "multi-character numbers and operators stay intact",
			input: "SELECT a::text FROM t WHERE x >= 10 AND y <> 2.5 AND z < -1;",
			want:  "SELECT a::text FROM t WHERE x >= 10 AND y <> 2.5 AND z < -1",
		}, {
			name:  "string constants separated by a newline stay concatenated",
			input: "SELECT 'foo'\n'bar';",
			want:  "SELECT 'foo'\n'bar'",
		}, {
			name:  "string constants separated by a line comment and newline stay concatenated",
			input: "SELECT 'foo' -- continued\n   'bar';",
			want:  "SELECT 'foo'\n'bar'",
		}, {
			name:  "string constants separated by a space stay separated",
			input: "SELECT 'foo' 'bar';",
			want:  "SELECT 'foo' 'bar'",
		}, {
			name:  "newline before a non-string collapses",
			input: "SELECT 'foo'\nAS x;",
			want:  "SELECT 'foo' AS x",
		}, {
			name:  "string contents are preserved",
			input: "INSERT INTO t VALUES ('a  -- b\n  c', E'd\\'  e', \"x  y\");",
			want:  "INSERT INTO t VALUES ('a  -- b\n  c', E'd\\'  e', \"x  y\")",
		}, {
			name:  "dollar-quoted body is preserved",
			input: "DO $$\nBEGIN\n  -- keep me\n  PERFORM 1;\nEND\n$$;",
			want:  "DO $$\nBEGIN\n  -- keep me\n  PERFORM 1;\nEND\n$$",
		}, {
			name:  "comments before statement are not in body",
			input: "-- +migrate Up\n/* note */\nSELECT 1;",
			want:  "SELECT 1",
		}, {
			name:  "hash comments are dropped",
			input: "CREATE TABLE t (\n  # the id, it's unique\n  id int\n);",
			want:  "CREATE TABLE t ( id int )",
		}, {
			name:  "postgres hash operators are kept",
			input: "SELECT 5 # 3, data #>> '{a}'\n#- '{b}' FROM t;",
			want:  "SELECT 5 # 3, data #>> '{a}' #- '{b}' FROM t",
		}, {
			name:  "executable comments are kept",
			input: "CREATE TABLE t (id int) ENGINE=InnoDB /*!50100 PARTITION BY HASH(id) PARTITIONS 4 */;",
			want:  "CREATE TABLE t (id int) ENGINE=InnoDB /*!50100 PARTITION BY HASH(id) PARTITIONS 4 */",
		}, {
			name:  "executable comment statement is kept",
			input: "/*!40101 SET NAMES utf8mb4 */;",
			want:  "/*!40101 SET NAMES utf8mb4 */",
		}, {
			name:  "optimizer hints are kept",
			input: "SELECT /*+ INDEX(t idx) */ a FROM t /* plain */;",
			want:  "SELECT /*+ INDEX(t idx) */ a FROM t",
		}, {
			name:  "trigger body keeps inner semicolons",
			input: "CREATE TRIGGER t AFTER UPDATE ON users BEGIN UPDATE users SET a = 1; END;",
			want:  "CREATE TRIGGER t AFTER UPDATE ON users BEGIN UPDATE users SET a = 1; END",
		}, {
			name:  "trigger body drops comments and collapses whitespace",
			input: "CREATE TRIGGER t\nAFTER INSERT ON x\nBEGIN\n  -- copy it\n  INSERT INTO y VALUES (NEW.end) ;\n  DELETE FROM z;\nEND;",
			want:  "CREATE TRIGGER t AFTER INSERT ON x BEGIN INSERT INTO y VALUES (NEW.end) ; DELETE FROM z; END",
		}, {
			name:  "mysql procedure with definer",
			input: "CREATE DEFINER='root'@'localhost' PROCEDURE p()\nBEGIN\n  IF 1 THEN SELECT 1; END IF;\nEND;",
			want:  "CREATE DEFINER='root'@'localhost' PROCEDURE p() BEGIN IF 1 THEN SELECT 1; END IF; END",
		}, {
			name:  "postgres begin atomic",
			input: "CREATE FUNCTION f() RETURNS int LANGUAGE sql\nBEGIN ATOMIC\n  SELECT 1;\n  SELECT 2;\nEND;",
			want:  "CREATE FUNCTION f() RETURNS int LANGUAGE sql BEGIN ATOMIC SELECT 1; SELECT 2; END",
		}, {
			name:  "dollar inside identifier",
			input: "SELECT a$b$, x$1 FROM t WHERE y = $1;",
			want:  "SELECT a$b$, x$1 FROM t WHERE y = $1",
		}, {
			name:  "semicolons inside parentheses are kept",
			input: "CREATE RULE r AS ON DELETE TO v DO INSTEAD (\n  DELETE FROM a WHERE id = OLD.id;\n  DELETE FROM b WHERE id = OLD.id\n);",
			want:  "CREATE RULE r AS ON DELETE TO v DO INSTEAD ( DELETE FROM a WHERE id = OLD.id; DELETE FROM b WHERE id = OLD.id )",
		}, {
			name:  "string constants separated by a carriage return stay concatenated",
			input: "SELECT 'foo'\r'bar';",
			want:  "SELECT 'foo'\n'bar'",
		}, {
			name:  "non-ascii names are kept",
			input: "CREATE TABLE café (naïve text, 名前 text);",
			want:  "CREATE TABLE café (naïve text, 名前 text)",
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			stmts, err := Parse(tt.input)
			if err != nil {
				t.Fatalf("Parse(%q): %v", tt.input, err)
			}
			if len(stmts) != 1 {
				t.Fatalf("got %d statements, want 1", len(stmts))
			}
			if got := stmts[0].Body(); got != tt.want {
				t.Errorf("got body %q, want %q", got, tt.want)
			}
		})
	}
}
