// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package migrasql

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func TestParseMigration(t *testing.T) {
	const id = "001_test.sql"
	cases := []struct {
		name                  string
		input                 string
		wantUp                []string
		wantDown              []string
		wantNoTransactionUp   bool
		wantNoTransactionDown bool
		wantErr               string // without the "migrasql: 001_test.sql: " prefix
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
			name: "block comment directive without spaces",
			input: `
	-- +migrate Up
	CREATE TABLE t (id int);
	/*+migrate Down*/
	DROP TABLE t;
	`,
			wantUp:   []string{"CREATE TABLE t (id int)"},
			wantDown: []string{"DROP TABLE t"},
		}, {
			name: "marker in any case",
			input: `
	-- +Migrate Up
	CREATE TABLE t (id int);
	-- +Migrate Down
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
			name: "sql-migrate statement markers ignored",
			input: `
	-- +migrate Up
	-- +migrate StatementBegin
	CREATE TABLE t (id int);
	-- +migrate StatementEnd
	-- +migrate StatementBegin
	CREATE TABLE u (id int);
	-- +migrate StatementEnd
	`,
			wantUp: []string{"CREATE TABLE t (id int)", "CREATE TABLE u (id int)"},
		}, {
			name:    "empty input",
			input:   "",
			wantErr: `missing "+migrate Up" directive`,
		}, {
			name: "only plain comments",
			input: `
	-- Nothing to see here.
	`,
			wantErr: `missing "+migrate Up" directive`,
		}, {
			name: "statements without directives",
			input: `
	CREATE TABLE t (id int);
	`,
			wantErr: `statement on line 2 is before any "+migrate Up" or "+migrate Down" directive`,
		}, {
			name: "statement before first directive",
			input: `
	CREATE TABLE t (id int);
	-- +migrate Up
	CREATE TABLE u (id int);
	`,
			wantErr: `statement on line 2 is before any "+migrate Up" or "+migrate Down" directive`,
		}, {
			name: "down without up",
			input: `
	-- +migrate Down
	DROP TABLE t;
	`,
			wantErr: `missing "+migrate Up" directive`,
		}, {
			name: "duplicate up",
			input: `
	-- +migrate Up
	CREATE TABLE t (id int);
	-- +migrate Up
	CREATE TABLE u (id int);
	`,
			wantErr: `duplicate "Up" directive on line 4, first seen on line 2`,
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
			wantErr: `duplicate "Down" directive on line 6, first seen on line 4`,
		}, {
			name: "directive inside statement missing semicolon",
			input: `
	-- +migrate Up
	CREATE TABLE t (id int)
	-- +migrate Down
	DROP TABLE t;
	`,
			wantErr: "directive inside a statement on line 4, is the previous statement missing a ';'?",
		}, {
			name: "malformed directive",
			input: `
	-- +migrate Sideways
	CREATE TABLE t (id int);
	`,
			wantErr: `parse: unknown direction "Sideways" after "+migrate", want "Up", "Down", "StatementBegin" or "StatementEnd" on line 2`,
		}, {
			name: "statement markers do not count as up or down",
			input: `
	-- +migrate StatementBegin
	-- +migrate StatementEnd
	`,
			wantErr: `missing "+migrate Up" directive`,
		}, {
			name: "statement end inside a statement missing semicolon",
			input: `
	-- +migrate Up
	-- +migrate StatementBegin
	CREATE TABLE t (id int)
	-- +migrate StatementEnd
	`,
			wantErr: "directive inside a statement on line 5, is the previous statement missing a ';'?",
		}, {
			name: "malformed directive inside a statement missing semicolon",
			input: `
	-- +migrate Up
	CREATE TABLE t (id int)
	-- +migrate Down;
	`,
			wantErr: "directive inside a statement on line 4, is the previous statement missing a ';'?",
		}, {
			name:    "unclosed parenthesis is reported before a later directive",
			input:   "-- +migrate Up\nCREATE TABLE t (id int;\n-- +migrate Down\nDROP TABLE t;\n",
			wantErr: "parse: unclosed parenthesis starting on line 2",
		}, {
			name:    "commit in a transactional up section",
			input:   "-- +migrate Up\nALTER TABLE t ADD COLUMN a int;\nCOMMIT;\nBEGIN;\nUPDATE t SET a = 1;\n",
			wantErr: `COMMIT on line 3 begins or ends a transaction, but the section runs in one already; remove it, and if the section can't run in one transaction, add notransaction to its "+migrate Up" directive`,
		}, {
			name:    "begin in a transactional down section",
			input:   "-- +migrate Up notransaction\nCREATE INDEX CONCURRENTLY i ON t (a);\n-- +migrate Down\nSTART TRANSACTION;\nDROP INDEX i;\n",
			wantErr: `START TRANSACTION on line 4 begins or ends a transaction, but the section runs in one already; remove it, and if the section can't run in one transaction, add notransaction to its "+migrate Down" directive`,
		}, {
			name:     "transactions in a notransaction section",
			input:    "-- +migrate Up notransaction\nBEGIN;\nCREATE TABLE t (id int);\nCOMMIT;\n-- +migrate Down\nSAVEPOINT s;\nDROP TABLE t;\nROLLBACK TO SAVEPOINT s;\n",
			wantUp:   []string{"BEGIN", "CREATE TABLE t (id int)", "COMMIT"},
			wantDown: []string{"SAVEPOINT s", "DROP TABLE t", "ROLLBACK TO SAVEPOINT s"},

			wantNoTransactionUp: true,
		}, {
			name:    "notransaction up never ends its transaction",
			input:   "-- +migrate Up notransaction\nALTER TABLE t ADD COLUMN a int;\nBEGIN;\nUPDATE t SET a = 1;\n-- +migrate Down\nALTER TABLE t DROP COLUMN a;\n",
			wantErr: `BEGIN on line 3 begins a transaction which the "+migrate Up" section never ends, so it would be rolled back with the migration's record; add COMMIT after the section's last statement`,
		}, {
			name:    "notransaction down never ends its transaction",
			input:   "-- +migrate Up\nCREATE TABLE t (id int);\n-- +migrate Down notransaction\nSTART TRANSACTION;\nDROP TABLE t;\n",
			wantErr: `START TRANSACTION on line 4 begins a transaction which the "+migrate Down" section never ends, so it would be rolled back with the migration's record; add COMMIT after the section's last statement`,
		}, {
			name:    "sql-migrate split with notransaction added",
			input:   "-- +migrate Up notransaction\nALTER TABLE t ADD COLUMN a int;\nCOMMIT;\nBEGIN;\nUPDATE t SET a = 1;\n",
			wantErr: `COMMIT on line 3 has no transaction to end, the "+migrate Up" section runs without one; remove it, or add BEGIN where the transaction should start`,
		}, {
			name:    "chained transaction left open",
			input:   "-- +migrate Up notransaction\nBEGIN;\nUPDATE t SET a = 1;\nCOMMIT AND CHAIN;\nUPDATE t SET a = 2;\n",
			wantErr: `COMMIT AND CHAIN on line 4 begins a transaction which the "+migrate Up" section never ends, so it would be rolled back with the migration's record; add COMMIT after the section's last statement`,
		}, {
			name:                "notransaction transactions which end",
			input:               "-- +migrate Up notransaction\nALTER TABLE t ADD COLUMN a int;\nBEGIN;\nUPDATE t SET a = 1;\nCOMMIT AND CHAIN;\nUPDATE t SET a = 2;\nCOMMIT;\nSTART TRANSACTION;\nUPDATE t SET a = 3;\nROLLBACK;\n",
			wantUp:              []string{"ALTER TABLE t ADD COLUMN a int", "BEGIN", "UPDATE t SET a = 1", "COMMIT AND CHAIN", "UPDATE t SET a = 2", "COMMIT", "START TRANSACTION", "UPDATE t SET a = 3", "ROLLBACK"},
			wantNoTransactionUp: true,
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseMigration(id, tt.input)
			if tt.wantErr != "" {
				if want := "migrasql: " + id + ": " + tt.wantErr; err == nil || err.Error() != want {
					t.Fatalf("parseMigration() = %+v, %v, want error %q", got, err, want)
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
		t.Fatalf("Load() returned %d migrations %q, want %d", len(got), migrationIDs(got), len(want))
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

func TestFSMigrationSource(t *testing.T) {
	const up = "-- +migrate Up\nSELECT 1;\n"
	cases := []struct {
		name       string
		fileSystem fs.FS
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
		}, {
			name:    "no file system",
			rootDir: "migrations",
			wantErr: "FSMigrationSource has no FileSystem",
		}, {
			name:       "names differ only in case",
			fileSystem: fstest.MapFS{"001_a.sql": {Data: []byte(up)}, "001_A.sql": {Data: []byte(up)}},
			wantErr:    `"001_A.sql" and "001_a.sql" differ only in case`,
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			source := &FSMigrationSource{FileSystem: tt.fileSystem, RootDir: tt.rootDir}
			got, err := source.Load(t.Context())
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("Load() = %q, want error", migrationIDs(got))
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("Load() error = %q, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if ids := migrationIDs(got); !slices.Equal(ids, tt.wantIDs) {
				t.Errorf("Load() IDs = %q, want %q", ids, tt.wantIDs)
			}
		})
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	source := &FSMigrationSource{FileSystem: fstest.MapFS{"1_a.sql": {Data: []byte(up)}}}
	if got, err := source.Load(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Load() with a canceled context = %q, %v, want context.Canceled", migrationIDs(got), err)
	}

	// Every file which doesn't parse is reported, in ID order, one per line.
	source = &FSMigrationSource{FileSystem: fstest.MapFS{
		"1_a.sql":   {Data: []byte(up)},
		"2_bad.sql": {Data: []byte("SELECT 1;\n")},
		"3_b.sql":   {Data: []byte(up)},
		"4_bad.sql": {Data: []byte("-- +migrate Up\nCOMMIT;\n")},
	}}
	want := "migrasql: 2_bad.sql: statement on line 1 is before any \"+migrate Up\" or \"+migrate Down\" directive\n" +
		"migrasql: 4_bad.sql: COMMIT on line 2 begins or ends a transaction, but the section runs in one already; remove it, and if the section can't run in one transaction, add notransaction to its \"+migrate Up\" directive"
	if got, err := source.Load(t.Context()); err == nil || err.Error() != want {
		t.Errorf("Load() = %q, %v, want error\n%s", migrationIDs(got), err, want)
	}
}

func TestDirMigrationSource(t *testing.T) {
	cases := []struct {
		name    string
		dir     string
		wantErr string
	}{
		{name: "testdata", dir: "testdata/migrations"},
		{name: "no dir", wantErr: "DirMigrationSource has no Dir"},
		{name: "missing dir", dir: "testdata/missing", wantErr: "migrations directory"},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got, err := (&DirMigrationSource{Dir: tt.dir}).Load(t.Context())
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Load() = %q, %v, want an error containing %q", migrationIDs(got), err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			checkMigrations(t, got, testdataMigrations)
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

	got, err := (&DirMigrationSource{Dir: dir}).Load(t.Context())
	if err != nil {
		t.Fatalf("Load() with a link inside Dir error = %v", err)
	}
	if ids := migrationIDs(got); !slices.Equal(ids, []string{"001_inside.sql"}) {
		t.Errorf("Load() = %q, want 001_inside.sql", ids)
	}

	if err := os.Symlink(filepath.Join("..", "outside.sql"), filepath.Join(dir, "002_outside.sql")); err != nil {
		t.Fatal(err)
	}
	if got, err := (&DirMigrationSource{Dir: dir}).Load(t.Context()); err == nil || !strings.Contains(err.Error(), "002_outside.sql") {
		t.Fatalf("Load() with a link outside Dir = %q, %v, want an error naming the link", migrationIDs(got), err)
	}
}

func TestMemoryMigrationSource(t *testing.T) {
	input := []*Migration{{ID: "0010_c"}, {ID: "0002_b"}, {ID: "0001_a"}}
	source := &MemoryMigrationSource{Migrations: input}
	got, err := source.Load(t.Context())
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if ids, want := migrationIDs(got), []string{"0001_a", "0002_b", "0010_c"}; !slices.Equal(ids, want) {
		t.Errorf("Load() IDs = %q, want %q", ids, want)
	}
	if ids, want := migrationIDs(source.Migrations), []string{"0010_c", "0002_b", "0001_a"}; !slices.Equal(ids, want) {
		t.Errorf("Migrations reordered to %q, want %q", ids, want)
	}

	source.Migrations = append(source.Migrations, &Migration{ID: "0001_a"})
	if got, err := source.Load(t.Context()); err == nil {
		t.Errorf("Load() with a duplicate ID = %q, want error", migrationIDs(got))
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
			name:    "zero padded",
			ids:     []string{"010_b.sql", "002_a.sql"},
			wantIDs: []string{"002_a.sql", "010_b.sql"},
		}, {
			name:    "zero padded then timestamps",
			ids:     []string{"20260312120000_c.sql", "002_b.sql", "001_a.sql"},
			wantIDs: []string{"001_a.sql", "002_b.sql", "20260312120000_c.sql"},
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
		}, {
			name:    "nil migration",
			ids:     []string{"<nil>", "1_a.sql"},
			wantErr: "index 0 is nil",
		}, {
			name:    "empty ID",
			ids:     []string{"1_a.sql", ""},
			wantErr: "index 1 has an empty ID",
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			migrations := make([]*Migration, 0, len(tt.ids))
			for _, id := range tt.ids {
				// "<nil>" stands for a nil migration, as migrationIDs prints it.
				if id == "<nil>" {
					migrations = append(migrations, nil)
					continue
				}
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
