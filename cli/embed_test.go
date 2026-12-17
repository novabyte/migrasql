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

func TestEmbeddedHelp(t *testing.T) {
	source := &migrasql.FSMigrationSource{FileSystem: embeddedFiles}
	appDB := unreachableDB(t)
	databaseFlags := []string{"  -url URL", "  -url-env string", "  -driver driver"}
	const dirFlag = "  -dir directory"

	cases := []struct {
		name     string
		opts     Options
		args     []string
		want     []string
		dontWant []string
	}{
		{
			name: "standalone shows every flag",
			args: []string{"help"},
			want: append([]string{dirFlag, "The database URL is read from $DATABASE_URL"}, databaseFlags...),
		}, {
			name:     "app database hides the database flags",
			opts:     Options{Migrator: &migrasql.Migrator{DB: appDB, Source: source}},
			args:     []string{"help"},
			dontWant: append([]string{dirFlag, "DATABASE_URL"}, databaseFlags...),
		}, {
			name:     "app database hides them for a command",
			opts:     Options{Migrator: &migrasql.Migrator{DB: appDB, Source: source}},
			args:     []string{"help", "up"},
			want:     []string{"  -lock string", "  -n N"},
			dontWant: append([]string{dirFlag}, databaseFlags...),
		}, {
			name:     "embedded migrations show -dir for new",
			opts:     Options{Migrator: &migrasql.Migrator{DB: appDB, Source: source}, Dir: "db/migrations"},
			args:     []string{"help", "new"},
			want:     []string{dirFlag, "which new writes migration files to", `(default "db/migrations")`},
			dontWant: databaseFlags,
		}, {
			name:     "source without a database keeps the database flags",
			opts:     Options{Source: source},
			args:     []string{"help", "status"},
			want:     databaseFlags,
			dontWant: []string{dirFlag},
		}, {
			name: "template table is the default",
			opts: Options{Migrator: &migrasql.Migrator{Table: "app_migrations"}},
			args: []string{"help", "up"},
			want: []string{`(default "app_migrations")`},
		}, {
			name:     "template lock is the default",
			opts:     Options{Migrator: &migrasql.Migrator{DB: appDB, Lock: migrasql.PostgresLock}},
			args:     []string{"help", "up"},
			want:     []string{"(default the program's own lock)"},
			dontWant: []string{`(default "auto")`},
		}, {
			name: "auto asks the program's database",
			opts: Options{Migrator: &migrasql.Migrator{DB: appDB}},
			args: []string{"help", "status"},
			want: []string{"auto asks the database", `(default "auto")`},
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got := run(t, tt.opts, nil, tt.args...)
			if got.code != ExitOK {
				t.Fatalf("Run(%q) = %d, stderr %q", tt.args, got.code, got.stderr)
			}
			for _, want := range tt.want {
				if !strings.Contains(got.stdout, want) {
					t.Errorf("help does not contain %q:\n%s", want, got.stdout)
				}
			}
			for _, dontWant := range tt.dontWant {
				if strings.Contains(got.stdout, dontWant) {
					t.Errorf("help contains %q:\n%s", dontWant, got.stdout)
				}
			}
		})
	}
}

func TestEmbeddedDir(t *testing.T) {
	source := &migrasql.FSMigrationSource{FileSystem: embeddedFiles}
	for _, opts := range []Options{{Source: source}, {Migrator: &migrasql.Migrator{Source: source}}} {
		for _, args := range [][]string{{"status", "-dir", "x"}, {"-dir", "x", "validate"}, {"-dir", "x", "up", "-dry-run"}} {
			got := run(t, opts, nil, args...)
			if got.code != ExitUsage || !strings.Contains(got.stderr, "-dir is only used by new, the migrations are built into the program") {
				t.Errorf("Run(%q) = %d %q, want a usage error for -dir", args, got.code, got.stderr)
			}
		}
		got := run(t, opts, nil, "validate")
		if got.code != ExitOK || got.stdout != "2 migrations are valid\n" {
			t.Errorf("validate = %d %q %q, want the embedded migrations", got.code, got.stdout, got.stderr)
		}
	}

	dir := filepath.Join(t.TempDir(), "db", "migrations")
	opts := Options{Migrator: &migrasql.Migrator{Source: source}, Dir: dir}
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
