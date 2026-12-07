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

package tests

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/novabyte/migrasql"
	_ "modernc.org/sqlite"
)

// Integration tests run against real databases. SQLite always runs, using a
// pure Go driver. PostgreSQL and MySQL run when these variables are set:
//
//	MIGRASQL_TEST_POSTGRES_URL=postgres://postgres@127.0.0.1:5432/postgres?sslmode=disable
//	MIGRASQL_TEST_MYSQL_DSN=root:secret@tcp(127.0.0.1:3306)/
//
// Each test gets its own PostgreSQL schema, MySQL database or SQLite file.
const (
	postgresURLEnv = "MIGRASQL_TEST_POSTGRES_URL"
	mysqlDSNEnv    = "MIGRASQL_TEST_MYSQL_DSN"
)

type engine struct {
	name string
	// open returns a new empty database and, for the CLI, its URL.
	open func(t *testing.T) (*sql.DB, string)
	lock migrasql.LockFunc
	// dir holds migrations which use the engine's own SQL.
	dir string
	// check verifies the migrations in dir were applied.
	check func(t *testing.T, db *sql.DB)
	// transactionalDDL is true when DDL is rolled back with a transaction.
	transactionalDDL bool
	// sleep is a statement which takes about a quarter of a second.
	sleep string
}

func engines(t *testing.T) []engine {
	all := []engine{sqliteEngine()}
	if raw := os.Getenv(postgresURLEnv); raw != "" {
		all = append(all, postgresEngine(raw))
	}
	if dsn := os.Getenv(mysqlDSNEnv); dsn != "" {
		all = append(all, mysqlEngine(dsn))
	}
	if len(all) == 1 {
		t.Logf("only SQLite runs, set %s or %s to test other databases", postgresURLEnv, mysqlDSNEnv)
	}
	return all
}

func uniqueName(prefix string) string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(b)
}

func queryString(t *testing.T, db *sql.DB, query string) string {
	t.Helper()
	var s string
	if err := db.QueryRow(query).Scan(&s); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return s
}

func sqliteEngine() engine {
	return engine{
		name: "sqlite",
		open: func(t *testing.T) (*sql.DB, string) {
			path := filepath.Join(t.TempDir(), "test.db")
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			return db, "sqlite:" + path
		},
		dir: "testdata/sqlite",
		check: func(t *testing.T, db *sql.DB) {
			if got := queryString(t, db, "SELECT name FROM widgets WHERE id = 1"); got != "it's; a widget" {
				t.Errorf("widget 1 = %q", got)
			}
			if _, err := db.Exec("INSERT INTO widgets (id, name) VALUES (2, 'second')"); err != nil {
				t.Fatal(err)
			}
			if got := queryString(t, db, "SELECT note FROM widget_log WHERE widget_id = 2"); got != "added; later" {
				t.Errorf("trigger note = %q", got)
			}
			if got := queryString(t, db, "SELECT CAST(size AS TEXT) FROM widgets WHERE id = 2"); got != "0" {
				t.Errorf("size = %q", got)
			}
		},
		transactionalDDL: true,
	}
}

func postgresEngine(raw string) engine {
	return engine{
		name: "postgres",
		open: func(t *testing.T) (*sql.DB, string) {
			admin, err := sql.Open("pgx", raw)
			if err != nil {
				t.Fatal(err)
			}
			defer admin.Close()
			schema := uniqueName("it_")
			if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				admin, err := sql.Open("pgx", raw)
				if err != nil {
					t.Error(err)
					return
				}
				defer admin.Close()
				if _, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
					t.Error(err)
				}
			})
			u, err := url.Parse(raw)
			if err != nil {
				t.Fatal(err)
			}
			q := u.Query()
			q.Set("search_path", schema)
			u.RawQuery = q.Encode()
			db, err := sql.Open("pgx", u.String())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			return db, u.String()
		},
		lock: migrasql.PostgresLock,
		dir:  "testdata/postgres",
		check: func(t *testing.T, db *sql.DB) {
			if got := queryString(t, db, "SELECT name FROM widgets WHERE id = 1"); got != "it's; a widget" {
				t.Errorf("widget 1 = %q", got)
			}
			if got := queryString(t, db, "SELECT name FROM widgets WHERE id = 2"); got != "tab\there" {
				t.Errorf("widget 2 = %q", got)
			}
			if got := queryString(t, db, "SELECT name FROM widgets WHERE id = 3"); got != "JOINEDSTRING" {
				t.Errorf("widget 3 = %q", got)
			}
			if got := queryString(t, db, "SELECT widget_count()::text || ' ' || widget_label(2)"); got != "3 many" {
				t.Errorf("functions = %q", got)
			}
			if got := queryString(t, db, "SELECT indisvalid::text FROM pg_index WHERE indexrelid = 'widgets_name_idx'::regclass"); got != "true" {
				t.Errorf("index valid = %q", got)
			}
		},
		transactionalDDL: true,
		sleep:            "SELECT pg_sleep(0.25)",
	}
}

func mysqlEngine(dsn string) engine {
	return engine{
		name: "mysql",
		open: func(t *testing.T) (*sql.DB, string) {
			cfg, err := mysql.ParseDSN(dsn)
			if err != nil {
				t.Fatal(err)
			}
			admin, err := sql.Open("mysql", cfg.FormatDSN())
			if err != nil {
				t.Fatal(err)
			}
			defer admin.Close()
			name := uniqueName("it_")
			if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				admin, err := sql.Open("mysql", cfg.FormatDSN())
				if err != nil {
					t.Error(err)
					return
				}
				defer admin.Close()
				if _, err := admin.Exec("DROP DATABASE " + name); err != nil {
					t.Error(err)
				}
			})
			cfg.DBName = name
			db, err := sql.Open("mysql", cfg.FormatDSN())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			u := url.URL{Scheme: "mysql", Host: cfg.Addr, Path: "/" + name}
			if cfg.Passwd != "" {
				u.User = url.UserPassword(cfg.User, cfg.Passwd)
			} else {
				u.User = url.User(cfg.User)
			}
			return db, u.String()
		},
		lock: migrasql.MySQLLock,
		dir:  "testdata/mysql",
		check: func(t *testing.T, db *sql.DB) {
			if got := queryString(t, db, "SELECT name FROM widgets WHERE id = 1"); got != "it's; a widget" {
				t.Errorf("widget 1 = %q", got)
			}
			if _, err := db.Exec("CALL add_widgets(3)"); err != nil {
				t.Fatal(err)
			}
			if got := queryString(t, db, "SELECT GROUP_CONCAT(name ORDER BY id) FROM widgets WHERE id > 100"); got != "two,many" {
				t.Errorf("procedure rows = %q", got)
			}
			if _, err := db.Exec("INSERT INTO widgets (id, name) VALUES (9, '  padded  ')"); err != nil {
				t.Fatal(err)
			}
			if got := queryString(t, db, "SELECT name FROM widgets WHERE id = 9"); got != "padded" {
				t.Errorf("trigger trimmed name = %q", got)
			}
		},
		sleep: "SELECT SLEEP(0.25)",
	}
}

func forEachEngine(t *testing.T, fn func(t *testing.T, e engine)) {
	for _, e := range engines(t) {
		t.Run(e.name, func(t *testing.T) { fn(t, e) })
	}
}

func states(t *testing.T, m *migrasql.Migrator) map[string]migrasql.MigrationState {
	t.Helper()
	statuses, err := m.Status(t.Context())
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	out := make(map[string]migrasql.MigrationState, len(statuses))
	for _, s := range statuses {
		out[s.ID] = s.State
		if s.State == migrasql.Applied && time.Since(s.AppliedAt).Abs() > time.Minute {
			t.Errorf("Status() %s applied at %v, want about now", s.ID, s.AppliedAt)
		}
		if s.Changed {
			t.Errorf("Status() %s is changed", s.ID)
		}
	}
	return out
}

func countState(states map[string]migrasql.MigrationState, state migrasql.MigrationState) int {
	n := 0
	for _, s := range states {
		if s == state {
			n++
		}
	}
	return n
}

func TestIntegrationLifecycle(t *testing.T) {
	forEachEngine(t, func(t *testing.T, e engine) {
		ctx := t.Context()
		db, _ := e.open(t)
		source := &migrasql.DirMigrationSource{Dir: e.dir}
		migrations, err := source.GetMigrations()
		if err != nil {
			t.Fatalf("GetMigrations() error = %v", err)
		}
		n := len(migrations)
		m := &migrasql.Migrator{DB: db, Source: source, Lock: e.lock}

		if got := states(t, m); countState(got, migrasql.Pending) != n {
			t.Fatalf("Status() before Exec = %v, want %d pending", got, n)
		}
		done, err := m.Exec(ctx, migrasql.Up, migrasql.ExecOptions{})
		if err != nil {
			t.Fatalf("Exec(Up) error = %v", err)
		}
		if len(done) != n {
			t.Fatalf("Exec(Up) applied %d, want %d", len(done), n)
		}
		e.check(t, db)
		if got := states(t, m); countState(got, migrasql.Applied) != n {
			t.Fatalf("Status() after Exec = %v, want %d applied", got, n)
		}

		done, err = m.Exec(ctx, migrasql.Down, migrasql.ExecOptions{Max: 1})
		if err != nil {
			t.Fatalf("Exec(Down, Max 1) error = %v", err)
		}
		if got, want := ids(done), []string{migrations[n-1].ID}; !slices.Equal(got, want) {
			t.Errorf("Exec(Down, Max 1) = %q, want %q", got, want)
		}
		if done, err = m.Exec(ctx, migrasql.Up, migrasql.ExecOptions{}); err != nil || len(done) != 1 {
			t.Fatalf("Exec(Up) again = %q, %v, want the last migration", ids(done), err)
		}

		done, err = m.Exec(ctx, migrasql.Down, migrasql.ExecOptions{})
		if err != nil {
			t.Fatalf("Exec(Down) error = %v", err)
		}
		want := ids(migrations)
		slices.Reverse(want)
		if got := ids(done); !slices.Equal(got, want) {
			t.Errorf("Exec(Down) = %q, want %q", got, want)
		}
		if _, err := db.Exec("SELECT id FROM widgets"); err == nil {
			t.Error("widgets still exists after rolling everything back")
		}

		if done, err = m.Mark(ctx, migrasql.Up, migrasql.ExecOptions{}); err != nil || len(done) != n {
			t.Fatalf("Mark(Up) = %q, %v", ids(done), err)
		}
		if got := states(t, m); countState(got, migrasql.Applied) != n {
			t.Errorf("Status() after Mark = %v, want %d applied", got, n)
		}
		if _, err := db.Exec("SELECT id FROM widgets"); err == nil {
			t.Error("Mark(Up) ran the migrations")
		}
		if done, err = m.Mark(ctx, migrasql.Down, migrasql.ExecOptions{}); err != nil || len(done) != n {
			t.Fatalf("Mark(Down) = %q, %v", ids(done), err)
		}
		if got := states(t, m); countState(got, migrasql.Pending) != n {
			t.Errorf("Status() after Mark(Down) = %v, want %d pending", got, n)
		}
	})
}

func TestIntegrationFailureRollsBack(t *testing.T) {
	forEachEngine(t, func(t *testing.T, e engine) {
		ctx := t.Context()
		db, _ := e.open(t)
		m := &migrasql.Migrator{DB: db, Lock: e.lock, Source: &migrasql.MemoryMigrationSource{Migrations: []*migrasql.Migration{
			{ID: "001_ok", UpStatements: []string{"CREATE TABLE ok_t (id INTEGER PRIMARY KEY)"}},
			{ID: "002_bad", UpStatements: []string{"CREATE TABLE bad_t (id INTEGER PRIMARY KEY)", "INSERT INTO no_such_table VALUES (1)"}},
		}}}

		done, err := m.Exec(ctx, migrasql.Up, migrasql.ExecOptions{})
		if err == nil || !strings.Contains(err.Error(), "up 002_bad: statement 2 of 2") {
			t.Fatalf("Exec() error = %v, want statement 2 of 002_bad to fail", err)
		}
		if got, want := ids(done), []string{"001_ok"}; !slices.Equal(got, want) {
			t.Errorf("Exec() = %q, want %q", got, want)
		}
		got := states(t, m)
		if got["001_ok"] != migrasql.Applied || got["002_bad"] != migrasql.Pending {
			t.Errorf("Status() = %v, want 001_ok applied and 002_bad pending", got)
		}
		_, err = db.Exec("SELECT id FROM bad_t")
		if e.transactionalDDL && err == nil {
			t.Error("bad_t exists, want the failed migration rolled back")
		}
	})
}
