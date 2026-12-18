// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package migrasql

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

var testNow = time.Date(2026, 3, 12, 12, 0, 0, 0, time.UTC)

func testSession(t *testing.T, applied ...string) *session {
	t.Helper()
	migrations := []*Migration{
		{ID: "0003_c", UpStatements: []string{"CREATE TABLE c (id int)"}, DownStatements: []string{"DROP TABLE c"}},
		{ID: "0001_a", UpStatements: []string{"CREATE TABLE a (id int)"}, DownStatements: []string{"DROP TABLE a"}},
		{ID: "0002_b", UpStatements: []string{"CREATE TABLE b (id int)"}, DownStatements: []string{"DROP TABLE b"}},
	}
	if err := sortMigrations(migrations); err != nil {
		t.Fatalf("sortMigrations() error = %v", err)
	}
	s := &session{migrations: migrations, applied: make(map[string]appliedRecord)}
	for i, id := range applied {
		s.applied[id] = appliedRecord{at: testNow.Add(time.Duration(i) * time.Minute)}
	}
	return s
}

func TestMigratorPlan(t *testing.T) {
	cases := []struct {
		name            string
		applied         []string
		allowOutOfOrder bool
		allowMissing    bool
		allowNoDown     bool
		rejectChanged   bool
		withoutDown     string
		changed         []string
		mark            bool
		direction       MigrationDirection
		opts            ExecOptions
		wantIDs         []string
		wantErr         string
		wantIs          error
	}{
		{
			name:      "up from empty",
			direction: Up,
			wantIDs:   []string{"0001_a", "0002_b", "0003_c"},
		}, {
			name:      "up from partly applied",
			applied:   []string{"0001_a"},
			direction: Up,
			wantIDs:   []string{"0002_b", "0003_c"},
		}, {
			name:      "up with nothing pending",
			applied:   []string{"0001_a", "0002_b", "0003_c"},
			direction: Up,
		}, {
			name:      "up with max",
			direction: Up,
			opts:      ExecOptions{Max: 2},
			wantIDs:   []string{"0001_a", "0002_b"},
		}, {
			name:      "up with target",
			direction: Up,
			opts:      ExecOptions{Target: "0002_b"},
			wantIDs:   []string{"0001_a", "0002_b"},
		}, {
			name:      "up with target and max",
			direction: Up,
			opts:      ExecOptions{Target: "0002_b", Max: 1},
			wantIDs:   []string{"0001_a"},
		}, {
			name:      "up with target already applied",
			applied:   []string{"0001_a", "0002_b"},
			direction: Up,
			opts:      ExecOptions{Target: "0001_a"},
		}, {
			name:      "up with unknown target",
			direction: Up,
			opts:      ExecOptions{Target: "0009_z"},
			wantErr:   `target migration "0009_z" is not in the source`,
		}, {
			name:      "up out of order",
			applied:   []string{"0001_a", "0003_c"},
			direction: Up,
			wantErr:   `pending migration "0002_b" is out of order, it sorts before applied migration "0003_c"; set AllowOutOfOrder`,
			wantIs:    ErrOutOfOrder,
		}, {
			name:      "up out of order with max",
			applied:   []string{"0001_a", "0003_c"},
			direction: Up,
			opts:      ExecOptions{Max: 1},
			wantErr:   `pending migration "0002_b" is out of order, it sorts before applied migration "0003_c"; set AllowOutOfOrder`,
			wantIs:    ErrOutOfOrder,
		}, {
			name:      "up out of order outside the target",
			applied:   []string{"0001_a", "0003_c"},
			direction: Up,
			opts:      ExecOptions{Target: "0001_a"},
		}, {
			name:            "up out of order allowed",
			applied:         []string{"0001_a", "0003_c"},
			allowOutOfOrder: true,
			direction:       Up,
			wantIDs:         []string{"0002_b"},
		}, {
			name:      "up with missing migration",
			applied:   []string{"0000_gone", "0001_a"},
			direction: Up,
			wantErr:   `applied migration "0000_gone" is not in the source; set AllowMissing`,
			wantIs:    ErrMissing,
		}, {
			name:         "up with missing migration allowed",
			applied:      []string{"0000_gone", "0001_a"},
			allowMissing: true,
			direction:    Up,
			wantIDs:      []string{"0002_b", "0003_c"},
		}, {
			name:         "missing migration does not make pending ones out of order",
			applied:      []string{"0001_a", "0009_gone"},
			allowMissing: true,
			direction:    Up,
			wantIDs:      []string{"0002_b", "0003_c"},
		}, {
			name:      "up with all",
			applied:   []string{"0001_a"},
			direction: Up,
			opts:      ExecOptions{All: true},
			wantIDs:   []string{"0002_b", "0003_c"},
		}, {
			name:      "down by default rolls back the last applied",
			applied:   []string{"0001_a", "0002_b", "0003_c"},
			direction: Down,
			wantIDs:   []string{"0003_c"},
		}, {
			name:      "down everything",
			applied:   []string{"0001_a", "0002_b", "0003_c"},
			direction: Down,
			opts:      ExecOptions{All: true},
			wantIDs:   []string{"0003_c", "0002_b", "0001_a"},
		}, {
			name:      "all with max",
			applied:   []string{"0001_a", "0002_b"},
			direction: Down,
			opts:      ExecOptions{All: true, Max: 1},
			wantErr:   "All cannot be combined with Max or Target",
		}, {
			name:      "all with target",
			applied:   []string{"0001_a", "0002_b"},
			direction: Up,
			opts:      ExecOptions{All: true, Target: "0002_b"},
			wantErr:   "All cannot be combined with Max or Target",
		}, {
			name:      "down in the order applied",
			applied:   []string{"0001_a", "0003_c", "0002_b"},
			direction: Down,
			opts:      ExecOptions{Max: 1},
			wantIDs:   []string{"0002_b"},
		}, {
			name:      "down leaves a pending migration between applied ones",
			applied:   []string{"0001_a", "0003_c"},
			direction: Down,
			opts:      ExecOptions{Max: 1},
			wantIDs:   []string{"0003_c"},
		}, {
			name:      "down everything with a pending migration between applied ones",
			applied:   []string{"0001_a", "0003_c"},
			direction: Down,
			opts:      ExecOptions{All: true},
			wantIDs:   []string{"0003_c", "0001_a"},
		}, {
			name:      "down to a target before a pending migration",
			applied:   []string{"0001_a", "0003_c"},
			direction: Down,
			opts:      ExecOptions{Target: "0001_a"},
			wantIDs:   []string{"0003_c"},
		}, {
			name:      "down from empty",
			direction: Down,
		}, {
			name:      "down with max",
			applied:   []string{"0001_a", "0002_b", "0003_c"},
			direction: Down,
			opts:      ExecOptions{Max: 1},
			wantIDs:   []string{"0003_c"},
		}, {
			name:      "down with target",
			applied:   []string{"0001_a", "0002_b", "0003_c"},
			direction: Down,
			opts:      ExecOptions{Target: "0001_a"},
			wantIDs:   []string{"0003_c", "0002_b"},
		}, {
			name:      "down with target and max",
			applied:   []string{"0001_a", "0002_b", "0003_c"},
			direction: Down,
			opts:      ExecOptions{Target: "0001_a", Max: 1},
			wantIDs:   []string{"0003_c"},
		}, {
			name:      "down with target already the last applied",
			applied:   []string{"0001_a", "0002_b"},
			direction: Down,
			opts:      ExecOptions{Target: "0002_b"},
		}, {
			name:      "down with target already the last applied and max",
			applied:   []string{"0001_a", "0002_b"},
			direction: Down,
			opts:      ExecOptions{Target: "0002_b", Max: 1},
		}, {
			name:      "down with target not applied",
			applied:   []string{"0001_a"},
			direction: Down,
			opts:      ExecOptions{Target: "0002_b"},
			wantErr:   `target migration "0002_b" is not applied`,
		}, {
			name:         "down with missing target",
			applied:      []string{"0001_a", "0009_gone", "0002_b"},
			allowMissing: true,
			direction:    Down,
			opts:         ExecOptions{Target: "0009_gone"},
			wantIDs:      []string{"0002_b"},
		}, {
			name:         "down through missing migration",
			applied:      []string{"0001_a", "0009_gone"},
			allowMissing: true,
			direction:    Down,
			wantErr:      `applied migration "0009_gone" is not in the source, so it can't be rolled back; restore its file or run the release which has it, or remove its record with Mark`,
			wantIs:       ErrMissing,
		}, {
			name:         "mark down removes a missing migration",
			applied:      []string{"0001_a", "0009_gone"},
			allowMissing: true,
			mark:         true,
			direction:    Down,
			wantIDs:      []string{"0009_gone"},
		}, {
			name:         "mark down all with a missing migration",
			applied:      []string{"0001_a", "0009_gone"},
			allowMissing: true,
			mark:         true,
			direction:    Down,
			opts:         ExecOptions{All: true},
			wantIDs:      []string{"0009_gone", "0001_a"},
		}, {
			name:      "mark down missing migration without allow missing",
			applied:   []string{"0001_a", "0009_gone"},
			mark:      true,
			direction: Down,
			wantErr:   `applied migration "0009_gone" is not in the source; set AllowMissing`,
			wantIs:    ErrMissing,
		}, {
			name:         "mark down missing migration with an invalid ID",
			applied:      []string{"0001_a", "0009_it's"},
			allowMissing: true,
			mark:         true,
			direction:    Down,
			wantErr:      `migration ID "0009_it's" contains '\''`,
		}, {
			name:         "down stops before missing migration",
			applied:      []string{"0000_gone", "0001_a"},
			allowMissing: true,
			direction:    Down,
			opts:         ExecOptions{Max: 1},
			wantIDs:      []string{"0001_a"},
		}, {
			name:        "down without down statements",
			applied:     []string{"0001_a", "0002_b"},
			withoutDown: "0002_b",
			direction:   Down,
			wantErr:     `migration "0002_b" has no Down statements; set AllowNoDown`,
			wantIs:      ErrNoDown,
		}, {
			name:        "down without down statements allowed",
			applied:     []string{"0001_a", "0002_b"},
			withoutDown: "0002_b",
			allowNoDown: true,
			direction:   Down,
			opts:        ExecOptions{All: true},
			wantIDs:     []string{"0002_b", "0001_a"},
		}, {
			name:        "down stops before migration without down statements",
			applied:     []string{"0001_a", "0002_b"},
			withoutDown: "0001_a",
			direction:   Down,
			opts:        ExecOptions{Max: 1},
			wantIDs:     []string{"0002_b"},
		}, {
			name:        "mark down without down statements",
			applied:     []string{"0001_a", "0002_b"},
			withoutDown: "0002_b",
			mark:        true,
			direction:   Down,
			opts:        ExecOptions{All: true},
			wantIDs:     []string{"0002_b", "0001_a"},
		}, {
			name:      "changed migration only warns by default",
			applied:   []string{"0001_a"},
			changed:   []string{"0001_a"},
			direction: Up,
			wantIDs:   []string{"0002_b", "0003_c"},
		}, {
			name:          "unchanged migrations with reject changed",
			applied:       []string{"0001_a"},
			rejectChanged: true,
			direction:     Up,
			wantIDs:       []string{"0002_b", "0003_c"},
		}, {
			name:          "up with changed migration rejected",
			applied:       []string{"0001_a"},
			changed:       []string{"0001_a"},
			rejectChanged: true,
			direction:     Up,
			wantErr:       `applied migration "0001_a" was changed after being applied, its Up section`,
			wantIs:        ErrChanged,
		}, {
			name:          "up with nothing pending and changed migration rejected",
			applied:       []string{"0001_a", "0002_b", "0003_c"},
			changed:       []string{"0003_c"},
			rejectChanged: true,
			direction:     Up,
			wantErr:       `applied migration "0003_c" was changed`,
			wantIs:        ErrChanged,
		}, {
			name:          "down with changed migration rejected",
			applied:       []string{"0001_a", "0002_b"},
			changed:       []string{"0001_a"},
			rejectChanged: true,
			direction:     Down,
			opts:          ExecOptions{Max: 1},
			wantErr:       `applied migration "0001_a" was changed`,
			wantIs:        ErrChanged,
		}, {
			name:          "several changed migrations rejected",
			applied:       []string{"0001_a", "0002_b"},
			changed:       []string{"0002_b", "0001_a"},
			rejectChanged: true,
			direction:     Up,
			wantErr:       `applied migrations "0001_a", "0002_b" were changed after being applied, their Up sections`,
			wantIs:        ErrChanged,
		}, {
			name:          "mark ignores reject changed",
			applied:       []string{"0001_a", "0002_b"},
			changed:       []string{"0002_b"},
			rejectChanged: true,
			mark:          true,
			direction:     Down,
			opts:          ExecOptions{Max: 1},
			wantIDs:       []string{"0002_b"},
		}, {
			name:      "negative max",
			direction: Up,
			opts:      ExecOptions{Max: -1},
			wantErr:   "Max is -1",
		}, {
			name:      "unknown direction",
			direction: MigrationDirection(7),
			wantErr:   "unknown direction 7",
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			migrator := &Migrator{AllowOutOfOrder: tt.allowOutOfOrder, AllowMissing: tt.allowMissing, AllowNoDown: tt.allowNoDown, RejectChanged: tt.rejectChanged}
			s := testSession(t, tt.applied...)
			for _, migration := range s.migrations {
				if migration.ID == tt.withoutDown {
					migration.DownStatements = nil
				}
			}
			for _, id := range tt.changed {
				record := s.applied[id]
				record.checksum = (&Migration{UpStatements: []string{"SELECT 'before the edit'"}}).Checksum()
				s.applied[id] = record
			}
			got, err := migrator.plan(s, tt.direction, tt.opts, tt.mark)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("plan() = %q, want error", migrationIDs(got))
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("plan() error = %q, want it to contain %q", err, tt.wantErr)
				}
				for _, sentinel := range []error{ErrChanged, ErrMissing, ErrOutOfOrder, ErrNoDown} {
					if errors.Is(err, sentinel) != (sentinel == tt.wantIs) {
						t.Errorf("errors.Is(%q, %q) = %t, want %t", err, sentinel, errors.Is(err, sentinel), sentinel == tt.wantIs)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("plan() error = %v", err)
			}
			if ids := migrationIDs(got); !slices.Equal(ids, tt.wantIDs) {
				t.Errorf("plan() = %q, want %q", ids, tt.wantIDs)
			}
		})
	}
}

func TestSessionStatuses(t *testing.T) {
	s := testSession(t, "0000_gone", "0001_a", "0002_b")
	s.applied["0000_gone"] = appliedRecord{at: testNow, checksum: "gone", duration: time.Second}
	s.applied["0001_a"] = appliedRecord{at: testNow.Add(time.Minute), checksum: s.migrations[0].Checksum(), duration: 3 * time.Millisecond}
	s.applied["0002_b"] = appliedRecord{at: testNow.Add(2 * time.Minute), checksum: s.migrations[0].Checksum()}
	got := s.statuses()
	want := []MigrationStatus{
		{ID: "0000_gone", State: Missing, AppliedAt: testNow, Checksum: "gone", Duration: time.Second},
		{ID: "0001_a", State: Applied, AppliedAt: testNow.Add(time.Minute), Checksum: s.migrations[0].Checksum(), Duration: 3 * time.Millisecond},
		{ID: "0002_b", State: Applied, AppliedAt: testNow.Add(2 * time.Minute), Checksum: s.migrations[0].Checksum(), Changed: true},
		{ID: "0003_c", State: Pending},
	}
	if len(got) != len(want) {
		t.Fatalf("statuses() returned %d entries, want %d", len(got), len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.ID != w.ID || g.State != w.State || !g.AppliedAt.Equal(w.AppliedAt) || g.Checksum != w.Checksum || g.Changed != w.Changed || g.Duration != w.Duration {
			t.Errorf("statuses()[%d] = {%s %s %v %q %t %v}, want {%s %s %v %q %t %v}", i, g.ID, g.State, g.AppliedAt, g.Checksum, g.Changed, g.Duration, w.ID, w.State, w.AppliedAt, w.Checksum, w.Changed, w.Duration)
		}
		if (g.Migration == nil) != (w.State == Missing) {
			t.Errorf("statuses()[%d].Migration = %v, want nil only when missing", i, g.Migration)
		}
	}
}

func TestMigrationChecksum(t *testing.T) {
	// Applied migrations keep the checksum they were recorded with, so a
	// change to how it is computed would report every one of them as changed.
	const fixed = "aeca488a5d2f08aaf6b7ba5c53bba80641becb4f7f71cf878bb2a58b704649c3"
	if got := (&Migration{UpStatements: []string{"CREATE TABLE a (id int)", "INSERT INTO a VALUES ('x;y')"}}).Checksum(); got != fixed {
		t.Errorf("Checksum() = %s, want %s", got, fixed)
	}

	cases := []struct {
		name string
		a, b []string
		want bool
	}{
		{name: "same statements", a: []string{"SELECT 1", "SELECT 2"}, b: []string{"SELECT 1", "SELECT 2"}, want: true},
		{name: "different statement", a: []string{"SELECT 1"}, b: []string{"SELECT 2"}},
		{name: "statements joined differently", a: []string{"SELECT 1", "SELECT 2"}, b: []string{"SELECT 1SELECT 2"}},
		{name: "empty and nil", a: nil, b: []string{}, want: true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			a, b := (&Migration{UpStatements: tt.a}).Checksum(), (&Migration{UpStatements: tt.b}).Checksum()
			if (a == b) != tt.want {
				t.Errorf("Checksum() equal = %t, want %t", a == b, tt.want)
			}
		})
	}
	down := &Migration{UpStatements: []string{"SELECT 1"}, DownStatements: []string{"SELECT 2"}}
	if down.Checksum() != (&Migration{UpStatements: []string{"SELECT 1"}}).Checksum() {
		t.Error("Checksum() depends on DownStatements, want only UpStatements")
	}

	// A migration read from a file hashes the text of its Up section, here
	// "CREATE TABLE a (id int);\nINSERT INTO a VALUES ('x;y');".
	const fixedFile = "e82bf60e19c8d3f2f1d5498c64b8567a4046d6e216e887c3d7aee50cdcccb726"
	const base = "CREATE TABLE a (id int);\nINSERT INTO a VALUES ('x;y');\n"
	files := []struct {
		name  string
		input string
		same  bool
	}{
		{name: "file", input: "-- +migrate Up\n" + base, same: true},
		{name: "CRLF line endings", input: "-- +migrate Up\r\nCREATE TABLE a (id int);\r\nINSERT INTO a VALUES ('x;y');\r\n", same: true},
		{name: "CR line endings", input: "-- +migrate Up\rCREATE TABLE a (id int);\rINSERT INTO a VALUES ('x;y');\r", same: true},
		{name: "spaces and tabs at line ends", input: "-- +migrate Up \t\nCREATE TABLE a (id int); \nINSERT INTO a VALUES ('x;y');\t\n", same: true},
		{name: "blank lines around the section", input: "-- +migrate Up\n\n\n" + base + "\n\n", same: true},
		{name: "Down section added", input: "-- +migrate Up\n" + base + "\n-- +migrate Down\nDROP TABLE a;\n", same: true},
		{name: "Down section first", input: "-- +migrate Down\nDROP TABLE a;\n\n-- +migrate Up\n" + base, same: true},
		{name: "comments before the directive and its option", input: "-- Creates a.\n-- +migrate Up notransaction\n" + base, same: true},
		{name: "block comment directive", input: "/* +migrate Up */\n" + base, same: true},
		{name: "byte order mark", input: "\ufeff-- +migrate Up\n" + base, same: true},
		{name: "comment added", input: "-- +migrate Up\n-- Create a.\n" + base},
		{name: "comment at a line end", input: "-- +migrate Up\nCREATE TABLE a (id int); -- a\nINSERT INTO a VALUES ('x;y');\n"},
		{name: "indented", input: "-- +migrate Up\n\tCREATE TABLE a (id int);\nINSERT INTO a VALUES ('x;y');\n"},
		{name: "whitespace inside a line", input: "-- +migrate Up\nCREATE  TABLE a (id int);\nINSERT INTO a VALUES ('x;y');\n"},
		{name: "lines joined", input: "-- +migrate Up\nCREATE TABLE a (id int); INSERT INTO a VALUES ('x;y');\n"},
		{name: "whitespace inside a string", input: "-- +migrate Up\nCREATE TABLE a (id int);\nINSERT INTO a VALUES ('x; y');\n"},
	}
	for _, tt := range files {
		t.Run(tt.name, func(t *testing.T) {
			migration, err := parseMigration("001_a.sql", tt.input)
			if err != nil {
				t.Fatalf("parseMigration() error = %v", err)
			}
			if got := migration.Checksum(); (got == fixedFile) != tt.same {
				t.Errorf("Checksum() of %q = %s, want it the same as %s = %t", tt.input, got, fixedFile, tt.same)
			}
		})
	}
}

func TestAppliedRecordChanged(t *testing.T) {
	migration := &Migration{UpStatements: []string{"SELECT 1"}}
	other := (&Migration{UpStatements: []string{"SELECT 2"}}).Checksum()
	cases := []struct {
		name     string
		checksum string
		want     bool
	}{
		{name: "same checksum", checksum: migration.Checksum()},
		{name: "different checksum", checksum: other, want: true},
		{name: "no checksum", checksum: ""},
		{name: "another format", checksum: "sha512:" + other},
		{name: "upper case hex", checksum: strings.ToUpper(other)},
		{name: "too short", checksum: other[:63]},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if got := (appliedRecord{checksum: tt.checksum}).changed(migration); got != tt.want {
				t.Errorf("changed() = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestCheckName(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "default", input: DefaultTable},
		{name: "leading underscore", input: "_history"},
		{name: "digits after the start", input: "history2"},
		{name: "longest", input: strings.Repeat("a", maxNameLength)},
		{name: "empty", input: "", wantErr: true},
		{name: "too long", input: strings.Repeat("a", maxNameLength+1), wantErr: true},
		{name: "leading digit", input: "2history", wantErr: true},
		{name: "uppercase", input: "History", wantErr: true},
		{name: "dot", input: "app.history", wantErr: true},
		{name: "quote", input: `history"`, wantErr: true},
		{name: "non-ascii", input: "histöry", wantErr: true},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			err := checkName("Table", tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("checkName(%q) = nil, want error", tt.input)
				}
				if !strings.Contains(err.Error(), "migrasql: Table") {
					t.Errorf("checkName(%q) error = %q, want it to name the field", tt.input, err)
				}
				return
			}
			if err != nil {
				t.Errorf("checkName(%q) error = %v", tt.input, err)
			}
		})
	}
}

func TestFormatAppliedAt(t *testing.T) {
	cases := []struct {
		name string
		in   time.Time
		want string
	}{
		{name: "utc", in: time.Date(2026, 3, 12, 12, 0, 0, 123456789, time.UTC), want: "2026-03-12T12:00:00.123456Z"},
		{name: "offset", in: time.Date(2026, 3, 12, 14, 0, 0, 0, time.FixedZone("", 2*60*60)), want: "2026-03-12T12:00:00.000000Z"},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got := formatAppliedAt(tt.in)
			if got != tt.want {
				t.Errorf("formatAppliedAt() = %q, want %q", got, tt.want)
			}
			if len(got) > 32 {
				t.Errorf("formatAppliedAt() = %q is %d characters, want at most 32", got, len(got))
			}
		})
	}
}

func TestAppliedTimeScan(t *testing.T) {
	want := time.Date(2026, 3, 12, 12, 0, 0, 123456000, time.UTC)
	cases := []struct {
		name    string
		src     any
		want    time.Time
		wantErr bool
	}{
		{name: "string", src: "2026-03-12T12:00:00.123456Z", want: want},
		{name: "bytes", src: []byte("2026-03-12T12:00:00.123456Z"), want: want},
		{name: "time value", src: want, wantErr: true},
		{name: "null", src: nil, wantErr: true},
		{name: "offset", src: "2026-03-12T14:00:00.123456+02:00", wantErr: true},
		{name: "no fraction", src: "2026-03-12T12:00:00Z", wantErr: true},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			var got appliedTime
			err := got.Scan(tt.src)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Scan() = %v, want error", got.Time)
				}
				return
			}
			if err != nil {
				t.Fatalf("Scan() error = %v", err)
			}
			if !got.Equal(tt.want) {
				t.Errorf("Scan() = %v, want %v", got.Time, tt.want)
			}
		})
	}
}

func TestString(t *testing.T) {
	cases := []struct {
		name  string
		value fmt.Stringer
		want  string
	}{
		{name: "up", value: Up, want: "up"},
		{name: "down", value: Down, want: "down"},
		{name: "unknown direction", value: MigrationDirection(7), want: "MigrationDirection(7)"},
		{name: "pending", value: Pending, want: "pending"},
		{name: "applied", value: Applied, want: "applied"},
		{name: "missing", value: Missing, want: "missing"},
		{name: "unknown state", value: MigrationState(-1), want: "MigrationState(-1)"},
		{name: "lock waiting", value: EventLockWaiting, want: "lock waiting"},
		{name: "missing event", value: EventMissing, want: "missing"},
		{name: "unknown event kind", value: EventKind(99), want: "EventKind(99)"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.value.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}
