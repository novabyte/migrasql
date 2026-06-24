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

func TestParseKinds(t *testing.T) {
	inputs := map[string]Kind{
		`ALTER TABLE t ADD n text;`:                           KindAlter,
		`COMMENT ON TABLE t IS 'x';`:                          KindComment,
		`CREATE TABLE t (id int);`:                            KindCreate,
		`DELETE FROM t;`:                                      KindDelete,
		`DO $$ BEGIN PERFORM 1; END $$;`:                      KindDo,
		`DROP TABLE t CASCADE;`:                               KindDrop,
		`GRANT SELECT ON t TO app;`:                           KindGrant,
		`INSERT INTO t VALUES (1);`:                           KindInsert,
		`SELECT setval('s',1);`:                               KindSelect,
		`TRUNCATE t;`:                                         KindTruncate,
		`UPDATE t SET n='x';`:                                 KindUpdate,
		`WITH x AS (SELECT 1) INSERT INTO t SELECT * FROM x;`: KindWith,
	}
	for input, want := range inputs {
		stmts, err := Parse(input)
		if err != nil {
			t.Fatalf("Parse(%q): %v", input, err)
		}
		if len(stmts) != 1 {
			t.Fatalf("got %d statements, want 1", len(stmts))
		}
		if stmts[0].Kind != want {
			t.Errorf("got kind %q, want %q", stmts[0].Kind, want)
		}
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
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			stmts, err := Parse(tt.input)
			if tt.wantErr {
				if err == nil {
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
