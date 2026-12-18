// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package migrasql

import (
	"context"
	"log/slog"
)

// LogEvents returns a function for Migrator.OnEvent which logs each Event to
// logger, or to slog.Default() if logger is nil.
//
// Started and completed migrations are logged at slog.LevelInfo, changed
// and missing migrations at slog.LevelWarn, and failed migrations at
// slog.LevelError, with the error. Statements and lock waits are logged at
// slog.LevelDebug.
// Only the statement records include SQL, which can contain secrets such as
// passwords, so enable the debug level only where that is acceptable.
//
// Records about a migration have the attributes "migration", "direction" and
// "marked". Records also have "duration" when the event has one, "error" for
// a failure, and "statement", "statements", "line" (when known) and "sql" for
// a statement.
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
				slog.Int("statement", event.Statement),
				slog.Int("statements", event.Statements),
			)
			if event.Line > 0 {
				attrs = append(attrs, slog.Int("line", event.Line))
			}
			attrs = append(attrs,
				slog.Duration("duration", event.Duration),
				slog.String("sql", event.SQL),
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
	case EventMissing:
		return slog.LevelWarn, "applied migration not in the source"
	default:
		return slog.LevelInfo, "migration event " + kind.String()
	}
}
