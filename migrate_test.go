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
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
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
		}, {
			name: "sql-migrate statement markers ignored",
			input: `
	-- +migrate Up
	-- +migrate StatementBegin
	CREATE FUNCTION f() RETURNS int AS $$ BEGIN RETURN 1; END $$ LANGUAGE plpgsql;
	-- +migrate StatementEnd
	-- +migrate statementbegin
	CREATE TABLE t (id int);
	-- +migrate StatementEnd

	-- +migrate Down
	DROP FUNCTION f;
	`,
			wantUp:   []string{"CREATE FUNCTION f() RETURNS int AS $$ BEGIN RETURN 1; END $$ LANGUAGE plpgsql", "CREATE TABLE t (id int)"},
			wantDown: []string{"DROP FUNCTION f"},
		}, {
			name: "statement markers do not count as up or down",
			input: `
	-- +migrate StatementBegin
	-- +migrate StatementEnd
	`,
			wantErr: true,
		}, {
			name: "statement end inside a statement missing semicolon",
			input: `
	-- +migrate Up
	-- +migrate StatementBegin
	CREATE TABLE t (id int)
	-- +migrate StatementEnd
	`,
			wantErr: true,
		}, {
			name: "trigger body kept whole",
			input: `
	-- +migrate Up
	CREATE TRIGGER t_touch AFTER UPDATE ON t
	BEGIN
		UPDATE t SET touched = 1 WHERE id = NEW.id;
	END;
	`,
			wantUp: []string{"CREATE TRIGGER t_touch AFTER UPDATE ON t BEGIN UPDATE t SET touched = 1 WHERE id = NEW.id; END"},
		}, {
			name:     "byte order mark before the first directive",
			input:    "\ufeff-- +migrate Up\r\nCREATE TABLE t (id int);\r\n-- +migrate Down\r\nDROP TABLE t;\r\n",
			wantUp:   []string{"CREATE TABLE t (id int)"},
			wantDown: []string{"DROP TABLE t"},
		}, {
			name:    "unclosed parenthesis is reported before a later directive",
			input:   "-- +migrate Up\nCREATE TABLE t (id int;\n-- +migrate Down\nDROP TABLE t;\n",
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

var testdataMigrations = []*Migration{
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

func checkMigrations(t *testing.T, got, want []*Migration) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("GetMigrations() returned %d migrations %q, want %d", len(got), migrationIDs(got), len(want))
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

func migrationIDs(migrations []*Migration) []string {
	ids := make([]string, 0, len(migrations))
	for _, migration := range migrations {
		if migration == nil {
			ids = append(ids, "<nil>")
			continue
		}
		ids = append(ids, migration.ID)
	}
	return ids
}

func TestFSMigrationSourceEmbed(t *testing.T) {
	cases := []struct {
		name    string
		rootDir string
	}{
		{name: "plain path", rootDir: "testdata/migrations"},
		{name: "trailing slash", rootDir: "testdata/migrations/"},
		{name: "leading dot", rootDir: "./testdata/migrations"},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			source := &FSMigrationSource{FileSystem: testMigrations, RootDir: tt.rootDir}
			got, err := source.GetMigrations()
			if err != nil {
				t.Fatalf("GetMigrations() error = %v", err)
			}
			checkMigrations(t, got, testdataMigrations)
		})
	}
}

func TestFSMigrationSource(t *testing.T) {
	const up = "-- +migrate Up\nSELECT 1;\n"
	cases := []struct {
		name       string
		fileSystem fstest.MapFS
		rootDir    string
		wantIDs    []string
		wantErr    string
	}{
		{
			name: "empty root dir reads the filesystem root",
			fileSystem: fstest.MapFS{
				"1_a.sql": {Data: []byte(up)},
			},
			wantIDs: []string{"1_a.sql"},
		}, {
			name: "skips subdirectories and other files",
			fileSystem: fstest.MapFS{
				"m/1_a.sql":          {Data: []byte(up)},
				"m/2_b.SQL":          {Data: []byte(up)},
				"m/notes.txt":        {Data: []byte("not SQL")},
				"m/dir.sql/3_c.sql":  {Data: []byte(up)},
				"m/nested/4_d.sql":   {Data: []byte(up)},
				"other/5_e.sql":      {Data: []byte(up)},
				"m/6_f.sql.orig":     {Data: []byte(up)},
				"m/7_g.sql.disabled": {Data: []byte(up)},
			},
			rootDir: "m",
			wantIDs: []string{"1_a.sql"},
		}, {
			name: "orders IDs as text",
			fileSystem: fstest.MapFS{
				"20260312120000_c.sql": {Data: []byte(up)},
				"0002_b.sql":           {Data: []byte(up)},
				"0001_a.sql":           {Data: []byte(up)},
				"init.sql":             {Data: []byte(up)},
			},
			wantIDs: []string{"0001_a.sql", "0002_b.sql", "20260312120000_c.sql", "init.sql"},
		}, {
			name: "unpadded numbers out of text order",
			fileSystem: fstest.MapFS{
				"1_a.sql":  {Data: []byte(up)},
				"2_b.sql":  {Data: []byte(up)},
				"10_c.sql": {Data: []byte(up)},
			},
			wantErr: `"10_c.sql" sorts before "1_a.sql"`,
		}, {
			name: "empty directory",
			fileSystem: fstest.MapFS{
				"m/notes.txt": {Data: []byte("not SQL")},
			},
			rootDir: "m",
			wantIDs: []string{},
		}, {
			name: "invalid migration names the file",
			fileSystem: fstest.MapFS{
				"1_a.sql":   {Data: []byte(up)},
				"2_bad.sql": {Data: []byte("SELECT 1;\n")},
			},
			wantErr: "2_bad.sql",
		}, {
			name:       "missing directory",
			fileSystem: fstest.MapFS{},
			rootDir:    "missing",
			wantErr:    "missing",
		}, {
			name: "root dir is a file",
			fileSystem: fstest.MapFS{
				"1_a.sql": {Data: []byte(up)},
			},
			rootDir: "1_a.sql",
			wantErr: "1_a.sql",
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			source := &FSMigrationSource{FileSystem: tt.fileSystem, RootDir: tt.rootDir}
			got, err := source.GetMigrations()
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("GetMigrations() = %q, want error", migrationIDs(got))
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("GetMigrations() error = %q, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("GetMigrations() error = %v", err)
			}
			if ids := migrationIDs(got); !slices.Equal(ids, tt.wantIDs) {
				t.Errorf("GetMigrations() IDs = %q, want %q", ids, tt.wantIDs)
			}
		})
	}
}

func TestFSMigrationSourceNilFileSystem(t *testing.T) {
	source := &FSMigrationSource{RootDir: "migrations"}
	if got, err := source.GetMigrations(); err == nil {
		t.Fatalf("GetMigrations() = %q, want error", migrationIDs(got))
	}
}

func TestDirMigrationSource(t *testing.T) {
	source := &DirMigrationSource{Dir: "testdata/migrations"}
	got, err := source.GetMigrations()
	if err != nil {
		t.Fatalf("GetMigrations() error = %v", err)
	}
	checkMigrations(t, got, testdataMigrations)
}

func TestDirMigrationSourceErrors(t *testing.T) {
	cases := []struct {
		name string
		dir  string
	}{
		{name: "empty dir", dir: ""},
		{name: "missing dir", dir: "testdata/missing"},
		{name: "file instead of dir", dir: "testdata/migrations/001_create_users.sql"},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			source := &DirMigrationSource{Dir: tt.dir}
			if got, err := source.GetMigrations(); err == nil {
				t.Fatalf("GetMigrations() = %q, want error", migrationIDs(got))
			}
		})
	}
}

// TestDirMigrationSourceSymlinks checks that a symbolic link to a file inside
// Dir is read, while one which leads outside Dir is an error.
func TestDirMigrationSourceSymlinks(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "migrations")
	const migration = "-- +migrate Up\nSELECT 1;\n"
	for _, name := range []string{filepath.Join(dir, "shared", "a.sql"), filepath.Join(base, "outside.sql")} {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(migration), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join("shared", "a.sql"), filepath.Join(dir, "001_inside.sql")); err != nil {
		t.Skipf("symbolic links are not supported here: %v", err)
	}

	got, err := (&DirMigrationSource{Dir: dir}).GetMigrations()
	if err != nil {
		t.Fatalf("GetMigrations() with a link inside Dir error = %v", err)
	}
	if ids := migrationIDs(got); !slices.Equal(ids, []string{"001_inside.sql"}) {
		t.Errorf("GetMigrations() = %q, want 001_inside.sql", ids)
	}

	if err := os.Symlink(filepath.Join("..", "outside.sql"), filepath.Join(dir, "002_outside.sql")); err != nil {
		t.Fatal(err)
	}
	if got, err := (&DirMigrationSource{Dir: dir}).GetMigrations(); err == nil || !strings.Contains(err.Error(), "002_outside.sql") {
		t.Fatalf("GetMigrations() with a link outside Dir = %q, %v, want an error naming the link", migrationIDs(got), err)
	}
}

func TestMemoryMigrationSource(t *testing.T) {
	input := []*Migration{{ID: "0010_c"}, {ID: "0002_b"}, {ID: "0001_a"}}
	source := &MemoryMigrationSource{Migrations: input}
	got, err := source.GetMigrations()
	if err != nil {
		t.Fatalf("GetMigrations() error = %v", err)
	}
	if ids, want := migrationIDs(got), []string{"0001_a", "0002_b", "0010_c"}; !slices.Equal(ids, want) {
		t.Errorf("GetMigrations() IDs = %q, want %q", ids, want)
	}
	if ids, want := migrationIDs(source.Migrations), []string{"0010_c", "0002_b", "0001_a"}; !slices.Equal(ids, want) {
		t.Errorf("Migrations reordered to %q, want %q", ids, want)
	}
}

func TestMemoryMigrationSourceErrors(t *testing.T) {
	cases := []struct {
		name       string
		migrations []*Migration
		wantErr    string
	}{
		{
			name:       "duplicate ID",
			migrations: []*Migration{{ID: "1_a"}, {ID: "2_b"}, {ID: "1_a"}},
			wantErr:    `duplicate migration ID "1_a"`,
		}, {
			name:       "empty ID",
			migrations: []*Migration{{ID: "1_a"}, {}},
			wantErr:    "index 1 has an empty ID",
		}, {
			name:       "nil migration",
			migrations: []*Migration{nil, {ID: "1_a"}},
			wantErr:    "index 0 is nil",
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			source := &MemoryMigrationSource{Migrations: tt.migrations}
			got, err := source.GetMigrations()
			if err == nil {
				t.Fatalf("GetMigrations() = %q, want error", migrationIDs(got))
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("GetMigrations() error = %q, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestSortMigrations(t *testing.T) {
	cases := []struct {
		name    string
		ids     []string
		wantIDs []string
		wantErr string
	}{
		{
			name:    "plain text",
			ids:     []string{"beta", "alpha"},
			wantIDs: []string{"alpha", "beta"},
		}, {
			name:    "names without numbers after numbered",
			ids:     []string{"init.sql", "0001_a.sql"},
			wantIDs: []string{"0001_a.sql", "init.sql"},
		}, {
			name:    "zero padded",
			ids:     []string{"010_b.sql", "002_a.sql"},
			wantIDs: []string{"002_a.sql", "010_b.sql"},
		}, {
			name:    "zero padded then timestamps",
			ids:     []string{"20260312120000_c.sql", "002_b.sql", "001_a.sql"},
			wantIDs: []string{"001_a.sql", "002_b.sql", "20260312120000_c.sql"},
		}, {
			name:    "same number different suffix",
			ids:     []string{"1_b.sql", "1_a.sql"},
			wantIDs: []string{"1_a.sql", "1_b.sql"},
		}, {
			name:    "same number different padding",
			ids:     []string{"1_a.sql", "001_b.sql"},
			wantIDs: []string{"001_b.sql", "1_a.sql"},
		}, {
			name:    "unpadded but text order agrees",
			ids:     []string{"10.sql", "1.sql"},
			wantIDs: []string{"1.sql", "10.sql"},
		}, {
			name:    "unpadded numbers",
			ids:     []string{"1_a.sql", "2_b.sql", "10_c.sql"},
			wantErr: `"10_c.sql" sorts before "1_a.sql"`,
		}, {
			name:    "unpadded numbers with a shared first digit",
			ids:     []string{"1_a.sql", "10_b.sql"},
			wantErr: `"10_b.sql" sorts before "1_a.sql"`,
		}, {
			name:    "timestamps of different length",
			ids:     []string{"20260312120000_b.sql", "202603121200000001_a.sql"},
			wantErr: `"202603121200000001_a.sql" sorts before "20260312120000_b.sql"`,
		}, {
			name:    "numbers longer than int64",
			ids:     []string{"9999999999999999999999_a.sql", "10000000000000000000000_b.sql"},
			wantErr: `"10000000000000000000000_b.sql" sorts before "9999999999999999999999_a.sql"`,
		}, {
			name:    "duplicate",
			ids:     []string{"a.sql", "b.sql", "a.sql"},
			wantErr: `duplicate migration ID "a.sql"`,
		}, {
			name:    "all allowed characters",
			ids:     []string{"0002_Add-Users.v2.sql", "0001_a.sql"},
			wantIDs: []string{"0001_a.sql", "0002_Add-Users.v2.sql"},
		}, {
			name:    "longest ID",
			ids:     []string{strings.Repeat("a", maxIDLength)},
			wantIDs: []string{strings.Repeat("a", maxIDLength)},
		}, {
			name:    "too long",
			ids:     []string{strings.Repeat("a", maxIDLength+1)},
			wantErr: "192 characters, the limit is 191",
		}, {
			name:    "space",
			ids:     []string{"0001_add users.sql"},
			wantErr: `contains ' '`,
		}, {
			name:    "quote",
			ids:     []string{"0001_o'brien.sql"},
			wantErr: `contains '\''`,
		}, {
			name:    "backslash",
			ids:     []string{`0001_a\b.sql`},
			wantErr: `contains '\\'`,
		}, {
			name:    "non-ascii",
			ids:     []string{"0001_café.sql"},
			wantErr: `contains 'é'`,
		}, {
			name:    "differ only in case",
			ids:     []string{"0001_a.sql", "0002_b.sql", "0001_A.sql"},
			wantErr: `"0001_A.sql" and "0001_a.sql" differ only in case`,
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			migrations := make([]*Migration, 0, len(tt.ids))
			for _, id := range tt.ids {
				migrations = append(migrations, &Migration{ID: id})
			}
			err := sortMigrations(migrations)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("sortMigrations() = %q, want error", migrationIDs(migrations))
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("sortMigrations() error = %q, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("sortMigrations() error = %v", err)
			}
			if ids := migrationIDs(migrations); !slices.Equal(ids, tt.wantIDs) {
				t.Errorf("sortMigrations() IDs = %q, want %q", ids, tt.wantIDs)
			}
		})
	}
}
