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
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/novabyte/migrasql"
)

func TestResolveDatabase(t *testing.T) {
	cases := []struct {
		name       string
		url        string
		driver     string
		registered []string
		want       database
		wantErr    string
	}{
		{
			name:       "postgres prefers pgx",
			url:        "postgres://u:p@localhost:5432/app?sslmode=disable",
			registered: []string{"postgres", "pgx"},
			want:       database{engine: enginePostgres, driver: "pgx", dsn: "postgres://u:p@localhost:5432/app?sslmode=disable"},
		}, {
			name:       "postgresql scheme with lib/pq",
			url:        "postgresql://localhost/app",
			registered: []string{"postgres"},
			want:       database{engine: enginePostgres, driver: "postgres", dsn: "postgresql://localhost/app"},
		}, {
			name:       "mysql url converted",
			url:        "mysql://root:secret@db:3306/app?parseTime=true",
			registered: []string{"mysql"},
			want:       database{engine: engineMySQL, driver: "mysql", dsn: "root:secret@tcp(db:3306)/app?parseTime=true"},
		}, {
			name:       "sqlite path",
			url:        "sqlite:app.db",
			registered: []string{"sqlite"},
			want:       database{engine: engineSQLite, driver: "sqlite", dsn: "app.db"},
		}, {
			name:       "sqlite absolute path",
			url:        "sqlite:///var/lib/app.db",
			registered: []string{"sqlite3"},
			want:       database{engine: engineSQLite, driver: "sqlite3", dsn: "/var/lib/app.db"},
		}, {
			name:       "sqlite file uri kept",
			url:        "file:app.db?mode=memory",
			registered: []string{"sqlite"},
			want:       database{engine: engineSQLite, driver: "sqlite", dsn: "file:app.db?mode=memory"},
		}, {
			name:   "explicit driver passes the url unchanged",
			url:    "host=localhost dbname=app",
			driver: "pgx",
			want:   database{engine: enginePostgres, driver: "pgx", dsn: "host=localhost dbname=app"},
		}, {
			name:   "explicit driver with a known scheme",
			url:    "mysql://root@db/app",
			driver: "custom",
			want:   database{engine: engineMySQL, driver: "custom", dsn: "mysql://root@db/app"},
		}, {
			name:    "no url",
			wantErr: "no database URL",
		}, {
			name:    "unknown scheme",
			url:     "oracle://db/app",
			wantErr: `URL scheme "oracle"`,
		}, {
			name:       "driver not registered",
			url:        "postgres://localhost/app",
			registered: []string{"mysql"},
			wantErr:    "no postgres driver is registered",
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveDatabase(tt.url, tt.driver, tt.registered, true)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("resolveDatabase() = %+v, %v, want error containing %q", got, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveDatabase() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("resolveDatabase() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestResolveDatabaseUnregistered(t *testing.T) {
	got, err := resolveDatabase("postgres://localhost/app", "", nil, false)
	if err != nil {
		t.Fatalf("resolveDatabase() error = %v", err)
	}
	if got.driver != "pgx" {
		t.Errorf("resolveDatabase() driver = %q, want the first candidate", got.driver)
	}
}

func TestMySQLDSN(t *testing.T) {
	cases := []struct {
		name, url, want string
	}{
		{name: "full", url: "mysql://u:p@h:3306/db?tls=true", want: "u:p@tcp(h:3306)/db?tls=true"},
		{name: "no password", url: "mysql://u@h/db", want: "u@tcp(h)/db"},
		{name: "escaped password", url: "mysql://u:p%40ss@h/db", want: "u:p@ss@tcp(h)/db"},
		{name: "no host", url: "mysql:///db", want: "/db"},
		{name: "no user", url: "mysql://h/db", want: "tcp(h)/db"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got, err := mysqlDSN(tt.url)
			if err != nil {
				t.Fatalf("mysqlDSN() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("mysqlDSN() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLockFor(t *testing.T) {
	cases := []struct {
		name    string
		mode    string
		engine  engine
		wantNil bool
		wantErr bool
	}{
		{name: "auto postgres", mode: "auto", engine: enginePostgres},
		{name: "auto mysql", mode: "auto", engine: engineMySQL},
		{name: "auto sqlite", mode: "auto", engine: engineSQLite, wantNil: true},
		{name: "auto unknown", mode: "auto", engine: engineUnknown, wantNil: true},
		{name: "postgres", mode: "postgres", engine: engineUnknown},
		{name: "mysql", mode: "mysql", engine: engineUnknown},
		{name: "none", mode: "none", engine: enginePostgres, wantNil: true},
		{name: "invalid", mode: "table", engine: enginePostgres, wantErr: true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got, err := lockFor(tt.mode, tt.engine)
			if tt.wantErr {
				if err == nil {
					t.Fatal("lockFor() error = nil, want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("lockFor() error = %v", err)
			}
			if (got == nil) != tt.wantNil {
				t.Errorf("lockFor() nil = %t, want %t", got == nil, tt.wantNil)
			}
		})
	}
}

func TestRedactURL(t *testing.T) {
	if got := redactURL("postgres://u:secret@h/db"); strings.Contains(got, "secret") {
		t.Errorf("redactURL() = %q, want the password hidden", got)
	}
	if got, want := redactURL("sqlite:app.db"), "sqlite:app.db"; got != want {
		t.Errorf("redactURL() = %q, want %q", got, want)
	}
}

type result struct {
	code           int
	stdout, stderr string
}

func run(t *testing.T, opts Options, env map[string]string, args ...string) result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	opts.Stdout, opts.Stderr = &stdout, &stderr
	opts.Getenv = func(key string) string { return env[key] }
	code := Run(t.Context(), args, opts)
	return result{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

func TestUsage(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{name: "no command", wantCode: ExitUsage, wantStderr: "Usage: migrasql [flags] <command>"},
		{name: "unknown command", args: []string{"sideways"}, wantCode: ExitUsage, wantStderr: `unknown command "sideways"`},
		{name: "help", args: []string{"help"}, wantCode: ExitOK, wantStdout: "Show applied, pending and missing migrations"},
		{name: "help command", args: []string{"help", "down"}, wantCode: ExitOK, wantStdout: "roll back every applied migration"},
		{name: "help unknown command", args: []string{"help", "sideways"}, wantCode: ExitUsage, wantStderr: `unknown command "sideways"`},
		{name: "-h", args: []string{"-h"}, wantCode: ExitOK, wantStderr: "Commands:"},
		{name: "unknown flag", args: []string{"up", "-x"}, wantCode: ExitUsage, wantStderr: "flag provided but not defined: -x"},
		{name: "extra argument", args: []string{"status", "now"}, wantCode: ExitUsage, wantStderr: `unexpected argument "now"`},
		{name: "negative n", args: []string{"up", "-n", "-1"}, wantCode: ExitUsage, wantStderr: "-n is -1"},
		{name: "all with n", args: []string{"down", "-all", "-n", "2"}, wantCode: ExitUsage, wantStderr: "-all cannot be combined"},
		{name: "invalid lock", args: []string{"-url", "postgres://h/db", "up", "-lock", "table"}, wantCode: ExitUsage, wantStderr: `-lock is "table"`},
		{name: "invalid log format", args: []string{"-url", "postgres://h/db", "up", "-log-format", "xml"}, wantCode: ExitUsage, wantStderr: `-log-format is "xml", want text or json`},
		{name: "help lists verbose and log format", args: []string{"help", "up"}, wantCode: ExitOK, wantStdout: "-log-format format"},
		{name: "no url", args: []string{"up"}, wantCode: ExitError, wantStderr: "no database URL, set DATABASE_URL"},
		{name: "empty url env", args: []string{"-url-env", "APP_DB", "up"}, wantCode: ExitError, wantStderr: "$APP_DB is empty"},
		{name: "new without name", args: []string{"new"}, wantCode: ExitUsage, wantStderr: "want one NAME argument"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got := run(t, Options{}, nil, tt.args...)
			if got.code != tt.wantCode {
				t.Errorf("Run() = %d, want %d\nstdout: %s\nstderr: %s", got.code, tt.wantCode, got.stdout, got.stderr)
			}
			if !strings.Contains(got.stdout, tt.wantStdout) {
				t.Errorf("stdout = %q, want it to contain %q", got.stdout, tt.wantStdout)
			}
			if !strings.Contains(got.stderr, tt.wantStderr) {
				t.Errorf("stderr = %q, want it to contain %q", got.stderr, tt.wantStderr)
			}
		})
	}
}

func TestVersion(t *testing.T) {
	got := run(t, Options{Name: "migrate", Version: "v1.2.3"}, nil, "version")
	if got.code != ExitOK || got.stdout != "migrate v1.2.3\n" {
		t.Errorf("version = %d %q, want migrate v1.2.3", got.code, got.stdout)
	}
}

func TestNew(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "migrations")
	now := func() time.Time { return time.Date(2026, 3, 12, 12, 30, 45, 0, time.FixedZone("", 3600)) }
	opts := Options{now: now}

	got := run(t, opts, nil, "new", "-dir", dir, "Add Users table!")
	if got.code != ExitOK {
		t.Fatalf("new = %d, stderr %q", got.code, got.stderr)
	}
	path := filepath.Join(dir, "20260312113045_add_users_table.sql")
	if !strings.Contains(got.stdout, path) {
		t.Errorf("stdout = %q, want it to name %s", got.stdout, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != migrationTemplate {
		t.Errorf("file = %q, want the template", data)
	}
	source := &migrasql.DirMigrationSource{Dir: dir}
	if _, err := source.GetMigrations(); err != nil {
		t.Errorf("new migration does not parse: %v", err)
	}

	got = run(t, opts, nil, "-dir", dir, "new", "add_users_table")
	if got.code != ExitError || !strings.Contains(got.stderr, "exists") {
		t.Errorf("new over an existing file = %d %q, want an error", got.code, got.stderr)
	}
	got = run(t, opts, nil, "-dir", dir, "new", "!!!")
	if got.code != ExitUsage {
		t.Errorf("new with no letters = %d, want usage error", got.code)
	}
}

func TestValidate(t *testing.T) {
	files := fstest.MapFS{
		"001_index.sql":  {Data: []byte("-- +migrate Up\nCREATE INDEX CONCURRENTLY i ON t (a);\n-- +migrate Down\nDROP INDEX CONCURRENTLY i;\n")},
		"002_index.sql":  {Data: []byte("-- +migrate Up notransaction\nCREATE UNIQUE INDEX CONCURRENTLY j ON t (a);\n-- +migrate Down\nDROP INDEX j;\n")},
		"003_vacuum.sql": {Data: []byte("-- +migrate Up\nvacuum analyze t;\n")},
	}
	source := &migrasql.FSMigrationSource{FileSystem: files}

	cases := []struct {
		name         string
		env          map[string]string
		args         []string
		wantWarnings int
	}{
		{name: "no database url checks postgres", wantWarnings: 3},
		{name: "postgres url", env: map[string]string{"DATABASE_URL": "postgres://h/db"}, wantWarnings: 3},
		{name: "mysql url skips postgres checks", env: map[string]string{"DATABASE_URL": "mysql://h/db"}},
		{name: "sqlite driver skips postgres checks", args: []string{"-driver", "sqlite"}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got := run(t, Options{Source: source}, tt.env, append(tt.args, "validate")...)
			if got.code != ExitOK {
				t.Fatalf("validate = %d, stderr %q", got.code, got.stderr)
			}
			if n := strings.Count(got.stderr, "warning:"); n != tt.wantWarnings {
				t.Errorf("validate printed %d warnings, want %d:\n%s", n, tt.wantWarnings, got.stderr)
			}
			if !strings.HasPrefix(got.stdout, "3 migrations are valid") {
				t.Errorf("stdout = %q, want the count", got.stdout)
			}
		})
	}

	broken := &migrasql.FSMigrationSource{FileSystem: fstest.MapFS{"001_x.sql": {Data: []byte("CREATE TABLE t (id int);")}}}
	got := run(t, Options{Source: broken}, nil, "validate")
	if got.code != ExitError || !strings.Contains(got.stderr, "001_x.sql") {
		t.Errorf("validate of an invalid migration = %d %q, want an error naming it", got.code, got.stderr)
	}
}
