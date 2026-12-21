// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	unformatted = "-- +migrate Up\ncreate table t (id int primary key);\n-- +migrate Down\ndrop table t;\n"
	formatted   = "-- +migrate Up\nCREATE TABLE t (id int PRIMARY KEY);\n\n-- +migrate Down\nDROP TABLE t;\n"
)

func runCLI(t *testing.T, stdin string, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	var out, errOut bytes.Buffer
	status = run(args, strings.NewReader(stdin), &out, &errOut)
	return out.String(), errOut.String(), status
}

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestRunStdin(t *testing.T) {
	stdout, stderr, status := runCLI(t, unformatted)
	if status != 0 || stdout != formatted || stderr != "" {
		t.Errorf("run() = %d, stdout %q, stderr %q; want 0, %q, empty", status, stdout, stderr, formatted)
	}
}

func TestRunStdinError(t *testing.T) {
	stdout, stderr, status := runCLI(t, "select 'unclosed")
	if status != 1 || stdout != "" || !strings.HasPrefix(stderr, "<standard input>: parse: unclosed string") {
		t.Errorf("run() = %d, stdout %q, stderr %q; want 1, empty, a parse error", status, stdout, stderr)
	}
}

func TestRunList(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"001_ok.sql":          formatted,
		"002_bad.sql":         unformatted,
		"sub/003_bad.SQL":     unformatted,
		"README.md":           "not SQL; select",
		"sub/notes.txt":       "select",
		"sub/004_broken.sql~": "select '",
	})
	stdout, stderr, status := runCLI(t, "", "-l", dir)
	want := filepath.Join(dir, "002_bad.sql") + "\n" + filepath.Join(dir, "sub", "003_bad.SQL") + "\n"
	if status != 1 || stdout != want || stderr != "" {
		t.Errorf("run(-l) = %d, stdout %q, stderr %q; want 1, %q, empty", status, stdout, stderr, want)
	}

	stdout, _, status = runCLI(t, "", "-l", filepath.Join(dir, "001_ok.sql"))
	if status != 0 || stdout != "" {
		t.Errorf("run(-l formatted) = %d, stdout %q; want 0, empty", status, stdout)
	}
}

func TestRunWrite(t *testing.T) {
	dir := writeFiles(t, map[string]string{"001_bad.sql": unformatted, "002_ok.sql": formatted})
	ok := filepath.Join(dir, "002_ok.sql")
	before, err := os.Stat(ok)
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr, status := runCLI(t, "", "-w", dir)
	if status != 0 || stdout != "" || stderr != "" {
		t.Fatalf("run(-w) = %d, stdout %q, stderr %q; want 0, empty, empty", status, stdout, stderr)
	}
	path := filepath.Join(dir, "001_bad.sql")
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != formatted {
		t.Errorf("after run(-w) the file is %q, want %q", got, formatted)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o640 {
		t.Errorf("after run(-w) the file's mode is %v, want %v", info.Mode().Perm(), os.FileMode(0o640))
	}
	after, err := os.Stat(ok)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("run(-w) rewrote a file which was already formatted")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Errorf("after run(-w) the directory has %d entries, want 2 (no temporary files left)", len(entries))
	}
}

func TestRunDiff(t *testing.T) {
	dir := writeFiles(t, map[string]string{"001.sql": unformatted})
	path := filepath.Join(dir, "001.sql")
	stdout, stderr, status := runCLI(t, "", "-d", path)
	want := "diff " + path + ".orig " + path + "\n--- " + path + ".orig\n+++ " + path + "\n" +
		"@@ -1,4 +1,5 @@\n -- +migrate Up\n-create table t (id int primary key);\n+CREATE TABLE t (id int PRIMARY KEY);\n+\n -- +migrate Down\n-drop table t;\n+DROP TABLE t;\n"
	if status != 1 || stdout != want || stderr != "" {
		t.Errorf("run(-d) = %d, stdout\n%s\nstderr %q; want 1, stdout\n%s", status, stdout, stderr, want)
	}
	if got, _ := os.ReadFile(path); string(got) != unformatted {
		t.Errorf("run(-d) changed the file")
	}
}

func TestRunTokens(t *testing.T) {
	stdout, stderr, status := runCLI(t, "select a; -- c\n", "-tokens")
	want := "<standard input>:1:\tIdent\tnone\t0-6\t\"select\"\n" +
		"<standard input>:1:\tIdent\tspace\t7-8\t\"a\"\n" +
		"<standard input>:1:\t;\tnone\t8-9\t\";\"\n" +
		"<standard input>:1:\tComment\tspace\t10-14\t\"-- c\"\n"
	if status != 0 || stdout != want || stderr != "" {
		t.Errorf("run(-tokens) = %d, stdout\n%s\nstderr %q; want 0, stdout\n%s", status, stdout, stderr, want)
	}

	_, stderr, status = runCLI(t, "select 'a", "-tokens")
	if status != 1 || !strings.Contains(stderr, "unclosed string") {
		t.Errorf("run(-tokens) of a bad input = %d, stderr %q; want 1, a lexer error", status, stderr)
	}
}

func TestRunOptions(t *testing.T) {
	stdout, _, status := runCLI(t, "select a, b from t", "-width", "10", "-indent", "2")
	if want := "SELECT\n  a,\n  b\nFROM\n  t;\n"; status != 0 || stdout != want {
		t.Errorf("run(-width -indent) = %d, %q; want 0, %q", status, stdout, want)
	}
	stdout, _, status = runCLI(t, "select a, b from t", "-width", "10", "-tabs")
	if want := "SELECT\n\ta,\n\tb\nFROM\n\tt;\n"; status != 0 || stdout != want {
		t.Errorf("run(-tabs) = %d, %q; want 0, %q", status, stdout, want)
	}
	stdout, _, status = runCLI(t, "select a, b from t where x", "-width", "10", "-river")
	if want := "SELECT a,\n       b\n  FROM t\n WHERE x;\n"; status != 0 || stdout != want {
		t.Errorf("run(-river) = %d, %q; want 0, %q", status, stdout, want)
	}
}

func TestRunUsage(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"write without a path", []string{"-w"}, "-w needs a path"},
		{"tokens with list", []string{"-tokens", "-l", "x.sql"}, "-tokens can't be combined"},
		{"zero width", []string{"-width", "0"}, "-width must be at least 1"},
		{"zero indent", []string{"-indent", "0"}, "-indent must be at least 1"},
		{"unknown flag", []string{"-x"}, "flag provided but not defined"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, status := runCLI(t, "", tt.args...)
			if status != 2 || stdout != "" || !strings.Contains(stderr, tt.want) || !strings.Contains(stderr, "usage: migrasqlfmt") {
				t.Errorf("run(%q) = %d, stdout %q, stderr %q; want 2 and usage with %q", tt.args, status, stdout, stderr, tt.want)
			}
		})
	}
}

func TestRunHelp(t *testing.T) {
	stdout, stderr, status := runCLI(t, "", "-h")
	if status != 0 || stdout != "" || !strings.Contains(stderr, "usage: migrasqlfmt") || !strings.Contains(stderr, "-river") {
		t.Errorf("run(-h) = %d, stdout %q, stderr %q; want 0 and usage", status, stdout, stderr)
	}
}

func TestRunMissingPath(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.sql")
	_, stderr, status := runCLI(t, "", missing)
	if status != 1 || !strings.Contains(stderr, "missing.sql") {
		t.Errorf("run(missing) = %d, stderr %q; want 1 and the path", status, stderr)
	}
}

// TestRunContinues checks that an error in one file doesn't stop the others.
func TestRunContinues(t *testing.T) {
	dir := writeFiles(t, map[string]string{"001_broken.sql": "select '", "002_bad.sql": unformatted})
	stdout, stderr, status := runCLI(t, "", "-l", dir)
	if status != 1 || stdout != filepath.Join(dir, "002_bad.sql")+"\n" || !strings.Contains(stderr, "001_broken.sql: parse: unclosed string") {
		t.Errorf("run(-l) = %d, stdout %q, stderr %q; want 1, the unformatted file, and the parse error", status, stdout, stderr)
	}
}
