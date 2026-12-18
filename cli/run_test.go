// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/novabyte/migrasql"
)

type result struct {
	code           int
	stdout, stderr string
}

// run runs the command line with the environment variables in env set, and
// DATABASE_URL empty unless env sets it.
func run(t *testing.T, opts Options, env map[string]string, args ...string) result {
	t.Helper()
	t.Setenv(defaultURLEnv, "")
	for key, value := range env {
		t.Setenv(key, value)
	}
	var stdout, stderr bytes.Buffer
	opts.Stdout, opts.Stderr = &stdout, &stderr
	code := Run(t.Context(), args, opts)
	return result{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// TestRun checks command lines end to end. No output may contain secret, as
// database URLs and data source names are never shown.
func TestRun(t *testing.T) {
	const secret = "hunter2"
	dir := t.TempDir()
	dsn := "root:" + secret + "@tcp(db/app"
	app := &migrasql.Migrator{DB: unreachableDB(t), Source: &migrasql.FSMigrationSource{FileSystem: embeddedFiles}, Table: "app_migrations"}
	allowing := &migrasql.Migrator{DB: app.DB, Source: app.Source, AllowMissing: true}
	opened := Options{Open: func(_ context.Context, driver, dsn string) (*sql.DB, error) {
		return nil, fmt.Errorf("opened %s %s", driver, dsn)
	}}
	fixedTime := Options{now: func() time.Time { return time.Date(2026, 3, 12, 11, 30, 45, 0, time.UTC) }}
	cases := []struct {
		name     string
		opts     Options
		args     []string
		wantCode int
		want     string // in stdout or stderr
	}{
		{name: "down -n 0", args: []string{"down", "-n", "0"}, wantCode: ExitUsage, want: "migrasql down: -n is 0, want 1 or more"},
		{name: "down -n 1", args: []string{"down", "-n", "1"}, wantCode: ExitError, want: "no database URL"},
		{name: "reset without -yes", args: []string{"reset"}, wantCode: ExitUsage, want: "migrasql reset: -yes is required to confirm rolling back every applied migration"},
		{name: "reset -yes", args: []string{"reset", "-yes"}, wantCode: ExitError, want: "no database URL"},
		{name: "flag after the name", opts: fixedTime, args: []string{"new", "add_users", "-dir", dir}, want: "created " + filepath.Join(dir, "20260312113045_add_users.sql")},
		{name: "name after --", opts: fixedTime, args: []string{"new", "-dir", dir, "--", "-add_tags"}, want: "created " + filepath.Join(dir, "20260312113045_add_tags.sql")},
		{name: "flag between names", args: []string{"new", "a", "-v", "b"}, wantCode: ExitUsage, want: "want one migration name, such as add_users"},
		{name: "name too long for an ID", opts: fixedTime, args: []string{"new", "-dir", dir, strings.Repeat("a", 180)}, wantCode: ExitUsage, want: "is 199 characters, the limit is 191"},
		{name: "unknown flag after the name", args: []string{"new", "a", "-x"}, wantCode: ExitUsage, want: "flag provided but not defined: -x"},
		{name: "library error", opts: Options{Migrator: app, Name: "app migrate"}, args: []string{"status"}, wantCode: ExitError, want: "app migrate status: test database has no connections"},
		{name: "library error in json", opts: Options{Migrator: app}, args: []string{"-log-format", "json", "status"}, wantCode: ExitError, want: `"error":"test database has no connections"`},
		{name: "embedded help shows template defaults", opts: Options{Migrator: allowing}, args: []string{"help", "up"}, want: "ignore applied migrations which are not in the source (default true)"},
		{name: "embedded help for -dir", opts: Options{Migrator: app}, args: []string{"help", "new"}, want: "directory which new writes migration files to"},
		{name: "embedded -dir", opts: Options{Migrator: app}, args: []string{"-dir", "x", "up", "-dry-run"}, wantCode: ExitUsage, want: "-dir is only used by new, the migrations are built into the program"},
		{name: "embedded -dir for validate", opts: Options{Migrator: app}, args: []string{"validate", "-dir", "x"}, wantCode: ExitUsage, want: "-dir is only used by new, the migrations are built into the program"},
		{name: "embedded validate", opts: Options{Migrator: app}, args: []string{"validate"}, want: "2 migrations are valid\n"},
		{name: "-driver with a sqlite url", opts: opened, args: []string{"-driver", "sqlite", "-url", "sqlite:" + filepath.Join(dir, "x.db"), "status"}, wantCode: ExitError, want: "open the database: opened sqlite " + filepath.Join(dir, "x.db")},
		{name: "mysql url with a bad port", args: []string{"-driver", "mysql", "-url", "mysql://root:" + secret + "@db:port/app", "up"}, wantCode: ExitError, want: "migrasql up: invalid MySQL URL, check its host, port and percent-escapes, and percent-encode / ? # % in the user name and password\n"},
		{name: "unparseable data source name", args: []string{"-driver", "mysql", "-url", dsn, "up"}, wantCode: ExitError, want: "open the database: sql: unknown driver"},
		{name: "unparseable data source name in json", args: []string{"-log-format", "json", "-driver", "mysql", "-url", dsn, "status"}, wantCode: ExitError, want: "open the database: sql: unknown driver"},
		{name: "data source name without a driver", args: []string{"-url", "host=db " + secret, "status"}, wantCode: ExitError, want: "cannot tell the database from the URL,"},
		{name: "help after -url", args: []string{"-url", "postgres://root:" + secret + "@db/app", "up", "-h"}, want: "Usage: migrasql up"},
		{name: "url as the command", args: []string{"postgres://root:" + secret + "@db/app", "up"}, wantCode: ExitUsage, want: "migrasql: unknown command (not shown, as it may hold secrets)"},
		{name: "url as help's command", args: []string{"help", "mysql://root:" + secret + "@db/app"}, wantCode: ExitUsage, want: "migrasql help: unknown command (not shown, as it may hold secrets)"},
		{name: "url as a flag value", args: []string{"-timeout", "postgres://root:" + secret + "@db/app", "up"}, wantCode: ExitUsage, want: "migrasql: invalid value (not shown, as it may hold secrets) for flag -timeout"},
		{name: "url after a boolean flag", args: []string{"status", "-json=postgres://root:" + secret + "@db/app"}, wantCode: ExitUsage, want: "migrasql status: invalid boolean value (not shown, as it may hold secrets) for -json"},
		{name: "path as an argument", args: []string{"up", "migrations/extra"}, wantCode: ExitUsage, want: `migrasql up: unexpected argument "migrations/extra"`},
		{name: "url as an argument", args: []string{"up", "postgres://root:" + secret + "@db/app"}, wantCode: ExitUsage, want: "migrasql up: unexpected argument (not shown, as it may hold secrets)"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got := run(t, tt.opts, nil, tt.args...)
			output := got.stdout + got.stderr
			if got.code != tt.wantCode || !strings.Contains(output, tt.want) || strings.Contains(output, secret) {
				t.Errorf("Run(%q) = %d, want %d with %q and without %q\nstdout: %s\nstderr: %s", tt.args, got.code, tt.wantCode, tt.want, secret, got.stdout, got.stderr)
			}
		})
	}
}

// TestErrorMessage checks the text of a failed command, which lacks the
// library's prefix and names flags rather than the Migrator settings.
func TestErrorMessage(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{name: "joined", err: errors.Join(errors.New("migrasql: up 001_a.sql: failed"), errors.New("migrasql: unlock: failed")), want: "up 001_a.sql: failed\nunlock: failed"},
		{name: "changed", err: fmt.Errorf("migrasql: applied migration %q was %w; restore it, or unset RejectChanged to only warn", "001_a.sql", migrasql.ErrChanged), want: `applied migration "001_a.sql" was changed after being applied; restore it, or pass -reject-changed=false to only warn`},
		{name: "missing", err: fmt.Errorf("migrasql: applied migration %q is %w; set AllowMissing to ignore it", "001_a.sql", migrasql.ErrMissing), want: `applied migration "001_a.sql" is not in the source; pass -allow-missing to ignore it`},
		{name: "missing rollback", err: fmt.Errorf("migrasql: applied migration %q is %w, so it can't be rolled back; restore its file or run the release which has it, or remove its record with Mark", "001_a.sql", migrasql.ErrMissing), want: `applied migration "001_a.sql" is not in the source, so it can't be rolled back; restore its file or run the release which has it, or remove its record with unmark -allow-missing`},
		{name: "out of order", err: fmt.Errorf("migrasql: pending migration %q is %w; set AllowOutOfOrder to apply it", "001_a.sql", migrasql.ErrOutOfOrder), want: `pending migration "001_a.sql" is out of order; pass -allow-out-of-order to apply it`},
		{name: "no down", err: fmt.Errorf("migrasql: migration %q has %w; set AllowNoDown to only remove it from the history table", "001_a.sql", migrasql.ErrNoDown), want: `migration "001_a.sql" has no Down statements; pass -allow-no-down to only remove it from the history table`},
		{name: "lock", err: errors.New(`migrasql: lock: cannot choose a lock for this database, version() is "Unknown 1.0"; use PostgresLock or MySQLLock, or no lock and one migrator at a time`), want: `lock: cannot choose a lock for this database, version() is "Unknown 1.0"; pass -lock postgres or -lock mysql, or -lock none and run one migrator at a time`},
		{name: "cockroachdb lock", err: errors.New(`migrasql: lock: cannot lock CockroachDB, it has no lock which lasts for a session; use no lock and one migrator at a time, or a LockFunc of your own`), want: `lock: cannot lock CockroachDB, it has no lock which lasts for a session; pass -lock none and run one migrator at a time`},
		{name: "not a refusal", err: errors.New("migrasql: exec: set AllowMissing"), want: "exec: set AllowMissing"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if got := errorMessage(tt.err); got != tt.want {
				t.Errorf("errorMessage() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestExitStatus(t *testing.T) {
	cases := []struct {
		name string
		code int
		sig  os.Signal
		want int
	}{
		{name: "failure without a signal", code: ExitError, want: ExitError},
		{name: "success after a signal", code: ExitOK, sig: os.Interrupt, want: ExitOK},
		{name: "interrupted", code: ExitError, sig: os.Interrupt, want: 130},
		{name: "terminated", code: ExitError, sig: syscall.SIGTERM, want: 143},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if got := exitStatus(tt.code, tt.sig); got != tt.want {
				t.Errorf("exitStatus(%d, %v) = %d, want %d", tt.code, tt.sig, got, tt.want)
			}
		})
	}
}

func TestNotifyContext(t *testing.T) {
	ctx, stop := notifyContext(t.Context())
	if sig := stop(); sig != nil || ctx.Err() == nil {
		t.Errorf("stop() = %v, context error %v, want no signal and the context canceled", sig, ctx.Err())
	}

	if runtime.GOOS == "windows" {
		t.Skip("a process cannot send itself SIGTERM on Windows")
	}
	ctx, stop = notifyContext(t.Context())
	process, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err := process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("SIGTERM did not cancel the context")
	}
	if sig := stop(); sig != syscall.SIGTERM {
		t.Errorf("stop() = %v, want SIGTERM", sig)
	}
}

// TestMainArgs checks that Main runs with Options.Args rather than the
// program's arguments. Main exits, so it runs in a child process, whose own
// arguments are not a valid command line.
func TestMainArgs(t *testing.T) {
	if os.Getenv("MIGRASQL_TEST_MAIN") == "1" {
		Main(Options{Name: "app migrate", Version: "v1.2.3", Args: []string{"version"}})
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestMainArgs$")
	cmd.Env = append(os.Environ(), "MIGRASQL_TEST_MAIN=1")
	out, err := cmd.Output()
	if err != nil || string(out) != "app migrate v1.2.3\n" {
		t.Errorf("Main() printed %q, error %v, want the version command run", out, err)
	}
}
