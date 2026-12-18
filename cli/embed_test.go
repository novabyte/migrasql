// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"flag"
	"fmt"
	"io/fs"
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
// when the migrations are built into the program, and refuses a directory
// which doesn't exist, as where the program is deployed.
func TestEmbeddedDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "db", "migrations")
	opts := Options{Migrator: &migrasql.Migrator{Source: &migrasql.FSMigrationSource{FileSystem: embeddedFiles}}, Dir: dir}
	got := run(t, opts, nil, "new", "add_email")
	want := fmt.Sprintf("migrasql new: directory %q does not exist; run new from the program's module root", dir)
	if got.code != ExitError || !strings.Contains(got.stderr, want) {
		t.Errorf("new without its directory = %d %q, want %q", got.code, got.stderr, want)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("new without its directory created it, Stat() error = %v", err)
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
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

	t.Run("template settings are kept, and flags change the defaults of the others", func(t *testing.T) {
		appDB := unreachableDB(t)
		var appEvents []migrasql.EventKind
		template := &migrasql.Migrator{
			DB: appDB, Source: source, Lock: migrasql.PostgresLock,
			Table: "app_migrations", Schema: "app",
			AllowMissing: true, RejectChanged: true, ReuseConnection: true,
			OnEvent: func(event migrasql.Event) { appEvents = append(appEvents, event.Kind) },
		}
		m, closeDB := migratorFor(t, Options{Migrator: template}, "-allow-missing=false", "status", "-allow-no-down")
		switch {
		case m.DB != appDB:
			t.Error("DB is not the program's database")
		case m.Source != source:
			t.Error("Source is not the program's source")
		case !sameFunc(m.Lock, migrasql.PostgresLock):
			t.Error("Lock is not the program's lock")
		case m.Table != "app_migrations" || m.Schema != "app":
			t.Errorf("Table, Schema = %q, %q, want app_migrations, app", m.Table, m.Schema)
		case m.AllowMissing || !m.AllowNoDown || m.AllowOutOfOrder || !m.RejectChanged || !m.ReuseConnection:
			t.Errorf("flags = %+v, want the given flags over the template", m)
		}
		m.OnEvent(migrasql.Event{Kind: migrasql.EventLocked})
		if len(appEvents) != 1 {
			t.Errorf("program's OnEvent got %v, want the event too", appEvents)
		}
		if template.AllowMissing != true || template.AllowNoDown {
			t.Errorf("template changed to %+v", template)
		}
		closeDB()
		checkOpen(t, appDB)
	})

	t.Run("flags for the program's settings are left out", func(t *testing.T) {
		template := &migrasql.Migrator{DB: unreachableDB(t), Source: source, Lock: migrasql.PostgresLock, Table: "app_migrations", Schema: "app"}
		for _, name := range []string{"-url", "-url-env", "-driver", "-table", "-schema", "-lock"} {
			got := run(t, Options{Migrator: template}, nil, "status", name, "x")
			if got.code != ExitUsage || !strings.Contains(got.stderr, "flag provided but not defined: "+name) {
				t.Errorf("status %s = %d %q, want the flag undefined", name, got.code, got.stderr)
			}
		}
		got := run(t, Options{Migrator: template}, nil, "help", "status")
		for _, name := range []string{"-url", "-url-env", "-driver", "-table", "-schema", "-lock"} {
			if strings.Contains(got.stdout, "  "+name+" ") {
				t.Errorf("help lists %s, want it left out\n%s", name, got.stdout)
			}
		}
	})

	t.Run("flags for settings the program leaves unset stay", func(t *testing.T) {
		cases := []struct {
			name     string
			template *migrasql.Migrator
			want     []string
		}{
			{name: "no database", template: &migrasql.Migrator{Source: source}, want: []string{"-url URL", "-url-env name", "-driver driver", "-table name", "-schema schema", "-lock mode"}},
			{name: "only a database", template: &migrasql.Migrator{DB: unreachableDB(t), Source: source}, want: []string{"-table name", "-schema schema", "-lock mode"}},
		}
		for _, tt := range cases {
			t.Run(tt.name, func(t *testing.T) {
				got := run(t, Options{Migrator: tt.template}, nil, "help", "status")
				for _, want := range tt.want {
					if !strings.Contains(got.stdout, "  "+want+"\n") {
						t.Errorf("help doesn't list %s\n%s", want, got.stdout)
					}
				}
			})
		}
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
			{name: "explicit auto", args: []string{"-lock", "auto", "up"}, want: migrasql.AutoLock},
			{name: "explicit postgres", args: []string{"up", "-lock", "postgres"}, want: migrasql.PostgresLock},
			{name: "explicit none", args: []string{"up", "-lock", "none"}},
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

	t.Run("without the program's database, a URL chooses one", func(t *testing.T) {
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
				urlDB := unreachableDB(t)
				var opened string
				opts := Options{
					Migrator: &migrasql.Migrator{Source: source},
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

// TestOpenDB checks that commands open the program's database with OpenDB
// only when they need one, after the command line is parsed, and close it.
func TestOpenDB(t *testing.T) {
	source := &migrasql.FSMigrationSource{FileSystem: embeddedFiles}
	var opened []*sql.DB
	var config string
	opts := Options{
		Migrator: &migrasql.Migrator{Source: source},
		Flags:    func(fs *flag.FlagSet) { fs.StringVar(&config, "config", "", "configuration `file`") },
		OpenDB: func(context.Context) (*sql.DB, error) {
			switch config {
			case "app.yml":
				db := sql.OpenDB(unreachable{})
				opened = append(opened, db)
				return db, nil
			case "none.yml":
				return nil, nil
			default:
				return nil, fmt.Errorf("config is %q", config)
			}
		},
	}

	dir := t.TempDir()
	for _, args := range [][]string{{"help"}, {"help", "up"}, {"version"}, {"validate"}, {"new", "-dir", dir, "x"}, {"up", "-h"}, {"sideways"}, {"-url", "postgres://h/db", "up"}} {
		run(t, opts, nil, args...)
	}
	if len(opened) != 0 {
		t.Errorf("OpenDB opened %d databases for commands which need none", len(opened))
	}

	for _, args := range [][]string{{"-config", "app.yml", "status"}, {"status", "-config", "app.yml"}} {
		got := run(t, opts, nil, args...)
		if got.code != ExitError || !strings.Contains(got.stderr, errNoConnection.Error()) {
			t.Errorf("Run(%q) = %d %q, want the database from OpenDB used", args, got.code, got.stderr)
		}
	}
	if len(opened) != 2 {
		t.Fatalf("OpenDB opened %d databases, want 2", len(opened))
	}
	for _, db := range opened {
		checkClosed(t, db)
	}

	errorCases := []struct {
		args []string
		want string
	}{
		{args: []string{"status"}, want: `migrasql status: open the database: config is ""`},
		{args: []string{"-config", "none.yml", "status"}, want: "migrasql status: open the database: OpenDB returned no database"},
	}
	for _, tt := range errorCases {
		if got := run(t, opts, nil, tt.args...); got.code != ExitError || !strings.Contains(got.stderr, tt.want) {
			t.Errorf("Run(%q) = %d %q, want %q", tt.args, got.code, got.stderr, tt.want)
		}
	}

	appDB := unreachableDB(t)
	both := opts
	both.Migrator = &migrasql.Migrator{DB: appDB, Source: source}
	if got := run(t, both, nil, "-config", "app.yml", "status"); got.code != ExitError || len(opened) != 2 {
		t.Errorf("status with Migrator.DB and OpenDB = %d %q, opened %d, want Migrator.DB used", got.code, got.stderr, len(opened))
	}
	checkOpen(t, appDB)
}

// TestProgramFlags checks that the program's own flags work before and after
// the command, and are listed in help with their defaults, never with a value
// given on the command line, which can hold secrets.
func TestProgramFlags(t *testing.T) {
	const secret = "hunter2"
	var address string
	opts := Options{Flags: func(fs *flag.FlagSet) {
		fs.StringVar(&address, "database.address", "localhost:5432", "database `address`")
	}}
	const listed = "  -database.address address\n    \tdatabase address (default \"localhost:5432\")\n"

	got := run(t, opts, nil, "-database.address", "root:"+secret+"@db", "help", "up")
	if got.code != ExitOK || !strings.Contains(got.stdout, "Global flags, which may also come before the command:\n") || !strings.Contains(got.stdout, listed) || strings.Contains(got.stdout+got.stderr, secret) {
		t.Errorf("help up = %d, want the flag listed without the value given\nstdout: %s\nstderr: %s", got.code, got.stdout, got.stderr)
	}
	if got := run(t, opts, nil, "help"); !strings.Contains(got.stdout, listed) {
		t.Errorf("help doesn't list the program's flag\n%s", got.stdout)
	}

	for _, args := range [][]string{{"-database.address", "db:5432", "up"}, {"up", "-database.address", "db:5432"}} {
		got := run(t, opts, nil, args...)
		if got.code != ExitError || !strings.Contains(got.stderr, "no database URL") || address != "db:5432" {
			t.Errorf("Run(%q) = %d %q, address %q, want db:5432", args, got.code, got.stderr, address)
		}
	}
}
