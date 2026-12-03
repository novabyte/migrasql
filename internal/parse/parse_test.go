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
		name    string
		input   string
		wantErr bool
		wants   []Kind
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
