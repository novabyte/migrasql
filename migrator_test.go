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

package migrasql

import (
	"slices"
	"strings"
	"testing"
	"time"
)

var testNow = time.Date(2026, 3, 12, 12, 0, 0, 0, time.UTC)

func testSession(t *testing.T, applied ...string) *session {
	t.Helper()
	migrations := []*Migration{{ID: "0003_c"}, {ID: "0001_a"}, {ID: "0002_b"}}
	if err := sortMigrations(migrations); err != nil {
		t.Fatalf("sortMigrations() error = %v", err)
	}
	s := &session{migrations: migrations, applied: make(map[string]time.Time)}
	for i, id := range applied {
		s.applied[id] = testNow.Add(time.Duration(i) * time.Minute)
	}
	return s
}

func TestMigratorPlan(t *testing.T) {
	cases := []struct {
		name            string
		applied         []string
		allowOutOfOrder bool
		allowMissing    bool
		direction       MigrationDirection
		opts            ExecOptions
		wantIDs         []string
		wantErr         string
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
			wantErr:   `pending migration "0002_b" sorts before applied migration "0003_c"`,
		}, {
			name:      "up out of order with max",
			applied:   []string{"0001_a", "0003_c"},
			direction: Up,
			opts:      ExecOptions{Max: 1},
			wantErr:   `pending migration "0002_b" sorts before applied migration "0003_c"`,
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
			wantErr:   `applied migration "0000_gone" is not in the source`,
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
			name:      "down everything",
			applied:   []string{"0001_a", "0002_b", "0003_c"},
			direction: Down,
			wantIDs:   []string{"0003_c", "0002_b", "0001_a"},
		}, {
			name:      "down in the order applied",
			applied:   []string{"0001_a", "0003_c", "0002_b"},
			direction: Down,
			opts:      ExecOptions{Max: 1},
			wantIDs:   []string{"0002_b"},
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
			wantErr:      `applied migration "0009_gone" is not in the source, so it cannot be rolled back`,
		}, {
			name:         "down stops before missing migration",
			applied:      []string{"0000_gone", "0001_a"},
			allowMissing: true,
			direction:    Down,
			opts:         ExecOptions{Max: 1},
			wantIDs:      []string{"0001_a"},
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
			migrator := &Migrator{AllowOutOfOrder: tt.allowOutOfOrder, AllowMissing: tt.allowMissing}
			got, err := migrator.plan(testSession(t, tt.applied...), tt.direction, tt.opts)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("plan() = %q, want error", migrationIDs(got))
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("plan() error = %q, want it to contain %q", err, tt.wantErr)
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
	s := testSession(t, "0000_gone", "0001_a")
	got := s.statuses()
	want := []MigrationStatus{
		{ID: "0000_gone", State: Missing, AppliedAt: testNow},
		{ID: "0001_a", State: Applied, AppliedAt: testNow.Add(time.Minute)},
		{ID: "0002_b", State: Pending},
		{ID: "0003_c", State: Pending},
	}
	if len(got) != len(want) {
		t.Fatalf("statuses() returned %d entries, want %d", len(got), len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.ID != w.ID || g.State != w.State || !g.AppliedAt.Equal(w.AppliedAt) {
			t.Errorf("statuses()[%d] = {%s %s %v}, want {%s %s %v}", i, g.ID, g.State, g.AppliedAt, w.ID, w.State, w.AppliedAt)
		}
		if (g.Migration == nil) != (w.State == Missing) {
			t.Errorf("statuses()[%d].Migration = %v, want nil only when missing", i, g.Migration)
		}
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
		{name: "hyphen", input: "my-history", wantErr: true},
		{name: "quote", input: `history"`, wantErr: true},
		{name: "space", input: "my history", wantErr: true},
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

func TestCreateTableSQL(t *testing.T) {
	want := "CREATE TABLE IF NOT EXISTS app.history (id VARCHAR(191) NOT NULL PRIMARY KEY, applied_at VARCHAR(32) NOT NULL)"
	if got := createTableSQL("app.history"); got != want {
		t.Errorf("createTableSQL() = %s, want %s", got, want)
	}
}

func TestLiteral(t *testing.T) {
	if got, want := literal("0001_a.sql"), "'0001_a.sql'"; got != want {
		t.Errorf("literal() = %s, want %s", got, want)
	}
}

func TestFormatAppliedAt(t *testing.T) {
	cases := []struct {
		name string
		in   time.Time
		want string
	}{
		{name: "utc", in: time.Date(2026, 3, 12, 12, 0, 0, 123456789, time.UTC), want: "2026-03-12T12:00:00.123456Z"},
		{name: "whole second", in: time.Date(2026, 3, 12, 12, 0, 0, 0, time.UTC), want: "2026-03-12T12:00:00.000000Z"},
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
		{name: "round trip", src: formatAppliedAt(want), want: want},
		{name: "time value", src: want, wantErr: true},
		{name: "null", src: nil, wantErr: true},
		{name: "number", src: int64(1), wantErr: true},
		{name: "offset", src: "2026-03-12T14:00:00.123456+02:00", wantErr: true},
		{name: "space separator", src: "2026-03-12 12:00:00.123456Z", wantErr: true},
		{name: "short fraction", src: "2026-03-12T12:00:00.123Z", wantErr: true},
		{name: "long fraction", src: "2026-03-12T12:00:00.123456789Z", wantErr: true},
		{name: "no fraction", src: "2026-03-12T12:00:00Z", wantErr: true},
		{name: "garbage", src: "yesterday", wantErr: true},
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

func TestMigrationStateString(t *testing.T) {
	for state, want := range map[MigrationState]string{Pending: "pending", Applied: "applied", Missing: "missing"} {
		if got := state.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", int(state), got, want)
		}
	}
}
