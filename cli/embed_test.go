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

package cli

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/novabyte/migrasql"
)

var errNoConnection = errors.New("test database has no connections")

// unreachable is a database/sql connector which never connects, so a test
// can tell which database a command used from its error, and whether it was
// closed: a closed *sql.DB fails with "sql: database is closed" instead.
type unreachable struct{}

func (unreachable) Connect(context.Context) (driver.Conn, error) { return nil, errNoConnection }
func (unreachable) Driver() driver.Driver                        { return unreachableDriver{} }

type unreachableDriver struct{}

func (unreachableDriver) Open(string) (driver.Conn, error) { return nil, errNoConnection }

func unreachableDB(t *testing.T) *sql.DB {
	t.Helper()
	db := sql.OpenDB(unreachable{})
	t.Cleanup(func() { db.Close() })
	return db
}

func checkOpen(t *testing.T, db *sql.DB) {
	t.Helper()
	if err := db.Ping(); !errors.Is(err, errNoConnection) {
		t.Errorf("Ping() error = %v, want the database still open", err)
	}
}

func checkClosed(t *testing.T, db *sql.DB) {
	t.Helper()
	if err := db.Ping(); err == nil || errors.Is(err, errNoConnection) {
		t.Errorf("Ping() error = %v, want the database closed", err)
	}
}

func sameFunc(a, b migrasql.LockFunc) bool {
	return reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer()
}

var embeddedFiles = fstest.MapFS{
	"001_users.sql": {Data: []byte("-- +migrate Up\nCREATE TABLE users (id int);\n-- +migrate Down\nDROP TABLE users;\n")},
	"002_names.sql": {Data: []byte("-- +migrate Up\nALTER TABLE users ADD COLUMN name text;\n")},
}

// TestEmbeddedDir checks that new writes to Options.Dir, or -dir if given,
// when the migrations are built into the program.
func TestEmbeddedDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "db", "migrations")
	opts := Options{Migrator: &migrasql.Migrator{Source: &migrasql.FSMigrationSource{FileSystem: embeddedFiles}}, Dir: dir}
	if got := run(t, opts, nil, "new", "add_email"); got.code != ExitOK {
		t.Fatalf("new = %d %q", got.code, got.stderr)
	}
	other := t.TempDir()
	if got := run(t, opts, nil, "new", "-dir", other, "add_phone"); got.code != ExitOK {
		t.Fatalf("new -dir = %d %q", got.code, got.stderr)
	}
	for _, d := range []string{dir, other} {
		if entries, err := os.ReadDir(d); err != nil || len(entries) != 1 {
			t.Errorf("new wrote %v to %s, %v, want one file", entries, d, err)
		}
	}
}

func TestEmbeddedMigrator(t *testing.T) {
	source := &migrasql.FSMigrationSource{FileSystem: embeddedFiles}
	migratorFor := func(t *testing.T, opts Options, args ...string) (*migrasql.Migrator, func()) {
		t.Helper()
		r := newRunner(opts)
		if inv, code := r.parse(args); inv == nil {
			t.Fatalf("parse(%q) = %d", args, code)
		}
		m, closeDB, err := r.migrator(t.Context())
		if err != nil {
			t.Fatalf("migrator() error = %v", err)
		}
		return m, closeDB
	}

	t.Run("template settings are defaults which given flags override", func(t *testing.T) {
		appDB := unreachableDB(t)
		var appEvents []migrasql.EventKind
		template := &migrasql.Migrator{
			DB: appDB, Source: source, Lock: migrasql.PostgresLock,
			Table: "app_migrations", Schema: "app",
			AllowMissing: true, RejectChanged: true, ReuseConnection: true,
			OnEvent: func(event migrasql.Event) { appEvents = append(appEvents, event.Kind) },
		}
		m, closeDB := migratorFor(t, Options{Migrator: template}, "-allow-missing=false", "status", "-table", "other_migrations", "-allow-no-down")
		switch {
		case m.DB != appDB:
			t.Error("DB is not the program's database")
		case m.Source != source:
			t.Error("Source is not the program's source")
		case !sameFunc(m.Lock, migrasql.PostgresLock):
			t.Error("Lock is not the program's lock")
		case m.Table != "other_migrations" || m.Schema != "app":
			t.Errorf("Table, Schema = %q, %q, want other_migrations, app", m.Table, m.Schema)
		case m.AllowMissing || !m.AllowNoDown || m.AllowOutOfOrder || !m.RejectChanged || !m.ReuseConnection:
			t.Errorf("flags = %+v, want the given flags over the template", m)
		}
		m.OnEvent(migrasql.Event{Kind: migrasql.EventLocked})
		if len(appEvents) != 1 {
			t.Errorf("program's OnEvent got %v, want the event too", appEvents)
		}
		if template.Table != "app_migrations" || template.AllowNoDown {
			t.Errorf("template changed to %+v", template)
		}
		closeDB()
		checkOpen(t, appDB)
	})

	t.Run("lock", func(t *testing.T) {
		appDB := unreachableDB(t)
		cases := []struct {
			name     string
			template migrasql.LockFunc
			args     []string
			want     migrasql.LockFunc
		}{
			{name: "nil template lock is auto", args: []string{"up"}, want: migrasql.AutoLock},
			{name: "template lock is kept", template: migrasql.MySQLLock, args: []string{"up"}, want: migrasql.MySQLLock},
			{name: "empty lock keeps the template lock", template: migrasql.MySQLLock, args: []string{"up", "-lock", ""}, want: migrasql.MySQLLock},
			{name: "explicit auto", template: migrasql.MySQLLock, args: []string{"-lock", "auto", "up"}, want: migrasql.AutoLock},
			{name: "explicit postgres", args: []string{"up", "-lock", "postgres"}, want: migrasql.PostgresLock},
			{name: "explicit none", template: migrasql.PostgresLock, args: []string{"up", "-lock", "none"}},
		}
		for _, tt := range cases {
			t.Run(tt.name, func(t *testing.T) {
				m, _ := migratorFor(t, Options{Migrator: &migrasql.Migrator{DB: appDB, Lock: tt.template}}, tt.args...)
				if tt.want == nil {
					if m.Lock != nil {
						t.Error("Lock is set, want none")
					}
				} else if !sameFunc(m.Lock, tt.want) {
					t.Errorf("Lock is not the wanted lock")
				}
			})
		}
	})

	t.Run("a URL replaces the program's database", func(t *testing.T) {
		cases := []struct {
			name, opened string
			args         []string
			lock         migrasql.LockFunc
		}{
			{name: "url", args: []string{"-url", "postgres://h/db"}, opened: "pgx postgres://h/db", lock: migrasql.PostgresLock},
			{name: "driver with a known scheme", args: []string{"-driver", "mysql", "-url", "mysql://u@h/db"}, opened: "mysql u@tcp(h)/db", lock: migrasql.MySQLLock},
		}
		for _, tt := range cases {
			t.Run(tt.name, func(t *testing.T) {
				appDB, urlDB := unreachableDB(t), unreachableDB(t)
				var opened string
				opts := Options{
					Migrator: &migrasql.Migrator{DB: appDB, Source: source},
					Open: func(_ context.Context, driver, dsn string) (*sql.DB, error) {
						opened = driver + " " + dsn
						return urlDB, nil
					},
				}
				m, closeDB := migratorFor(t, opts, append(tt.args, "status")...)
				if m.DB != urlDB || opened != tt.opened {
					t.Fatalf("DB is not the one from the command line, opened %q, want %q", opened, tt.opened)
				}
				if !sameFunc(m.Lock, tt.lock) {
					t.Error("Lock is not chosen from the URL")
				}
				closeDB()
				checkClosed(t, urlDB)
				checkOpen(t, appDB)
			})
		}
	})

	t.Run("commands use the program's database and leave it open", func(t *testing.T) {
		appDB := unreachableDB(t)
		env := map[string]string{"DATABASE_URL": "mysql://h/other"}
		got := run(t, Options{Migrator: &migrasql.Migrator{DB: appDB, Source: source}}, env, "status")
		if got.code != ExitError || !strings.Contains(got.stderr, errNoConnection.Error()) {
			t.Errorf("status = %d %q, want the program's database used", got.code, got.stderr)
		}
		checkOpen(t, appDB)

		got = run(t, Options{Migrator: &migrasql.Migrator{DB: appDB, Source: source}}, nil, "status", "-lock", "")
		if got.code != ExitUsage || !strings.Contains(got.stderr, `-lock is ""`) {
			t.Errorf("status -lock '' without a program lock = %d %q, want a usage error", got.code, got.stderr)
		}
	})
}
