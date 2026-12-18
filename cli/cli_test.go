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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/novabyte/migrasql"
)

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
	if _, err := source.Load(t.Context()); err != nil {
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
