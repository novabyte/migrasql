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

package migrasql

import (
	"embed"
	"slices"
	"strings"
	"testing"
)

//go:embed testdata/migrations
var testMigrations embed.FS

func TestParseMigration(t *testing.T) {
	cases := []struct {
		name                  string
		input                 string
		wantUp                []string
		wantDown              []string
		wantNoTransactionUp   bool
		wantNoTransactionDown bool
		wantErr               bool
	}{
		{
			name: "up and down",
			input: `
	-- +migrate Up
	CREATE TABLE t (id int);
	INSERT INTO t VALUES (1);

	-- +migrate Down
	DROP TABLE t;
	`,
			wantUp:   []string{"CREATE TABLE t (id int)", "INSERT INTO t VALUES (1)"},
			wantDown: []string{"DROP TABLE t"},
		}, {
			name: "up only",
			input: `
	-- +migrate Up
	CREATE TABLE t (id int);
	`,
			wantUp: []string{"CREATE TABLE t (id int)"},
		}, {
			name: "down before up",
			input: `
	-- +migrate Down
	DROP TABLE t;
	-- +migrate Up
	CREATE TABLE t (id int);
	`,
			wantUp:   []string{"CREATE TABLE t (id int)"},
			wantDown: []string{"DROP TABLE t"},
		}, {
			name: "notransaction up and down",
			input: `
	-- +migrate Up notransaction
	CREATE INDEX CONCURRENTLY i ON t (id);
	-- +migrate Down NoTransaction
	DROP INDEX CONCURRENTLY i;
	`,
			wantUp:                []string{"CREATE INDEX CONCURRENTLY i ON t (id)"},
			wantDown:              []string{"DROP INDEX CONCURRENTLY i"},
			wantNoTransactionUp:   true,
			wantNoTransactionDown: true,
		}, {
			name: "notransaction down only",
			input: `
	-- +migrate Up
	CREATE INDEX i ON t (id);
	-- +migrate Down notransaction
	DROP INDEX CONCURRENTLY i;
	`,
			wantUp:                []string{"CREATE INDEX i ON t (id)"},
			wantDown:              []string{"DROP INDEX CONCURRENTLY i"},
			wantNoTransactionDown: true,
		}, {
			name: "directive styles and case",
			input: `
	/* +migrate up */
	CREATE TABLE t (id int);
	# +migrate DOWN
	DROP TABLE t;
	`,
			wantUp:   []string{"CREATE TABLE t (id int)"},
			wantDown: []string{"DROP TABLE t"},
		}, {
			name: "directive with trailing text",
			input: `
	-- +migrate Up creates the t table
	CREATE TABLE t (id int);
	`,
			wantUp: []string{"CREATE TABLE t (id int)"},
		}, {
			name: "plain comments around directives",
			input: `
	-- Migration for the t table.
	-- +migrate Up
	-- Create it.
	CREATE TABLE t (id int);
	/* Undo it. */
	-- +migrate Down
	-- Drop it.
	DROP TABLE t;
	-- The end.
	`,
			wantUp:   []string{"CREATE TABLE t (id int)"},
			wantDown: []string{"DROP TABLE t"},
		}, {
			name: "empty up section",
			input: `
	-- +migrate Up
	-- +migrate Down
	DROP TABLE t;
	`,
			wantDown: []string{"DROP TABLE t"},
		}, {
			name: "empty down section at end of input",
			input: `
	-- +migrate Up
	CREATE TABLE t (id int);
	-- +migrate Down
	`,
			wantUp: []string{"CREATE TABLE t (id int)"},
		}, {
			name: "both sections empty",
			input: `
	-- +migrate Up
	-- +migrate Down
	`,
		}, {
			name: "last statement without semicolon",
			input: `
	-- +migrate Up
	CREATE TABLE t (id int)
	`,
			wantUp: []string{"CREATE TABLE t (id int)"},
		}, {
			name: "comments inside statement dropped and hints kept",
			input: `
	-- +migrate Up
	CREATE TABLE t (
		id int, -- the key
		name text /* the name */
	);
	/*!40101 SET NAMES utf8mb4 */;
	`,
			wantUp: []string{"CREATE TABLE t ( id int, name text )", "/*!40101 SET NAMES utf8mb4 */"},
		}, {
			name: "semicolons in strings and dollar quotes",
			input: `
	-- +migrate Up
	INSERT INTO t VALUES ('a;b');
	DO $$ BEGIN PERFORM 1; END $$;
	`,
			wantUp: []string{"INSERT INTO t VALUES ('a;b')", "DO $$ BEGIN PERFORM 1; END $$"},
		}, {
			name:    "empty input",
			input:   "",
			wantErr: true,
		}, {
			name: "only plain comments",
			input: `
	-- Nothing to see here.
	`,
			wantErr: true,
		}, {
			name: "statements without directives",
			input: `
	CREATE TABLE t (id int);
	`,
			wantErr: true,
		}, {
			name: "statement before first directive",
			input: `
	CREATE TABLE t (id int);
	-- +migrate Up
	CREATE TABLE u (id int);
	`,
			wantErr: true,
		}, {
			name: "down without up",
			input: `
	-- +migrate Down
	DROP TABLE t;
	`,
			wantErr: true,
		}, {
			name: "duplicate up",
			input: `
	-- +migrate Up
	CREATE TABLE t (id int);
	-- +migrate Up
	CREATE TABLE u (id int);
	`,
			wantErr: true,
		}, {
			name: "duplicate down with different case",
			input: `
	-- +migrate Up
	CREATE TABLE t (id int);
	-- +migrate Down
	DROP TABLE t;
	-- +migrate down
	DROP TABLE u;
	`,
			wantErr: true,
		}, {
			name: "directive inside statement missing semicolon",
			input: `
	-- +migrate Up
	CREATE TABLE t (id int)
	-- +migrate Down
	DROP TABLE t;
	`,
			wantErr: true,
		}, {
			name: "malformed directive",
			input: `
	-- +migrate Sideways
	CREATE TABLE t (id int);
	`,
			wantErr: true,
		}, {
			name: "parse error",
			input: `
	-- +migrate Up
	;
	`,
			wantErr: true,
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			const id = "001_test.sql"
			got, err := parseMigration(id, tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseMigration() = %+v, want error", got)
				}
				if !strings.Contains(err.Error(), id) {
					t.Errorf("parseMigration() error = %q, want it to contain %q", err, id)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseMigration() error = %v", err)
			}
			if got.ID != id {
				t.Errorf("ID = %q, want %q", got.ID, id)
			}
			if !slices.Equal(got.UpStatements, tt.wantUp) {
				t.Errorf("UpStatements = %q, want %q", got.UpStatements, tt.wantUp)
			}
			if !slices.Equal(got.DownStatements, tt.wantDown) {
				t.Errorf("DownStatements = %q, want %q", got.DownStatements, tt.wantDown)
			}
			if got.NoTransactionUp != tt.wantNoTransactionUp {
				t.Errorf("NoTransactionUp = %v, want %v", got.NoTransactionUp, tt.wantNoTransactionUp)
			}
			if got.NoTransactionDown != tt.wantNoTransactionDown {
				t.Errorf("NoTransactionDown = %v, want %v", got.NoTransactionDown, tt.wantNoTransactionDown)
			}
		})
	}
}

func TestEmbedMigrationSource(t *testing.T) {
	source := &EmbedMigrationSource{FileSystem: testMigrations, RootDir: "testdata/migrations"}
	got, err := source.GetMigrations()
	if err != nil {
		t.Fatalf("GetMigrations() error = %v", err)
	}

	want := []*Migration{
		{
			ID:             "001_create_users.sql",
			UpStatements:   []string{"CREATE TABLE users ( id bigint PRIMARY KEY, name text NOT NULL )"},
			DownStatements: []string{"DROP TABLE users"},
		}, {
			ID:                "002_index_users.sql",
			UpStatements:      []string{"CREATE INDEX CONCURRENTLY users_name_idx ON users (name)"},
			DownStatements:    []string{"DROP INDEX CONCURRENTLY users_name_idx"},
			NoTransactionUp:   true,
			NoTransactionDown: true,
		}, {
			ID: "003_seed_users.sql",
			UpStatements: []string{
				"CREATE FUNCTION add(a integer, b integer) RETURNS integer AS $$\nBEGIN\n    RETURN a + b; -- kept inside the function body\nEND;\n$$ LANGUAGE plpgsql",
				"INSERT INTO users (id, name) VALUES (1, 'semi;colon')",
			},
		},
	}
	if len(got) != len(want) {
		t.Fatalf("GetMigrations() returned %d migrations, want %d", len(got), len(want))
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.ID != w.ID ||
			!slices.Equal(g.UpStatements, w.UpStatements) ||
			!slices.Equal(g.DownStatements, w.DownStatements) ||
			g.NoTransactionUp != w.NoTransactionUp ||
			g.NoTransactionDown != w.NoTransactionDown {
			t.Errorf("migration %d = %+v, want %+v", i, g, w)
		}
	}
}

func TestEmbedMigrationSourceMissingDir(t *testing.T) {
	source := &EmbedMigrationSource{FileSystem: testMigrations, RootDir: "testdata/missing"}
	if got, err := source.GetMigrations(); err == nil {
		t.Fatalf("GetMigrations() = %v, want error", got)
	}
}
