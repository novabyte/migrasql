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
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// logRecords runs events through LogEvents with a JSON logger at level and
// returns the records without their time.
func logRecords(t *testing.T, level slog.Level, events ...Event) []map[string]any {
	t.Helper()
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(groups []string, attr slog.Attr) slog.Attr {
			if attr.Key == slog.TimeKey && len(groups) == 0 {
				return slog.Attr{}
			}
			return attr
		},
	}))
	onEvent := LogEvents(logger)
	for _, event := range events {
		onEvent(event)
	}
	var records []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		records = append(records, record)
	}
	return records
}

func TestLogEvents(t *testing.T) {
	migration := &Migration{ID: "001_a.sql", UpStatements: []string{"CREATE TABLE a (id int)"}}
	migrationAttrs := map[string]any{"migration": "001_a.sql", "direction": "down", "marked": false}
	with := func(extra map[string]any) map[string]any {
		out := maps.Clone(migrationAttrs)
		maps.Copy(out, extra)
		return out
	}
	cases := []struct {
		name  string
		event Event
		level string
		msg   string
		attrs map[string]any
	}{
		{
			name:  "started",
			event: Event{Kind: EventStarted, Direction: Down, Migration: migration},
			level: "INFO",
			msg:   "migration started",
			attrs: migrationAttrs,
		}, {
			name:  "completed",
			event: Event{Kind: EventCompleted, Direction: Down, Migration: migration, Duration: 12 * time.Millisecond},
			level: "INFO",
			msg:   "migration completed",
			attrs: with(map[string]any{"duration": float64(12 * time.Millisecond)}),
		}, {
			name:  "failed",
			event: Event{Kind: EventFailed, Direction: Down, Migration: migration, Duration: time.Second, Err: errors.New("boom")},
			level: "ERROR",
			msg:   "migration failed",
			attrs: with(map[string]any{"duration": float64(time.Second), "error": "boom"}),
		}, {
			name:  "changed",
			event: Event{Kind: EventChanged, Direction: Down, Migration: migration},
			level: "WARN",
			msg:   "migration changed after it was applied",
			attrs: migrationAttrs,
		}, {
			name:  "marked",
			event: Event{Kind: EventStarted, Direction: Down, Migration: migration, Marked: true},
			level: "INFO",
			msg:   "migration started",
			attrs: with(map[string]any{"marked": true}),
		}, {
			name:  "lock waiting",
			event: Event{Kind: EventLockWaiting},
			level: "DEBUG",
			msg:   "waiting for the migration lock",
			attrs: map[string]any{},
		}, {
			name:  "locked",
			event: Event{Kind: EventLocked, Duration: 2 * time.Second},
			level: "DEBUG",
			msg:   "acquired the migration lock",
			attrs: map[string]any{"duration": float64(2 * time.Second)},
		}, {
			name:  "statement",
			event: Event{Kind: EventStatement, Direction: Down, Migration: migration, Statement: "DROP TABLE a", StatementNumber: 2, Statements: 3, Line: 7, Duration: time.Millisecond},
			level: "DEBUG",
			msg:   "statement completed",
			attrs: with(map[string]any{"statement": float64(2), "statements": float64(3), "line": float64(7), "duration": float64(time.Millisecond), "sql": "DROP TABLE a"}),
		}, {
			name:  "statement without a line",
			event: Event{Kind: EventStatement, Direction: Down, Migration: migration, Statement: "DROP TABLE a", StatementNumber: 1, Statements: 1},
			level: "DEBUG",
			msg:   "statement completed",
			attrs: with(map[string]any{"statement": float64(1), "statements": float64(1), "duration": float64(0), "sql": "DROP TABLE a"}),
		}, {
			name:  "unknown kind",
			event: Event{Kind: EventKind(99), Direction: MigrationDirection(7), Migration: migration},
			level: "INFO",
			msg:   "migration event EventKind(99)",
			attrs: with(map[string]any{"direction": "MigrationDirection(7)"}),
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			records := logRecords(t, slog.LevelDebug, tt.event)
			if len(records) != 1 {
				t.Fatalf("got %d records, want 1: %v", len(records), records)
			}
			record := records[0]
			if record["level"] != tt.level || record["msg"] != tt.msg {
				t.Errorf("level, msg = %v, %v, want %s, %s", record["level"], record["msg"], tt.level, tt.msg)
			}
			delete(record, "level")
			delete(record, "msg")
			if !maps.Equal(record, tt.attrs) {
				t.Errorf("attributes = %v, want %v", record, tt.attrs)
			}
		})
	}
}

func TestLogEventsLevel(t *testing.T) {
	migration := &Migration{ID: "001_a.sql"}
	records := logRecords(t, slog.LevelInfo,
		Event{Kind: EventLockWaiting},
		Event{Kind: EventLocked},
		Event{Kind: EventStarted, Migration: migration},
		Event{Kind: EventStatement, Migration: migration, Statement: "CREATE USER app PASSWORD 'secret'"},
		Event{Kind: EventCompleted, Migration: migration},
	)
	var msgs []string
	for _, record := range records {
		msgs = append(msgs, record["msg"].(string))
		if _, ok := record["sql"]; ok {
			t.Errorf("record %v has the statement text at the info level", record)
		}
	}
	if want := []string{"migration started", "migration completed"}; !slices.Equal(msgs, want) {
		t.Errorf("messages = %q, want %q", msgs, want)
	}
}

func TestLogEventsDefaultLogger(t *testing.T) {
	var buf bytes.Buffer
	// slog.SetDefault also redirects the log package, which restoring the
	// old default does not undo, so restore that too.
	logger, writer, flags := slog.Default(), log.Writer(), log.Flags()
	t.Cleanup(func() {
		slog.SetDefault(logger)
		log.SetOutput(writer)
		log.SetFlags(flags)
	})
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))

	LogEvents(nil)(Event{Kind: EventStarted, Migration: &Migration{ID: "001_a.sql"}})
	if got := buf.String(); !strings.Contains(got, `msg="migration started" migration=001_a.sql`) {
		t.Errorf("default logger output = %q, want the started migration", got)
	}
}
