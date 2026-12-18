// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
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
		{name: "help names command help", args: []string{"help"}, wantCode: ExitOK, wantStdout: `Run "migrasql help <command>" for the flags of a command.`},
		{name: "help help", args: []string{"help", "help"}, wantCode: ExitOK, wantStdout: "Commands:"},
		{name: "help command", args: []string{"help", "down"}, wantCode: ExitOK, wantStdout: "roll back every applied migration"},
		{name: "help command flags first", args: []string{"help", "down"}, wantCode: ExitOK, wantStdout: "\n\nFlags:\n  -all\n"},
		{name: "help command global flags", args: []string{"help", "down"}, wantCode: ExitOK, wantStdout: "\nGlobal flags, which may also come before the command:\n  -allow-missing\n"},
		{name: "help command without flags", args: []string{"help", "redo"}, wantCode: ExitOK, wantStdout: "apply it again.\n\nGlobal flags, which may also come before the command:\n"},
		{name: "help mark", args: []string{"help", "mark"}, wantCode: ExitOK, wantStdout: "mark at most N migrations (default all pending)"},
		{name: "help unmark", args: []string{"help", "unmark"}, wantCode: ExitOK, wantStdout: "unmark every applied migration"},
		{name: "help table default", args: []string{"help", "up"}, wantCode: ExitOK, wantStdout: `history table name (default "migrasql_migrations")`},
		{name: "help unknown command", args: []string{"help", "sideways"}, wantCode: ExitUsage, wantStderr: `migrasql help: unknown command "sideways", run "migrasql help" for a list`},
		{name: "-h", args: []string{"-h"}, wantCode: ExitOK, wantStderr: "Commands:"},
		{name: "unknown flag", args: []string{"up", "-x"}, wantCode: ExitUsage, wantStderr: "migrasql up: flag provided but not defined: -x\nUsage: migrasql up"},
		{name: "unknown global flag", args: []string{"-x", "up"}, wantCode: ExitUsage, wantStderr: "migrasql: flag provided but not defined: -x\nUsage: migrasql [flags]"},
		{name: "invalid flag value", args: []string{"-timeout", "soon", "up"}, wantCode: ExitUsage, wantStderr: `migrasql: invalid value "soon" for flag -timeout`},
		{name: "extra argument", args: []string{"status", "now"}, wantCode: ExitUsage, wantStderr: `unexpected argument "now"`},
		{name: "negative n", args: []string{"up", "-n", "-1"}, wantCode: ExitUsage, wantStderr: "-n is -1"},
		{name: "all with n", args: []string{"down", "-all", "-n", "2"}, wantCode: ExitUsage, wantStderr: "-all cannot be combined"},
		{name: "invalid lock", args: []string{"-url", "postgres://h/db", "up", "-lock", "table"}, wantCode: ExitUsage, wantStderr: `-lock is "table"`},
		{name: "invalid log format", args: []string{"-url", "postgres://h/db", "up", "-log-format", "xml"}, wantCode: ExitUsage, wantStderr: `-log-format is "xml", want text or json`},
		{name: "help lists verbose and log format", args: []string{"help", "up"}, wantCode: ExitOK, wantStdout: "-log-format format"},
		{name: "no url", args: []string{"up"}, wantCode: ExitError, wantStderr: "no database URL, set DATABASE_URL"},
		{name: "empty url env", args: []string{"-url-env", "APP_DB", "up"}, wantCode: ExitError, wantStderr: "no database URL, set APP_DB"},
		{name: "new without name", args: []string{"new"}, wantCode: ExitUsage, wantStderr: "want one migration name, such as add_users"},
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

func TestPrintEventWarnings(t *testing.T) {
	cases := []struct {
		name  string
		event migrasql.Event
		want  string
	}{
		{name: "changed", event: migrasql.Event{Kind: migrasql.EventChanged, Migration: &migrasql.Migration{ID: "001_a.sql"}}, want: "warning: 001_a.sql was changed after being applied, its Up section no longer matches the recorded checksum\n"},
		{name: "missing", event: migrasql.Event{Kind: migrasql.EventMissing, Migration: &migrasql.Migration{ID: "009_newer.sql"}}, want: "warning: applied migration 009_newer.sql is not in the source; a newer release may have applied it, or its file was deleted or renamed\n"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			r := newRunner(Options{Stdout: &stdout, Stderr: &stderr})
			r.printEvent(tt.event)
			if stderr.String() != tt.want || stdout.Len() != 0 {
				t.Errorf("printEvent() wrote stdout %q, stderr %q, want stderr %q", stdout.String(), stderr.String(), tt.want)
			}
		})
	}
}
