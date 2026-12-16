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
	"context"
	"log/slog"
)

// LogEvents returns a function for Migrator.OnEvent which logs each Event to
// logger, or to slog.Default() when logger is nil.
//
// Migrations which start and complete are logged at slog.LevelInfo, changed
// migrations at slog.LevelWarn and failed migrations at slog.LevelError with
// the error. Statements and waits for the lock are logged at slog.LevelDebug.
// Only the statement records include SQL text, which can contain secrets such
// as passwords, so only enable the debug level where that is acceptable.
//
// The records have the attributes "migration", "direction" and "marked" for
// events about a migration, "duration" when the event has one, "error" for a
// failure, and "statement", "statements", "line" and "sql" for a statement.
func LogEvents(logger *slog.Logger) func(Event) {
	if logger == nil {
		logger = slog.Default()
	}
	return func(event Event) {
		level, msg := eventLevel(event.Kind)
		ctx := context.Background()
		if !logger.Enabled(ctx, level) {
			return
		}
		var attrs []slog.Attr
		if event.Migration != nil {
			attrs = append(attrs,
				slog.String("migration", event.Migration.ID),
				slog.String("direction", event.Direction.String()),
				slog.Bool("marked", event.Marked),
			)
		}
		switch event.Kind {
		case EventCompleted, EventLocked:
			attrs = append(attrs, slog.Duration("duration", event.Duration))
		case EventFailed:
			attrs = append(attrs, slog.Duration("duration", event.Duration))
			if event.Err != nil {
				attrs = append(attrs, slog.String("error", event.Err.Error()))
			}
		case EventStatement:
			attrs = append(attrs,
				slog.Int("statement", event.StatementNumber),
				slog.Int("statements", event.Statements),
			)
			if event.Line > 0 {
				attrs = append(attrs, slog.Int("line", event.Line))
			}
			attrs = append(attrs,
				slog.Duration("duration", event.Duration),
				slog.String("sql", event.Statement),
			)
		}
		logger.LogAttrs(ctx, level, msg, attrs...)
	}
}

func eventLevel(kind EventKind) (slog.Level, string) {
	switch kind {
	case EventStarted:
		return slog.LevelInfo, "migration started"
	case EventCompleted:
		return slog.LevelInfo, "migration completed"
	case EventFailed:
		return slog.LevelError, "migration failed"
	case EventChanged:
		return slog.LevelWarn, "migration changed after it was applied"
	case EventLockWaiting:
		return slog.LevelDebug, "waiting for the migration lock"
	case EventLocked:
		return slog.LevelDebug, "acquired the migration lock"
	case EventStatement:
		return slog.LevelDebug, "statement completed"
	default:
		return slog.LevelInfo, "migration event " + kind.String()
	}
}
