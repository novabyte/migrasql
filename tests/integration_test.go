// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"hash/fnv"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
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
			if got := queryString(t, db, "SELECT [end] FROM widget_log WHERE widget_id = 2"); got != "done!" {
				t.Errorf("trigger [end] = %q", got)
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
			if got := queryString(t, db, "SELECT widget_between(1, 2)::text"); got != "2" {
				t.Errorf("widget_between = %q", got)
			}
			if got := queryString(t, db, "SELECT pg_get_ruledef(oid) FROM pg_rewrite WHERE rulename = 'widget_names_insert'"); strings.Count(got, "INSERT INTO") != 2 {
				t.Errorf("rule = %q, want two INSERT actions", got)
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
		migrations, err := source.Load(t.Context())
		if err != nil {
			t.Fatalf("Load() error = %v", err)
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
		durations := func(want bool) {
			t.Helper()
			statuses, err := m.Status(ctx)
			if err != nil {
				t.Fatalf("Status() error = %v", err)
			}
			for _, s := range statuses {
				if (s.Duration > 0) != want || s.Duration%time.Millisecond != 0 {
					t.Errorf("Status() %s has Duration %v, want a whole number of milliseconds = %t", s.ID, s.Duration, want)
				}
			}
		}
		durations(true)

		done, err = m.Exec(ctx, migrasql.Down, migrasql.ExecOptions{})
		if err != nil {
			t.Fatalf("Exec(Down) error = %v", err)
		}
		if got, want := ids(done), []string{migrations[n-1].ID}; !slices.Equal(got, want) {
			t.Errorf("Exec(Down) = %q, want only the last migration %q", got, want)
		}
		if done, err = m.Exec(ctx, migrasql.Up, migrasql.ExecOptions{}); err != nil || len(done) != 1 {
			t.Fatalf("Exec(Up) again = %q, %v, want the last migration", ids(done), err)
		}

		done, err = m.Exec(ctx, migrasql.Down, migrasql.ExecOptions{All: true})
		if err != nil {
			t.Fatalf("Exec(Down, All) error = %v", err)
		}
		want := ids(migrations)
		slices.Reverse(want)
		if got := ids(done); !slices.Equal(got, want) {
			t.Errorf("Exec(Down, All) = %q, want %q", got, want)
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
		durations(false)
		if _, err := db.Exec("SELECT id FROM widgets"); err == nil {
			t.Error("Mark(Up) ran the migrations")
		}
		if done, err = m.Mark(ctx, migrasql.Down, migrasql.ExecOptions{All: true}); err != nil || len(done) != n {
			t.Fatalf("Mark(Down, All) = %q, %v", ids(done), err)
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

// TestIntegrationDownWithPendingHole reproduces a pending migration between
// applied ones, as after merging a branch, and checks that Down never applies
// it or records it.
// TestIntegrationMarkMissing checks that Mark removes the record of a
// migration whose file is gone, while Exec refuses to roll it back.
func TestIntegrationMarkMissing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, e engine) {
		ctx := t.Context()
		db, _ := e.open(t)
		a := &migrasql.Migration{ID: "001_a", UpStatements: []string{"CREATE TABLE missing_a (id INTEGER PRIMARY KEY)"}, DownStatements: []string{"DROP TABLE missing_a"}}
		b := &migrasql.Migration{ID: "002_b", UpStatements: []string{"CREATE TABLE missing_b (id INTEGER PRIMARY KEY)"}, DownStatements: []string{"DROP TABLE missing_b"}}
		before := &migrasql.Migrator{DB: db, Lock: e.lock, Source: &migrasql.MemoryMigrationSource{Migrations: []*migrasql.Migration{a, b}}}
		if done, err := before.Exec(ctx, migrasql.Up, migrasql.ExecOptions{}); err != nil || len(done) != 2 {
			t.Fatalf("Exec(Up) = %q, %v, want both applied", ids(done), err)
		}

		m := &migrasql.Migrator{DB: db, Lock: e.lock, AllowMissing: true, Source: &migrasql.MemoryMigrationSource{Migrations: []*migrasql.Migration{a}}}
		if _, err := m.Exec(ctx, migrasql.Down, migrasql.ExecOptions{}); !errors.Is(err, migrasql.ErrMissing) {
			t.Fatalf("Exec(Down) error = %v, want ErrMissing", err)
		}
		done, err := m.Mark(ctx, migrasql.Down, migrasql.ExecOptions{})
		if err != nil || !slices.Equal(ids(done), []string{"002_b"}) {
			t.Fatalf("Mark(Down) = %q, %v, want 002_b", ids(done), err)
		}
		if got := states(t, m); len(got) != 1 || got["001_a"] != migrasql.Applied {
			t.Errorf("Status() after Mark(Down) = %v, want only 001_a applied", got)
		}
		if _, err := db.Exec("SELECT id FROM missing_b"); err != nil {
			t.Errorf("missing_b is gone, want Mark to leave it: %v", err)
		}
	})
}

func TestIntegrationDownWithPendingHole(t *testing.T) {
	forEachEngine(t, func(t *testing.T, e engine) {
		ctx := t.Context()
		db, _ := e.open(t)
		a := &migrasql.Migration{ID: "001_a", UpStatements: []string{"CREATE TABLE hole_a (id INTEGER PRIMARY KEY)"}, DownStatements: []string{"DROP TABLE hole_a"}}
		b := &migrasql.Migration{ID: "002_b", UpStatements: []string{"CREATE TABLE hole_b (id INTEGER PRIMARY KEY)"}, DownStatements: []string{"DROP TABLE hole_b"}}
		c := &migrasql.Migration{ID: "003_c", UpStatements: []string{"CREATE TABLE hole_c (id INTEGER PRIMARY KEY)"}, DownStatements: []string{"DROP TABLE hole_c"}}

		before := &migrasql.Migrator{DB: db, Lock: e.lock, Source: &migrasql.MemoryMigrationSource{Migrations: []*migrasql.Migration{a, c}}}
		if done, err := before.Exec(ctx, migrasql.Up, migrasql.ExecOptions{}); err != nil || len(done) != 2 {
			t.Fatalf("Exec(Up) without 002_b = %q, %v, want 001_a and 003_c", ids(done), err)
		}

		m := &migrasql.Migrator{DB: db, Lock: e.lock, Source: &migrasql.MemoryMigrationSource{Migrations: []*migrasql.Migration{a, b, c}}}
		if got := states(t, m); got["001_a"] != migrasql.Applied || got["002_b"] != migrasql.Pending || got["003_c"] != migrasql.Applied {
			t.Fatalf("Status() = %v, want 002_b pending between applied migrations", got)
		}

		done, err := m.Exec(ctx, migrasql.Down, migrasql.ExecOptions{Max: 1})
		if err != nil {
			t.Fatalf("Exec(Down, Max 1) error = %v", err)
		}
		if got, want := ids(done), []string{"003_c"}; !slices.Equal(got, want) {
			t.Errorf("Exec(Down, Max 1) = %q, want %q", got, want)
		}
		if got := states(t, m); got["001_a"] != migrasql.Applied || got["002_b"] != migrasql.Pending || got["003_c"] != migrasql.Pending {
			t.Errorf("Status() after Exec(Down, Max 1) = %v, want only 001_a applied", got)
		}
		if _, err := db.Exec("SELECT id FROM hole_b"); err == nil {
			t.Error("hole_b exists, Down applied the pending migration")
		}

		done, err = m.Exec(ctx, migrasql.Down, migrasql.ExecOptions{All: true})
		if err != nil {
			t.Fatalf("Exec(Down, All) error = %v", err)
		}
		if got, want := ids(done), []string{"001_a"}; !slices.Equal(got, want) {
			t.Errorf("Exec(Down, All) = %q, want %q", got, want)
		}
		if got := states(t, m); countState(got, migrasql.Pending) != 3 {
			t.Errorf("Status() after Exec(Down, All) = %v, want everything pending", got)
		}
		if _, err := db.Exec("SELECT id FROM hole_b"); err == nil {
			t.Error("hole_b exists, Down applied the pending migration")
		}
	})
}

func TestIntegrationChecksum(t *testing.T) {
	forEachEngine(t, func(t *testing.T, e engine) {
		ctx := t.Context()
		db, _ := e.open(t)
		migration := &migrasql.Migration{ID: "001_a", UpStatements: []string{"CREATE TABLE a_t (id INTEGER PRIMARY KEY)"}}
		m := &migrasql.Migrator{DB: db, Lock: e.lock, Source: &migrasql.MemoryMigrationSource{Migrations: []*migrasql.Migration{migration}}}
		if _, err := m.Exec(ctx, migrasql.Up, migrasql.ExecOptions{}); err != nil {
			t.Fatal(err)
		}

		migration.UpStatements = []string{"CREATE TABLE a_t (id BIGINT PRIMARY KEY)"}
		statuses, err := m.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(statuses) != 1 || !statuses[0].Changed || len(statuses[0].Checksum) != 64 {
			t.Errorf("Status() = %+v, want 001_a changed", statuses)
		}
		var changed []string
		m.OnEvent = func(event migrasql.Event) {
			if event.Kind == migrasql.EventChanged {
				changed = append(changed, event.Migration.ID)
			}
		}
		if _, err := m.Exec(ctx, migrasql.Up, migrasql.ExecOptions{}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(changed, []string{"001_a"}) {
			t.Errorf("EventChanged for %q, want 001_a", changed)
		}

		m.RejectChanged = true
		if _, err := m.Exec(ctx, migrasql.Up, migrasql.ExecOptions{}); err == nil || !strings.Contains(err.Error(), `applied migration "001_a" was changed`) {
			t.Fatalf("Exec() with RejectChanged error = %v, want 001_a changed", err)
		}
		if _, err := m.Mark(ctx, migrasql.Down, migrasql.ExecOptions{}); err != nil {
			t.Fatalf("Mark(Down) with RejectChanged error = %v", err)
		}
		if _, err := m.Mark(ctx, migrasql.Up, migrasql.ExecOptions{}); err != nil {
			t.Fatalf("Mark(Up) with RejectChanged error = %v", err)
		}
		if statuses, err := m.Status(ctx); err != nil || len(statuses) != 1 || statuses[0].Changed {
			t.Errorf("Status() after marking again = %+v, %v, want 001_a not changed", statuses, err)
		}
		if _, err := m.Exec(ctx, migrasql.Up, migrasql.ExecOptions{}); err != nil {
			t.Errorf("Exec() with RejectChanged after marking again error = %v", err)
		}
	})
}

func TestIntegrationConcurrentMigrators(t *testing.T) {
	forEachEngine(t, func(t *testing.T, e engine) {
		if e.lock == nil {
			t.Skip("no lock for this database")
		}
		ctx := t.Context()
		db, _ := e.open(t)
		var migrations []*migrasql.Migration
		for _, id := range []string{"001_a", "002_b", "003_c"} {
			migrations = append(migrations, &migrasql.Migration{
				ID:           id,
				UpStatements: []string{e.sleep, "CREATE TABLE t_" + id + " (id INTEGER PRIMARY KEY)"},
			})
		}

		var (
			wg    sync.WaitGroup
			mu    sync.Mutex
			total []string
		)
		for range 3 {
			wg.Go(func() {
				m := &migrasql.Migrator{DB: db, Lock: e.lock, Source: &migrasql.MemoryMigrationSource{Migrations: migrations}}
				done, err := m.Exec(ctx, migrasql.Up, migrasql.ExecOptions{})
				if err != nil {
					t.Errorf("Exec() error = %v", err)
				}
				mu.Lock()
				total = append(total, ids(done)...)
				mu.Unlock()
			})
		}
		wg.Wait()
		slices.Sort(total)
		if want := []string{"001_a", "002_b", "003_c"}; !slices.Equal(total, want) {
			t.Errorf("migrations applied = %q, want each once: %q", total, want)
		}
	})
}

// TestIntegrationCancelWithLock cancels a migration while it runs with the
// lock held. The drivers close the connection when the context ends, so the
// unlock finds it closed, which must not be reported as an error, and the
// database releases the lock, so another Migrator can take it.
func TestIntegrationCancelWithLock(t *testing.T) {
	forEachEngine(t, func(t *testing.T, e engine) {
		if e.lock == nil {
			t.Skip("no lock for this database")
		}
		db, _ := e.open(t)
		source := &migrasql.MemoryMigrationSource{Migrations: []*migrasql.Migration{
			{ID: "001_slow", UpStatements: []string{strings.Replace(e.sleep, "0.25", "2", 1)}},
		}}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		m := &migrasql.Migrator{DB: db, Lock: e.lock, Source: source, OnEvent: func(event migrasql.Event) {
			if event.Kind == migrasql.EventStarted {
				time.AfterFunc(200*time.Millisecond, cancel)
			}
		}}
		_, err := m.Exec(ctx, migrasql.Up, migrasql.ExecOptions{})
		if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "unlock") {
			t.Fatalf("Exec() error = %v, want only the cancellation", err)
		}

		waitCtx, stop := context.WithTimeout(t.Context(), 10*time.Second)
		defer stop()
		other := &migrasql.Migrator{DB: db, Lock: e.lock, Source: source}
		if got, err := other.Status(waitCtx); err != nil || len(got) != 1 || got[0].State != migrasql.Pending {
			t.Errorf("Status() after the cancellation = %v, %v, want 001_slow pending", got, err)
		}
	})
}

func TestIntegrationAutoLock(t *testing.T) {
	forEachEngine(t, func(t *testing.T, e engine) {
		db, _ := e.open(t)
		source := &migrasql.DirMigrationSource{Dir: e.dir}
		migrations, err := source.Load(t.Context())
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		m := &migrasql.Migrator{DB: db, Source: source, Lock: migrasql.AutoLock}
		// On PostgreSQL, count migrasql's advisory lock from another
		// connection while the first migration runs, to see AutoLock chose
		// one. Other clients of a shared server can hold advisory locks too.
		// With no Schema the lock is keyed by current_schema().
		schema := m.Schema
		if e.name == "postgres" {
			schema = queryString(t, db, "SELECT current_schema()")
		}
		key := postgresLockKey(schema, cmp.Or(m.Table, migrasql.DefaultTable))
		advisoryLocks := ""
		m.OnEvent = func(event migrasql.Event) {
			if e.name == "postgres" && event.Kind == migrasql.EventStarted && advisoryLocks == "" {
				if err := db.QueryRow(countPostgresLock, key).Scan(&advisoryLocks); err != nil {
					t.Fatalf("count the advisory lock: %v", err)
				}
			}
		}
		done, err := m.Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{})
		if err != nil {
			t.Fatalf("Exec(Up) with AutoLock error = %v", err)
		}
		if len(done) != len(migrations) {
			t.Fatalf("Exec(Up) applied %d, want %d", len(done), len(migrations))
		}
		e.check(t, db)
		if e.name == "postgres" && advisoryLocks != "1" {
			t.Errorf("migrasql advisory locks while migrating = %q, want 1", advisoryLocks)
		}
		if got := states(t, m); countState(got, migrasql.Applied) != len(migrations) {
			t.Errorf("Status() with AutoLock = %v, want all applied", got)
		}
	})
}

// postgresLockKey is a copy of how PostgresLock keys its advisory lock for
// a schema and table, which is not exported.
func postgresLockKey(schema, table string) int64 {
	h := fnv.New64a()
	h.Write([]byte("migrasql:" + schema + "." + table))
	return int64(h.Sum64())
}

// countPostgresLock counts the sessions which hold the advisory lock with the
// bigint key $1 in the current database. pg_locks shows the high half of the
// key in classid and the low half in objid, both unsigned, with objsubid 1.
// Sessions waiting for the lock are not counted.
const countPostgresLock = `SELECT count(*)::text FROM pg_locks
WHERE locktype = 'advisory' AND granted
	AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
	AND objsubid = 1 AND ((classid::bigint << 32) | objid::bigint) = $1`

func TestIntegrationSchemaAndTable(t *testing.T) {
	raw := os.Getenv(postgresURLEnv)
	if raw == "" {
		t.Skipf("%s is not set", postgresURLEnv)
	}
	e := postgresEngine(raw)
	db, _ := e.open(t)
	schema := queryString(t, db, "SELECT current_schema()")
	m := &migrasql.Migrator{DB: db, Lock: e.lock, Schema: schema, Table: "schema_history", Source: &migrasql.MemoryMigrationSource{Migrations: []*migrasql.Migration{
		{ID: "001_a", UpStatements: []string{"SET search_path TO public", "SELECT 1"}},
	}}}
	if _, err := m.Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{}); err != nil {
		t.Fatalf("Exec() error = %v", err)
	}
	if got := queryString(t, db, "SELECT id FROM "+schema+".schema_history"); got != "001_a" {
		t.Errorf("history id = %q, want 001_a", got)
	}
}

// TestIntegrationSQLiteAttachedSchema keeps the history table in an attached
// SQLite database, which is what Schema names on SQLite.
func TestIntegrationSQLiteAttachedSchema(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "main.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// A database is attached to one connection, so keep only that one.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("ATTACH DATABASE ? AS aux", filepath.Join(dir, "aux.db")); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	m := &migrasql.Migrator{DB: db, Schema: "aux", Table: "aux_history", Source: &migrasql.MemoryMigrationSource{Migrations: []*migrasql.Migration{
		{ID: "001_a", UpStatements: []string{"CREATE TABLE attached_a (id INTEGER PRIMARY KEY)"}, DownStatements: []string{"DROP TABLE attached_a"}},
		{ID: "002_b", UpStatements: []string{"CREATE TABLE attached_b (id INTEGER PRIMARY KEY)"}, DownStatements: []string{"DROP TABLE attached_b"}},
	}}}
	history := func() string {
		return queryString(t, db, "SELECT coalesce(group_concat(id), '') FROM (SELECT id FROM aux.aux_history ORDER BY id)")
	}

	if got := states(t, m); countState(got, migrasql.Pending) != 2 {
		t.Fatalf("Status() before Exec = %v, want 2 pending", got)
	}
	if done, err := m.Exec(ctx, migrasql.Up, migrasql.ExecOptions{}); err != nil || len(done) != 2 {
		t.Fatalf("Exec(Up) = %q, %v, want 2 applied", ids(done), err)
	}
	if got := history(); got != "001_a,002_b" {
		t.Errorf("aux.aux_history = %q, want 001_a,002_b", got)
	}
	if got := queryString(t, db, "SELECT count(*) FROM main.sqlite_master WHERE name = 'aux_history'"); got != "0" {
		t.Errorf("main has %s aux_history tables, want the history only in aux", got)
	}
	if got := states(t, m); countState(got, migrasql.Applied) != 2 {
		t.Errorf("Status() after Exec = %v, want 2 applied", got)
	}
	if done, err := m.Exec(ctx, migrasql.Down, migrasql.ExecOptions{Max: 1}); err != nil || !slices.Equal(ids(done), []string{"002_b"}) {
		t.Fatalf("Exec(Down, Max 1) = %q, %v, want 002_b", ids(done), err)
	}
	if got := history(); got != "001_a" {
		t.Errorf("aux.aux_history after Exec(Down) = %q, want 001_a", got)
	}
}

// TestIntegrationNotransactionSessionState checks that a session setting
// changed by a notransaction migration does not reach the pool, and that it
// does with ReuseConnection. The pool holds one connection, so a query after
// Exec reuses the migration's connection if it was returned to the pool.
func TestIntegrationNotransactionSessionState(t *testing.T) {
	settings := map[string]struct{ set, get, changed string }{
		"sqlite":   {set: "PRAGMA cache_size = 1234", get: "PRAGMA cache_size", changed: "1234"},
		"postgres": {set: "SET statement_timeout = 1234", get: "SHOW statement_timeout", changed: "1234ms"},
		"mysql":    {set: "SET SESSION wait_timeout = 1234", get: "SELECT @@SESSION.wait_timeout", changed: "1234"},
	}
	forEachEngine(t, func(t *testing.T, e engine) {
		setting, ok := settings[e.name]
		if !ok {
			t.Fatalf("no session setting for %s", e.name)
		}
		for _, reuse := range []bool{false, true} {
			db, _ := e.open(t)
			db.SetMaxOpenConns(1)
			m := &migrasql.Migrator{DB: db, Lock: e.lock, ReuseConnection: reuse, Source: &migrasql.MemoryMigrationSource{Migrations: []*migrasql.Migration{
				{ID: "001_set", UpStatements: []string{setting.set}, NoTransactionUp: true},
			}}}
			if _, err := m.Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{}); err != nil {
				t.Fatalf("Exec() with ReuseConnection %v error = %v", reuse, err)
			}
			if got := queryString(t, db, setting.get); (got == setting.changed) != reuse {
				t.Errorf("with ReuseConnection %v, %s = %q after Exec, want it changed = %v", reuse, setting.get, got, reuse)
			}
		}
	})
}
