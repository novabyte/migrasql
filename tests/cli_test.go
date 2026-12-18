// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/novabyte/migrasql/cli"
)

type cliResult struct {
	code           int
	stdout, stderr string
}

func runCLI(t *testing.T, databaseURL string, args ...string) cliResult {
	t.Helper()
	t.Setenv("DATABASE_URL", databaseURL)
	var stdout, stderr bytes.Buffer
	code := cli.Run(t.Context(), args, cli.Options{Stdout: &stdout, Stderr: &stderr})
	return cliResult{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

type cliStatus struct {
	ID         string `json:"id"`
	State      string `json:"state"`
	AppliedAt  string `json:"applied_at"`
	Checksum   string `json:"checksum"`
	Changed    bool   `json:"changed"`
	DurationMS int64  `json:"duration_ms"`
}

func statusRecords(t *testing.T, databaseURL, dir string) []cliStatus {
	t.Helper()
	got := runCLI(t, databaseURL, "-dir", dir, "status", "-json")
	if got.code != cli.ExitOK {
		t.Fatalf("status -json = %d: %s", got.code, got.stderr)
	}
	var statuses []cliStatus
	if err := json.Unmarshal([]byte(got.stdout), &statuses); err != nil {
		t.Fatalf("status -json output %q: %v", got.stdout, err)
	}
	return statuses
}

func statusJSON(t *testing.T, databaseURL, dir string) map[string]string {
	t.Helper()
	statuses := statusRecords(t, databaseURL, dir)
	out := make(map[string]string, len(statuses))
	for _, s := range statuses {
		out[s.ID] = s.State
	}
	return out
}

func TestIntegrationCLI(t *testing.T) {
	forEachEngine(t, func(t *testing.T, e engine) {
		db, databaseURL := e.open(t)
		entries, err := os.ReadDir(e.dir)
		if err != nil {
			t.Fatal(err)
		}
		n := len(entries)

		got := runCLI(t, databaseURL, "up", "-dir", e.dir, "-dry-run")
		if got.code != cli.ExitOK || !strings.Contains(got.stdout, "-- up 001_widgets.sql") || !strings.Contains(got.stdout, "CREATE TABLE widgets") {
			t.Fatalf("up -dry-run = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
		if _, err := db.Exec("SELECT id FROM widgets"); err == nil {
			t.Fatal("up -dry-run created widgets")
		}

		got = runCLI(t, databaseURL, "-dir", e.dir, "up", "-n", "1")
		if got.code != cli.ExitOK || !strings.Contains(got.stdout, "applying 001_widgets.sql ... done") {
			t.Fatalf("up -n 1 = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
		got = runCLI(t, databaseURL, "-dir", e.dir, "up")
		if got.code != cli.ExitOK || strings.Count(got.stdout, "done") != n-1 {
			t.Fatalf("up = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
		e.check(t, db)
		for _, s := range statusRecords(t, databaseURL, e.dir) {
			if s.State != "applied" || s.DurationMS < 1 {
				t.Errorf("status %s = %s with duration_ms %d, want applied with a duration", s.ID, s.State, s.DurationMS)
			}
		}
		got = runCLI(t, databaseURL, "-dir", e.dir, "status")
		if got.code != cli.ExitOK || !strings.Contains(got.stdout, "APPLIED AT") || !strings.Contains(got.stdout, "DURATION") || !strings.Contains(got.stdout, "applied, 0 pending, 0 missing") {
			t.Errorf("status = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}

		got = runCLI(t, databaseURL, "-dir", e.dir, "redo")
		if got.code != cli.ExitOK || !strings.Contains(got.stdout, "rolling back") || !strings.Contains(got.stdout, "applying") {
			t.Fatalf("redo = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}

		got = runCLI(t, databaseURL, "-dir", e.dir, "reset", "-yes")
		if got.code != cli.ExitOK || strings.Count(got.stdout, "rolling back") != n || strings.Count(got.stdout, "applying") != n {
			t.Fatalf("reset = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
		e.check(t, db)

		got = runCLI(t, databaseURL, "-dir", e.dir, "down")
		if got.code != cli.ExitOK || strings.Count(got.stdout, "rolling back") != 1 {
			t.Fatalf("down = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
		got = runCLI(t, databaseURL, "-dir", e.dir, "down", "-all")
		if got.code != cli.ExitOK || strings.Count(got.stdout, "rolling back") != n-1 {
			t.Fatalf("down -all = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
		got = runCLI(t, databaseURL, "-dir", e.dir, "down")
		if got.code != cli.ExitOK || !strings.Contains(got.stdout, "no applied migrations") {
			t.Fatalf("down with nothing applied = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}

		got = runCLI(t, databaseURL, "-dir", e.dir, "mark", "-to", "002_seed.sql")
		if got.code != cli.ExitOK || strings.Count(got.stdout, "marking applied") != 2 {
			t.Fatalf("mark -to = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
		for _, s := range statusRecords(t, databaseURL, e.dir) {
			if applied := s.ID == "001_widgets.sql" || s.ID == "002_seed.sql"; (s.State == "applied") != applied || s.DurationMS != 0 {
				t.Errorf("status after mark %s = %s with duration_ms %d, want applied = %t without a duration", s.ID, s.State, s.DurationMS, applied)
			}
		}
		got = runCLI(t, databaseURL, "-dir", e.dir, "unmark", "-all")
		if got.code != cli.ExitOK || strings.Count(got.stdout, "marking not applied") != 2 {
			t.Fatalf("unmark -all = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
		got = runCLI(t, databaseURL, "-dir", e.dir, "unmark")
		if got.code != cli.ExitOK || got.stdout != "no applied migrations to unmark\n" {
			t.Fatalf("unmark with nothing applied = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
	})
}

// TestIntegrationCLIRedoOutOfOrder checks that redo refuses, before rolling
// anything back, when applying the last migration again would first apply a
// pending migration which sorts before it, and that it can redo a migration
// which was applied out of order.
func TestIntegrationCLIRedoOutOfOrder(t *testing.T) {
	forEachEngine(t, func(t *testing.T, e engine) {
		_, databaseURL := e.open(t)
		dir := t.TempDir()
		write := func(id, table string) {
			t.Helper()
			source := "-- +migrate Up\nCREATE TABLE " + table + " (id INTEGER PRIMARY KEY);\n\n-- +migrate Down\nDROP TABLE " + table + ";\n"
			if err := os.WriteFile(filepath.Join(dir, id), []byte(source), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		write("001_a.sql", "redo_a")
		write("003_c.sql", "redo_c")
		if got := runCLI(t, databaseURL, "-dir", dir, "up"); got.code != cli.ExitOK {
			t.Fatalf("up = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
		write("002_b.sql", "redo_b")

		got := runCLI(t, databaseURL, "-dir", dir, "redo")
		if got.code != cli.ExitError || got.stdout != "" || !strings.Contains(got.stderr, `applying "003_c.sql" again would first apply "002_b.sql"; run up to apply pending migrations`) {
			t.Errorf("redo with a pending migration before the last = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
		if states := statusJSON(t, databaseURL, dir); states["003_c.sql"] != "applied" || states["002_b.sql"] != "pending" {
			t.Errorf("status after the refused redo = %v, want 003_c.sql still applied", states)
		}

		got = runCLI(t, databaseURL, "-dir", dir, "up")
		if got.code != cli.ExitError || !strings.Contains(got.stderr, `pending migration "002_b.sql" is out of order`) || !strings.Contains(got.stderr, "pass -allow-out-of-order to apply it") {
			t.Errorf("up with a migration out of order = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
		if got := runCLI(t, databaseURL, "-dir", dir, "-allow-out-of-order", "up"); got.code != cli.ExitOK {
			t.Fatalf("up -allow-out-of-order = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
		got = runCLI(t, databaseURL, "-dir", dir, "redo")
		if got.code != cli.ExitOK || !strings.Contains(got.stdout, "rolling back 002_b.sql") || !strings.Contains(got.stdout, "applying 002_b.sql") {
			t.Errorf("redo of a migration applied out of order = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
	})
}

// TestIntegrationCLIRejectChanged edits an applied migration and checks that
// -reject-changed turns the warning into a failure for up and status, and that
// unmark and mark still record the new checksum.
func TestIntegrationCLIRejectChanged(t *testing.T) {
	forEachEngine(t, func(t *testing.T, e engine) {
		_, databaseURL := e.open(t)
		dir := t.TempDir()
		file := filepath.Join(dir, "001_a.sql")
		write := func(columnType string) {
			t.Helper()
			source := "-- +migrate Up\nCREATE TABLE rc_t (id " + columnType + " PRIMARY KEY);\n\n-- +migrate Down\nDROP TABLE rc_t;\n"
			if err := os.WriteFile(file, []byte(source), 0o644); err != nil {
				t.Fatal(err)
			}
		}

		write("INTEGER")
		if got := runCLI(t, databaseURL, "-dir", dir, "up"); got.code != cli.ExitOK {
			t.Fatalf("up = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
		write("BIGINT")

		got := runCLI(t, databaseURL, "-dir", dir, "status")
		if got.code != cli.ExitOK || !strings.Contains(got.stdout, "applied (changed)") {
			t.Errorf("status = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
		got = runCLI(t, databaseURL, "-dir", dir, "status", "-reject-changed")
		if got.code != cli.ExitError || !strings.Contains(got.stdout, "applied (changed)") || !strings.Contains(got.stderr, `status: applied migration "001_a.sql" was changed after being applied; restore it`) {
			t.Errorf("status -reject-changed = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
		got = runCLI(t, databaseURL, "-reject-changed", "-dir", dir, "up")
		if got.code != cli.ExitError || !strings.Contains(got.stderr, `applied migration "001_a.sql" was changed`) || !strings.Contains(got.stderr, "pass -reject-changed=false to only warn") {
			t.Errorf("-reject-changed up = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
		got = runCLI(t, databaseURL, "-dir", dir, "up")
		if got.code != cli.ExitOK || !strings.Contains(got.stderr, "warning: 001_a.sql was changed") {
			t.Errorf("up = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}

		for _, command := range []string{"unmark", "mark", "status"} {
			if got := runCLI(t, databaseURL, "-reject-changed", "-dir", dir, command); got.code != cli.ExitOK {
				t.Fatalf("-reject-changed %s = %d\n%s\n%s", command, got.code, got.stdout, got.stderr)
			}
		}
	})
}

// jsonLines decodes output with one JSON object a line, as written by
// -log-format json.
func jsonLines(t *testing.T, output string) []map[string]any {
	t.Helper()
	var records []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(output), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("log line %q is not JSON: %v", line, err)
		}
		records = append(records, record)
	}
	return records
}

// TestIntegrationCLIProgress checks the progress output of -v and
// -log-format json, including that JSON logs leave stdout to the command.
func TestIntegrationCLIProgress(t *testing.T) {
	forEachEngine(t, func(t *testing.T, e engine) {
		_, databaseURL := e.open(t)
		dir := t.TempDir()
		source := "-- +migrate Up\nCREATE TABLE progress_t (id INTEGER PRIMARY KEY);\nINSERT INTO progress_t (id) VALUES (1);\n\n-- +migrate Down\nDROP TABLE progress_t;\n"
		if err := os.WriteFile(filepath.Join(dir, "001_a.sql"), []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
		locks := e.lock != nil

		got := runCLI(t, databaseURL, "-dir", dir, "up", "-v")
		for _, want := range []string{"applying 001_a.sql\n", "  statement 1 of 2 on line 2 (", "  statement 2 of 2 on line 3 (", "  done ("} {
			if got.code != cli.ExitOK || !strings.Contains(got.stdout, want) {
				t.Errorf("up -v = %d, want stdout to contain %q\n%s\n%s", got.code, want, got.stdout, got.stderr)
			}
		}
		if strings.Contains(got.stderr, "waiting for the migration lock") != locks || strings.Contains(got.stderr, "acquired the migration lock (") != locks {
			t.Errorf("up -v stderr = %q, want lock lines = %v", got.stderr, locks)
		}

		got = runCLI(t, databaseURL, "-dir", dir, "-log-format", "json", "down")
		if got.code != cli.ExitOK || got.stdout != "" {
			t.Fatalf("down -log-format json = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
		var msgs []string
		for _, record := range jsonLines(t, got.stderr) {
			msgs = append(msgs, record["msg"].(string))
			if record["level"] != "INFO" || record["migration"] != "001_a.sql" || record["direction"] != "down" {
				t.Errorf("down -log-format json record = %v, want an INFO record for 001_a.sql down", record)
			}
		}
		if want := []string{"migration started", "migration completed"}; !slices.Equal(msgs, want) {
			t.Errorf("down -log-format json messages = %q, want %q", msgs, want)
		}

		got = runCLI(t, databaseURL, "-dir", dir, "-log-format", "json", "-v", "up")
		if got.code != cli.ExitOK {
			t.Fatalf("up -log-format json -v = %d\n%s\n%s", got.code, got.stdout, got.stderr)
		}
		var statements, lockRecords int
		for _, record := range jsonLines(t, got.stderr) {
			switch record["msg"] {
			case "statement completed":
				statements++
				if record["level"] != "DEBUG" || record["sql"] == nil || record["line"] == nil {
					t.Errorf("statement record = %v, want DEBUG with sql and line", record)
				}
			case "waiting for the migration lock", "acquired the migration lock":
				lockRecords++
			}
		}
		if statements != 2 || (lockRecords == 2) != locks {
			t.Errorf("up -log-format json -v logged %d statements and %d lock records, want 2 and locks = %v\n%s", statements, lockRecords, locks, got.stderr)
		}

		got = runCLI(t, databaseURL, "-dir", dir, "-log-format", "json", "-v", "status", "-json")
		var statuses []cliStatus
		if err := json.Unmarshal([]byte(got.stdout), &statuses); got.code != cli.ExitOK || err != nil || len(statuses) != 1 {
			t.Errorf("status -json with JSON logs = %d, %v, want only the status on stdout\n%s", got.code, err, got.stdout)
		}

		got = runCLI(t, databaseURL, "-dir", dir, "-log-format", "json", "up", "-to", "999_missing.sql")
		records := jsonLines(t, got.stderr)
		if len(records) == 0 {
			t.Fatalf("failed up with JSON logs = %d, want an ERROR record\n%s", got.code, got.stderr)
		}
		if last := records[len(records)-1]; got.code != cli.ExitError || last["level"] != "ERROR" || last["msg"] != "command failed" || last["command"] != "up" || !strings.Contains(last["error"].(string), "999_missing.sql") {
			t.Errorf("failed up with JSON logs = %d, want an ERROR record\n%s", got.code, got.stderr)
		}
	})
}

// TestCLIMySQLDSN checks that the MySQL driver parses the data source name
// which the CLI makes from a mysql:// URL into the parts of the URL, each
// decoded once.
func TestCLIMySQLDSN(t *testing.T) {
	// key holds characters which a URL must escape. It is joined into the
	// URL so that the test does not hold a URL with credentials.
	const key, escapedKey = "k/e?y#5%:@", "k%2Fe%3Fy%235%25:%40"
	cases := []struct {
		name, url            string
		user, passwd, dbName string
		params               map[string]string
	}{
		{name: "escaped credentials", url: "mysql://us%40er:" + escapedKey + "@db:3306/app", user: "us@er", passwd: key, dbName: "app"},
		{name: "escaped percent in the database name", url: "mysql://u@db/my%2525db", user: "u", dbName: "my%25db"},
		{name: "percent in the database name", url: "mysql://u@db/50%25off", user: "u", dbName: "50%off"},
		{name: "space and slash in the database name", url: "mysql://u@db/my%20a%2Fb", user: "u", dbName: "my a/b"},
		{name: "slash and escapes in parameters", url: "mysql://u@db/app?time_zone=%27Europe/Paris%27&sql_mode=ANSI%2CTRADITIONAL", user: "u", dbName: "app", params: map[string]string{"time_zone": "'Europe/Paris'", "sql_mode": "ANSI,TRADITIONAL"}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			var dsn string
			open := func(_ context.Context, _, source string) (*sql.DB, error) {
				dsn = source
				return nil, errors.New("not opened")
			}
			var stderr bytes.Buffer
			code := cli.Run(t.Context(), []string{"-url", tt.url, "status"}, cli.Options{Open: open, Stdout: io.Discard, Stderr: &stderr})
			if code != cli.ExitError || dsn == "" {
				t.Fatalf("Run() = %d without opening the database\n%s", code, stderr.String())
			}
			cfg, err := mysql.ParseDSN(dsn)
			if err != nil {
				t.Fatalf("mysql.ParseDSN() error = %v", err)
			}
			if cfg.User != tt.user || cfg.Passwd != tt.passwd || cfg.DBName != tt.dbName {
				t.Errorf("mysql.ParseDSN() user, passwd, database = %q, %q, %q, want %q, %q, %q", cfg.User, cfg.Passwd, cfg.DBName, tt.user, tt.passwd, tt.dbName)
			}
			for name, want := range tt.params {
				if got := cfg.Params[name]; got != want {
					t.Errorf("mysql.ParseDSN() parameter %s = %q, want %q", name, got, want)
				}
			}
		})
	}
}
