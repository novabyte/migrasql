// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/novabyte/migrasql"
	"github.com/pashagolub/pgxmock/v6"
)

const (
	pgCurrentSchema = "SELECT current_schema()"
	pgLock          = "SELECT pg_advisory_lock($1)"
	pgUnlock        = "SELECT pg_advisory_unlock($1)"

	createHistory = "CREATE TABLE IF NOT EXISTS migrasql_migrations (id VARCHAR(191) NOT NULL PRIMARY KEY, applied_at VARCHAR(32) NOT NULL, checksum VARCHAR(255), duration_ms BIGINT)"
	probeHistory  = "SELECT id, applied_at, checksum, duration_ms FROM migrasql_migrations WHERE 1 = 0"
	selectHistory = "SELECT id, applied_at, checksum, duration_ms FROM migrasql_migrations"

	appliedAtLayout = "2006-01-02T15:04:05.000000Z"
	// nowToken in an expected statement matches an applied_at value for the
	// current time, which the test cannot know in advance.
	nowToken = "{now}"
	// msToken in an expected statement matches a duration_ms value, which
	// must be at least one.
	msToken = "{ms}"
	// cancelDeadline is the deadline of tests which cancel a statement
	// delayed by a minute. It must pass after the lock is taken, which is
	// not delayed but can be slow on a busy runner, so it is generous.
	cancelDeadline = 500 * time.Millisecond
)

var (
	testNow    = time.Date(2026, 3, 12, 12, 0, 0, 0, time.UTC)
	errForced  = errors.New("forced failure")
	errNoTable = errors.New(`relation "migrasql_migrations" does not exist`)
	noRows     = pgxmock.NewResult("EXEC", 0)
	oneRow     = pgxmock.NewResult("EXEC", 1)
	historyCol = []string{"id", "applied_at", "checksum", "duration_ms"}
	// editedChecksum is a checksum in the format of Checksum which no test
	// migration has, as if the migration was edited after it was applied.
	editedChecksum = (&migrasql.Migration{UpStatements: []string{"SELECT 'before the edit'"}}).Checksum()
)

// insertHistory is the record which Exec inserts for a migration.
func insertHistory(migration *migrasql.Migration) string {
	return "INSERT INTO migrasql_migrations (id, applied_at, checksum, duration_ms) VALUES ('" + migration.ID + "', '" + nowToken + "', '" + migration.Checksum() + "', " + msToken + ")"
}

// markHistory is the record which Mark inserts for a migration, without a
// duration since nothing runs.
func markHistory(migration *migrasql.Migration) string {
	return "INSERT INTO migrasql_migrations (id, applied_at, checksum, duration_ms) VALUES ('" + migration.ID + "', '" + nowToken + "', '" + migration.Checksum() + "', NULL)"
}

func deleteHistory(id string) string {
	return "DELETE FROM migrasql_migrations WHERE id = '" + id + "'"
}

func appliedAt(t time.Time) string {
	return t.UTC().Format(appliedAtLayout)
}

// matchQuery compares statements exactly, except that nowToken in the
// expected statement matches an applied_at value within a minute of now, and
// msToken matches a duration_ms value of at least one.
var matchQuery = pgxmock.QueryMatcherFunc(func(expected, actual string) error {
	pattern := regexp.QuoteMeta(expected)
	pattern = strings.ReplaceAll(pattern, regexp.QuoteMeta(nowToken), `(?P<now>[0-9T:.Z-]+)`)
	pattern = strings.ReplaceAll(pattern, regexp.QuoteMeta(msToken), `(?P<ms>[0-9]+)`)
	re := regexp.MustCompile("^" + pattern + "$")
	match := re.FindStringSubmatch(actual)
	if match == nil {
		return fmt.Errorf("actual sql %q does not match expected %q", actual, expected)
	}
	for i, name := range re.SubexpNames() {
		switch value := match[i]; name {
		case "now":
			if t, err := time.Parse(appliedAtLayout, value); err != nil || time.Since(t).Abs() >= time.Minute {
				return fmt.Errorf("actual sql %q has applied_at %q, want the current time as %s", actual, value, appliedAtLayout)
			}
		case "ms":
			if ms, err := strconv.ParseInt(value, 10, 64); err != nil || ms < 1 {
				return fmt.Errorf("actual sql %q has duration_ms %q, want 1 or more", actual, value)
			}
		}
	}
	return nil
})

func testMigrations() []*migrasql.Migration {
	return []*migrasql.Migration{
		{
			ID:             "0001_a",
			UpStatements:   []string{"CREATE TABLE a (id int)"},
			DownStatements: []string{"DROP TABLE a"},
		}, {
			ID:                "0002_b",
			UpStatements:      []string{"CREATE INDEX CONCURRENTLY b ON a (id)"},
			DownStatements:    []string{"DROP INDEX CONCURRENTLY b"},
			NoTransactionUp:   true,
			NoTransactionDown: true,
		}, {
			ID:             "0003_c",
			UpStatements:   []string{"INSERT INTO a VALUES (1)", "INSERT INTO a VALUES (2)"},
			DownStatements: []string{"DELETE FROM a"},
		},
	}
}

func testMigration(id string) *migrasql.Migration {
	for _, migration := range testMigrations() {
		if migration.ID == id {
			return migration
		}
	}
	panic("no test migration " + id)
}

type int64Arg struct{}

func (int64Arg) Match(v any) bool {
	_, ok := v.(int64)
	return ok
}

type lockNameArg struct{}

func (lockNameArg) Match(v any) bool {
	name, ok := v.(string)
	return ok && strings.HasPrefix(name, "migrasql_") && len(name) <= 64
}

func newMock(t *testing.T) (*sql.DB, pgxmock.PgxConnIface) {
	t.Helper()
	mock, err := pgxmock.NewConn(pgxmock.QueryMatcherOption(matchQuery))
	if err != nil {
		t.Fatalf("pgxmock.NewConn() error = %v", err)
	}
	db := sql.OpenDB(&mockConnector{mock: mock})
	if err := db.Ping(); err != nil {
		t.Fatalf("db.Ping() error = %v", err)
	}
	return db, mock
}

// finish checks every expectation was met before the database is closed, so a
// connection the Migrator should have discarded must already be closed. If
// discarded is false the connection must instead still be in the pool, so
// closing the database closes it.
func finish(t *testing.T, db *sql.DB, mock pgxmock.PgxConnIface, discarded bool) {
	t.Helper()
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Error(err)
	}
	if !discarded {
		mock.ExpectClose()
	}
	if err := db.Close(); err != nil {
		t.Errorf("db.Close() error = %v, want the connection discarded = %v", err, discarded)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("connection was not returned to the pool: %v", err)
	}
}

// expectPostgresLock expects PostgresLock with no Schema, which keys the lock
// by current_schema() and the table.
func expectPostgresLock(mock pgxmock.PgxConnIface) {
	expectCurrentSchema(mock)
	mock.ExpectExec(pgLock).WithArgs(postgresLockKey("public", migrasql.DefaultTable)).WillReturnResult(noRows)
}

func expectCurrentSchema(mock pgxmock.PgxConnIface) {
	mock.ExpectQuery(pgCurrentSchema).WillReturnRows(pgxmock.NewRows([]string{"current_schema"}).AddRow("public"))
}

func expectPostgresUnlock(mock pgxmock.PgxConnIface) {
	mock.ExpectQuery(pgUnlock).WithArgs(int64Arg{}).WillReturnRows(pgxmock.NewRows([]string{"pg_advisory_unlock"}).AddRow(true))
}

func expectPostgresSession(mock pgxmock.PgxConnIface, history *pgxmock.Rows) {
	expectPostgresLock(mock)
	mock.ExpectExec(createHistory).WillReturnResult(noRows)
	mock.ExpectQuery(selectHistory).WillReturnRows(history)
}

func migratorFor(db *sql.DB, lock migrasql.LockFunc, migrations []*migrasql.Migration) *migrasql.Migrator {
	return &migrasql.Migrator{
		DB:     db,
		Lock:   lock,
		Source: &migrasql.MemoryMigrationSource{Migrations: migrations},
	}
}

func ids(migrations []*migrasql.Migration) []string {
	out := make([]string, 0, len(migrations))
	for _, migration := range migrations {
		out = append(out, migration.ID)
	}
	return out
}

func TestExecUp(t *testing.T) {
	db, mock := newMock(t)
	expectPostgresSession(mock, pgxmock.NewRows(historyCol))
	mock.ExpectBegin()
	mock.ExpectExec("CREATE TABLE a (id int)").WillReturnResult(noRows)
	mock.ExpectExec(insertHistory(testMigration("0001_a"))).WillReturnResult(oneRow)
	mock.ExpectCommit()
	mock.ExpectExec("CREATE INDEX CONCURRENTLY b ON a (id)").WillReturnResult(noRows)
	mock.ExpectExec(insertHistory(testMigration("0002_b"))).WillReturnResult(oneRow)
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO a VALUES (1)").WillReturnResult(oneRow)
	mock.ExpectExec("INSERT INTO a VALUES (2)").WillReturnResult(oneRow)
	mock.ExpectExec(insertHistory(testMigration("0003_c"))).WillReturnResult(oneRow)
	mock.ExpectCommit()
	expectPostgresUnlock(mock)
	mock.ExpectClose()

	done, err := migratorFor(db, migrasql.PostgresLock, testMigrations()).Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{})
	if err != nil {
		t.Fatalf("Exec() error = %v", err)
	}
	if got, want := ids(done), []string{"0001_a", "0002_b", "0003_c"}; !slices.Equal(got, want) {
		t.Errorf("Exec() = %q, want %q", got, want)
	}
	finish(t, db, mock, true)
}

func TestExecDown(t *testing.T) {
	db, mock := newMock(t)
	expectPostgresSession(mock, pgxmock.NewRows(historyCol).
		AddRow("0001_a", appliedAt(testNow), nil, nil).
		AddRow("0003_c", appliedAt(testNow.Add(2*time.Minute)), nil, nil).
		AddRow("0002_b", appliedAt(testNow.Add(time.Minute)), nil, nil))
	mock.ExpectBegin()
	mock.ExpectExec("DELETE FROM a").WillReturnResult(oneRow)
	mock.ExpectExec(deleteHistory("0003_c")).WillReturnResult(oneRow)
	mock.ExpectCommit()
	mock.ExpectExec("DROP INDEX CONCURRENTLY b").WillReturnResult(noRows)
	mock.ExpectExec(deleteHistory("0002_b")).WillReturnResult(oneRow)
	expectPostgresUnlock(mock)
	mock.ExpectClose()

	done, err := migratorFor(db, migrasql.PostgresLock, testMigrations()).Exec(t.Context(), migrasql.Down, migrasql.ExecOptions{Target: "0001_a"})
	if err != nil {
		t.Fatalf("Exec() error = %v", err)
	}
	if got, want := ids(done), []string{"0003_c", "0002_b"}; !slices.Equal(got, want) {
		t.Errorf("Exec() = %q, want %q", got, want)
	}
	finish(t, db, mock, true)
}

func TestStatusCancelledDuringProbe(t *testing.T) {
	db, mock := newMock(t)
	expectPostgresLock(mock)
	mock.ExpectQuery(probeHistory).WillReturnRows(pgxmock.NewRows(historyCol)).WillDelayFor(time.Minute)
	expectPostgresUnlock(mock)

	ctx, cancel := context.WithTimeout(t.Context(), cancelDeadline)
	defer cancel()
	statuses, err := migratorFor(db, migrasql.PostgresLock, testMigrations()).Status(ctx)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "check history table") {
		t.Fatalf("Status() = %d entries, error = %v, want the check canceled", len(statuses), err)
	}
	finish(t, db, mock, false)
}

func TestPlanIsReadOnly(t *testing.T) {
	db, mock := newMock(t)
	expectPostgresLock(mock)
	mock.ExpectQuery(probeHistory).WillReturnRows(pgxmock.NewRows(historyCol))
	mock.ExpectQuery(selectHistory).WillReturnRows(pgxmock.NewRows(historyCol).AddRow("0001_a", appliedAt(testNow), nil, nil))
	expectPostgresUnlock(mock)

	planned, err := migratorFor(db, migrasql.PostgresLock, testMigrations()).Plan(t.Context(), migrasql.Up, migrasql.ExecOptions{})
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	if got, want := ids(planned), []string{"0002_b", "0003_c"}; !slices.Equal(got, want) {
		t.Errorf("Plan() = %q, want %q", got, want)
	}
	finish(t, db, mock, false)
}

func TestStatusRejectsUnknownAppliedAt(t *testing.T) {
	db, mock := newMock(t)
	expectPostgresLock(mock)
	mock.ExpectQuery(probeHistory).WillReturnRows(pgxmock.NewRows(historyCol))
	mock.ExpectQuery(selectHistory).WillReturnRows(pgxmock.NewRows(historyCol).AddRow("0001_a", "2026-03-12 12:00:00", nil, nil))
	expectPostgresUnlock(mock)

	_, err := migratorFor(db, migrasql.PostgresLock, testMigrations()).Status(t.Context())
	if err == nil || !strings.Contains(err.Error(), "cannot parse applied_at") {
		t.Fatalf("Status() error = %v, want applied_at rejected", err)
	}
	finish(t, db, mock, false)
}

func TestExecFailure(t *testing.T) {
	cases := []struct {
		name       string
		lock       migrasql.LockFunc // nil means PostgresLock
		migrations []*migrasql.Migration
		expect     func(pgxmock.PgxConnIface)
		wantErr    []string
		discarded  bool
	}{
		{
			name:       "statement in a transaction",
			migrations: testMigrations()[:1],
			expect: func(mock pgxmock.PgxConnIface) {
				expectPostgresSession(mock, pgxmock.NewRows(historyCol))
				mock.ExpectBegin()
				mock.ExpectExec("CREATE TABLE a (id int)").WillReturnError(errForced)
				mock.ExpectRollback()
				expectPostgresUnlock(mock)
			},
			wantErr: []string{"up 0001_a: statement 1 of 1", "forced failure"},
		}, {
			name:       "rollback",
			migrations: testMigrations()[:1],
			expect: func(mock pgxmock.PgxConnIface) {
				expectPostgresSession(mock, pgxmock.NewRows(historyCol))
				mock.ExpectBegin()
				mock.ExpectExec("CREATE TABLE a (id int)").WillReturnError(errForced)
				mock.ExpectRollback().WillReturnError(errors.New("rollback broke"))
				expectPostgresUnlock(mock)
			},
			wantErr: []string{"up 0001_a: statement 1 of 1", "up 0001_a: rollback: rollback broke"},
		}, {
			name:       "statement without a transaction",
			migrations: testMigrations()[1:2],
			expect: func(mock pgxmock.PgxConnIface) {
				expectPostgresSession(mock, pgxmock.NewRows(historyCol))
				mock.ExpectExec("CREATE INDEX CONCURRENTLY b ON a (id)").WillReturnError(errForced)
				mock.ExpectClose()
			},
			wantErr:   []string{"up 0002_b: statement 1 of 1", "without a transaction"},
			discarded: true,
		}, {
			name:       "history update without a transaction",
			migrations: testMigrations()[1:2],
			expect: func(mock pgxmock.PgxConnIface) {
				expectPostgresSession(mock, pgxmock.NewRows(historyCol))
				mock.ExpectExec("CREATE INDEX CONCURRENTLY b ON a (id)").WillReturnResult(noRows)
				mock.ExpectExec(insertHistory(testMigration("0002_b"))).WillReturnError(errForced)
				mock.ExpectClose()
			},
			wantErr:   []string{"up 0002_b: update history table", "without a transaction"},
			discarded: true,
		}, {
			name:       "history update",
			migrations: testMigrations()[:1],
			expect: func(mock pgxmock.PgxConnIface) {
				expectPostgresSession(mock, pgxmock.NewRows(historyCol))
				mock.ExpectBegin()
				mock.ExpectExec("CREATE TABLE a (id int)").WillReturnResult(noRows)
				mock.ExpectExec(insertHistory(testMigration("0001_a"))).WillReturnError(errForced)
				mock.ExpectRollback()
				expectPostgresUnlock(mock)
			},
			wantErr: []string{"up 0001_a: update history table"},
		}, {
			name:       "begin",
			migrations: testMigrations()[:1],
			expect: func(mock pgxmock.PgxConnIface) {
				expectPostgresSession(mock, pgxmock.NewRows(historyCol))
				mock.ExpectBegin().WillReturnError(errForced)
				expectPostgresUnlock(mock)
			},
			wantErr: []string{"up 0001_a: begin transaction"},
		}, {
			name:       "commit",
			migrations: testMigrations()[:1],
			expect: func(mock pgxmock.PgxConnIface) {
				expectPostgresSession(mock, pgxmock.NewRows(historyCol))
				mock.ExpectBegin()
				mock.ExpectExec("CREATE TABLE a (id int)").WillReturnResult(noRows)
				mock.ExpectExec(insertHistory(testMigration("0001_a"))).WillReturnResult(oneRow)
				mock.ExpectCommit().WillReturnError(errForced)
				expectPostgresUnlock(mock)
			},
			wantErr: []string{"up 0001_a: commit"},
		}, {
			name: "create history table",
			expect: func(mock pgxmock.PgxConnIface) {
				expectPostgresLock(mock)
				mock.ExpectExec(createHistory).WillReturnError(errForced)
				expectPostgresUnlock(mock)
			},
			wantErr: []string{"create history table"},
		}, {
			name: "read history table",
			expect: func(mock pgxmock.PgxConnIface) {
				expectPostgresLock(mock)
				mock.ExpectExec(createHistory).WillReturnResult(noRows)
				mock.ExpectQuery(selectHistory).WillReturnError(errForced)
				expectPostgresUnlock(mock)
			},
			wantErr: []string{"read history table"},
		}, {
			name: "read history row",
			expect: func(mock pgxmock.PgxConnIface) {
				expectPostgresSession(mock, pgxmock.NewRows(historyCol).AddRow("0001_a", appliedAt(testNow), nil, nil).RowError(0, errForced))
				expectPostgresUnlock(mock)
			},
			wantErr: []string{"read history table: forced failure"},
		}, {
			name: "lock",
			expect: func(mock pgxmock.PgxConnIface) {
				expectCurrentSchema(mock)
				mock.ExpectExec(pgLock).WithArgs(int64Arg{}).WillReturnError(errForced)
				mock.ExpectClose()
			},
			wantErr:   []string{"migrasql: lock:"},
			discarded: true,
		}, {
			name: "current schema for the lock",
			expect: func(mock pgxmock.PgxConnIface) {
				mock.ExpectQuery(pgCurrentSchema).WillReturnError(errForced)
				mock.ExpectClose()
			},
			wantErr:   []string{"migrasql: lock: forced failure"},
			discarded: true,
		}, {
			name: "lock without an unlock function",
			lock: func(context.Context, *sql.Conn, string, string) (func(context.Context) error, error) {
				return nil, nil
			},
			expect: func(mock pgxmock.PgxConnIface) {
				mock.ExpectClose()
			},
			wantErr:   []string{"migrasql: lock: the LockFunc returned no unlock function"},
			discarded: true,
		}, {
			name: "unlock",
			expect: func(mock pgxmock.PgxConnIface) {
				expectPostgresSession(mock, pgxmock.NewRows(historyCol))
				mock.ExpectQuery(pgUnlock).WithArgs(int64Arg{}).WillReturnError(errForced)
				mock.ExpectClose()
			},
			wantErr:   []string{"migrasql: unlock:"},
			discarded: true,
		}, {
			name: "unlock without the lock held",
			expect: func(mock pgxmock.PgxConnIface) {
				expectPostgresSession(mock, pgxmock.NewRows(historyCol))
				mock.ExpectQuery(pgUnlock).WithArgs(int64Arg{}).WillReturnRows(pgxmock.NewRows([]string{"pg_advisory_unlock"}).AddRow(false))
				mock.ExpectClose()
			},
			wantErr:   []string{"migrasql: unlock:", "was not held"},
			discarded: true,
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			db, mock := newMock(t)
			tt.expect(mock)

			lock := tt.lock
			if lock == nil {
				lock = migrasql.PostgresLock
			}
			done, err := migratorFor(db, lock, tt.migrations).Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{})
			if err == nil {
				t.Fatal("Exec() error = nil, want error")
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Exec() error = %q, want it to contain %q", err, want)
				}
			}
			if len(done) != 0 {
				t.Errorf("Exec() = %q, want nothing completed", ids(done))
			}
			finish(t, db, mock, tt.discarded)
		})
	}
}

func TestUnlocksAfterCancel(t *testing.T) {
	db, mock := newMock(t)
	expectPostgresLock(mock)
	mock.ExpectExec(createHistory).WillReturnResult(noRows).WillDelayFor(time.Minute)
	mock.ExpectQuery(pgUnlock).WithArgs(int64Arg{}).
		WillReturnRows(pgxmock.NewRows([]string{"pg_advisory_unlock"}).AddRow(true)).
		WillDelayFor(10 * time.Millisecond)

	ctx, cancel := context.WithTimeout(t.Context(), cancelDeadline)
	defer cancel()
	_, err := migratorFor(db, migrasql.PostgresLock, nil).Exec(ctx, migrasql.Up, migrasql.ExecOptions{})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Exec() error = %v, want the query canceled", err)
	}
	if strings.Contains(err.Error(), "unlock") {
		t.Errorf("Exec() error = %q, want the unlock to succeed", err)
	}
	finish(t, db, mock, false)
}

// TestUnlockOnClosedConnection checks that an unlock which finds the
// connection closed is not an error. Drivers such as pgx close the connection
// when a context ends during a query, which ends the session and its lock.
func TestUnlockOnClosedConnection(t *testing.T) {
	db, mock := newMock(t)
	expectPostgresLock(mock)
	mock.ExpectQuery(probeHistory).WillReturnError(errNoTable)
	mock.ExpectQuery(pgUnlock).WithArgs(int64Arg{}).WillReturnError(driver.ErrBadConn)
	mock.ExpectClose()

	if _, err := migratorFor(db, migrasql.PostgresLock, testMigrations()).Status(t.Context()); err != nil {
		t.Errorf("Status() error = %v, want the closed connection ignored", err)
	}
	finish(t, db, mock, true)
}

// TestUnlocksWhenOnEventPanics checks that a panic in OnEvent while the lock
// is held still releases it, so a program which recovers doesn't get back a
// pooled connection which holds the lock.
func TestUnlocksWhenOnEventPanics(t *testing.T) {
	db, mock := newMock(t)
	expectPostgresLock(mock)
	expectPostgresUnlock(mock)

	migrator := migratorFor(db, migrasql.PostgresLock, testMigrations())
	migrator.OnEvent = func(event migrasql.Event) {
		if event.Kind == migrasql.EventLocked {
			panic("handler failed")
		}
	}
	func() {
		defer func() {
			if got := recover(); got != "handler failed" {
				t.Errorf("recover() = %v, want the handler's panic", got)
			}
		}()
		_, _ = migrator.Status(t.Context())
	}()
	finish(t, db, mock, false)
}

func TestMySQLLock(t *testing.T) {
	const getLock, releaseLock = "SELECT GET_LOCK(?, ?)", "SELECT RELEASE_LOCK(?)"
	expectDatabase := func(mock pgxmock.PgxConnIface) {
		mock.ExpectQuery("SELECT DATABASE()").WillReturnRows(pgxmock.NewRows([]string{"DATABASE()"}).AddRow("app"))
	}
	expectLock := func(mock pgxmock.PgxConnIface, result any) {
		expectDatabase(mock)
		mock.ExpectQuery(getLock).WithArgs(lockNameArg{}, 365*24*60*60).WillReturnRows(pgxmock.NewRows([]string{"GET_LOCK"}).AddRow(result))
	}
	expectUnlock := func(mock pgxmock.PgxConnIface, result any) {
		mock.ExpectQuery(releaseLock).WithArgs(lockNameArg{}).WillReturnRows(pgxmock.NewRows([]string{"RELEASE_LOCK"}).AddRow(result))
	}

	t.Run("exec", func(t *testing.T) {
		db, mock := newMock(t)
		expectLock(mock, int64(1))
		mock.ExpectExec(createHistory).WillReturnResult(noRows)
		mock.ExpectQuery(selectHistory).WillReturnRows(pgxmock.NewRows(historyCol))
		mock.ExpectBegin()
		mock.ExpectExec("CREATE TABLE a (id int)").WillReturnResult(noRows)
		mock.ExpectExec(insertHistory(testMigration("0001_a"))).WillReturnResult(oneRow)
		mock.ExpectCommit()
		expectUnlock(mock, int64(1))

		if _, err := migratorFor(db, migrasql.MySQLLock, testMigrations()[:1]).Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{}); err != nil {
			t.Fatalf("Exec() error = %v", err)
		}
		finish(t, db, mock, false)
	})

	t.Run("schema skips the current database", func(t *testing.T) {
		db, mock := newMock(t)
		mock.ExpectQuery(getLock).WithArgs(lockNameArg{}, 365*24*60*60).WillReturnRows(pgxmock.NewRows([]string{"GET_LOCK"}).AddRow(int64(1)))
		mock.ExpectQuery("SELECT id, applied_at, checksum, duration_ms FROM app.migrasql_migrations WHERE 1 = 0").WillReturnError(errNoTable)
		expectUnlock(mock, int64(1))

		migrator := migratorFor(db, migrasql.MySQLLock, testMigrations())
		migrator.Schema = "app"
		if _, err := migrator.Status(t.Context()); err != nil {
			t.Fatalf("Status() error = %v", err)
		}
		finish(t, db, mock, false)
	})

	// Each failure must close the connection, which ends its session and so
	// releases a lock it may still hold.
	failures := []struct {
		name    string
		expect  func(pgxmock.PgxConnIface)
		wantErr string
	}{
		{
			name: "current database fails",
			expect: func(mock pgxmock.PgxConnIface) {
				mock.ExpectQuery("SELECT DATABASE()").WillReturnError(errForced)
			},
			wantErr: "migrasql: lock: forced failure",
		}, {
			name: "lock fails",
			expect: func(mock pgxmock.PgxConnIface) {
				expectDatabase(mock)
				mock.ExpectQuery(getLock).WithArgs(lockNameArg{}, 365*24*60*60).WillReturnError(errForced)
			},
			wantErr: "migrasql: lock: forced failure",
		}, {
			name:    "lock not acquired",
			expect:  func(mock pgxmock.PgxConnIface) { expectLock(mock, int64(0)) },
			wantErr: "migrasql: lock: GET_LOCK(\"migrasql_",
		}, {
			name:    "lock returns null",
			expect:  func(mock pgxmock.PgxConnIface) { expectLock(mock, nil) },
			wantErr: "did not acquire the lock",
		}, {
			name: "unlock fails",
			expect: func(mock pgxmock.PgxConnIface) {
				expectLock(mock, int64(1))
				mock.ExpectQuery(probeHistory).WillReturnError(errNoTable)
				mock.ExpectQuery(releaseLock).WithArgs(lockNameArg{}).WillReturnError(errForced)
			},
			wantErr: "migrasql: unlock: forced failure",
		}, {
			name: "lock not held at unlock",
			expect: func(mock pgxmock.PgxConnIface) {
				expectLock(mock, int64(1))
				mock.ExpectQuery(probeHistory).WillReturnError(errNoTable)
				expectUnlock(mock, int64(0))
			},
			wantErr: "migrasql: unlock: RELEASE_LOCK(\"migrasql_",
		}, {
			name: "unlock returns null",
			expect: func(mock pgxmock.PgxConnIface) {
				expectLock(mock, int64(1))
				mock.ExpectQuery(probeHistory).WillReturnError(errNoTable)
				expectUnlock(mock, nil)
			},
			wantErr: "did not release the lock",
		},
	}
	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {
			db, mock := newMock(t)
			tt.expect(mock)
			mock.ExpectClose()

			_, err := migratorFor(db, migrasql.MySQLLock, testMigrations()).Status(t.Context())
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Status() error = %v, want it to contain %q", err, tt.wantErr)
			}
			finish(t, db, mock, true)
		})
	}
}

func TestAutoLock(t *testing.T) {
	versionRows := func(version string) *pgxmock.Rows {
		return pgxmock.NewRows([]string{"version"}).AddRow(version)
	}
	noFunction := errors.New("no such function: version")

	t.Run("postgres", func(t *testing.T) {
		db, mock := newMock(t)
		mock.ExpectQuery("SELECT version()").WillReturnRows(versionRows("PostgreSQL 17.2 on x86_64-pc-linux-gnu"))
		expectPostgresLock(mock)
		mock.ExpectQuery(probeHistory).WillReturnError(errNoTable)
		expectPostgresUnlock(mock)

		if _, err := migratorFor(db, migrasql.AutoLock, testMigrations()).Status(t.Context()); err != nil {
			t.Fatalf("Status() error = %v", err)
		}
		finish(t, db, mock, false)
	})

	t.Run("mariadb", func(t *testing.T) {
		db, mock := newMock(t)
		mock.ExpectQuery("SELECT version()").WillReturnRows(versionRows("11.4.2-MariaDB-ubu2404"))
		mock.ExpectQuery("SELECT DATABASE()").WillReturnRows(pgxmock.NewRows([]string{"DATABASE()"}).AddRow("app"))
		mock.ExpectQuery("SELECT GET_LOCK(?, ?)").WithArgs(lockNameArg{}, 365*24*60*60).WillReturnRows(pgxmock.NewRows([]string{"GET_LOCK"}).AddRow(int64(1)))
		mock.ExpectQuery(probeHistory).WillReturnError(errNoTable)
		mock.ExpectQuery("SELECT RELEASE_LOCK(?)").WithArgs(lockNameArg{}).WillReturnRows(pgxmock.NewRows([]string{"RELEASE_LOCK"}).AddRow(int64(1)))

		if _, err := migratorFor(db, migrasql.AutoLock, testMigrations()).Status(t.Context()); err != nil {
			t.Fatalf("Status() error = %v", err)
		}
		finish(t, db, mock, false)
	})

	t.Run("unknown database", func(t *testing.T) {
		db, mock := newMock(t)
		mock.ExpectQuery("SELECT version()").WillReturnRows(versionRows("Unknown 1.0"))
		mock.ExpectClose()

		_, err := migratorFor(db, migrasql.AutoLock, testMigrations()).Status(t.Context())
		if err == nil || !strings.Contains(err.Error(), `migrasql: lock: cannot choose a lock for this database, version() is "Unknown 1.0"`) {
			t.Fatalf("Status() error = %v, want no lock chosen", err)
		}
		finish(t, db, mock, true)
	})

	t.Run("cockroachdb", func(t *testing.T) {
		db, mock := newMock(t)
		mock.ExpectQuery("SELECT version()").WillReturnRows(versionRows("CockroachDB CCL v26.4.3"))
		mock.ExpectClose()

		_, err := migratorFor(db, migrasql.AutoLock, testMigrations()).Status(t.Context())
		if err == nil || !strings.Contains(err.Error(), "migrasql: lock: cannot lock CockroachDB, it has no lock which lasts for a session") {
			t.Fatalf("Status() error = %v, want CockroachDB refused", err)
		}
		finish(t, db, mock, true)
	})

	t.Run("no version function", func(t *testing.T) {
		db, mock := newMock(t)
		mock.ExpectQuery("SELECT version()").WillReturnError(noFunction)
		mock.ExpectQuery("SELECT sqlite_version()").WillReturnError(errors.New("no such function: sqlite_version"))
		mock.ExpectClose()

		_, err := migratorFor(db, migrasql.AutoLock, testMigrations()).Status(t.Context())
		if err == nil || !strings.Contains(err.Error(), "cannot tell which database this is") || !strings.Contains(err.Error(), "no such function: sqlite_version") {
			t.Fatalf("Status() error = %v, want the database unknown", err)
		}
		finish(t, db, mock, true)
	})

	// The database is asked with the caller's context, so an error caused by
	// its end must be reported as that rather than as an unknown database.
	canceled := []struct {
		name   string
		expect func(pgxmock.PgxConnIface)
	}{
		{
			name: "canceled during version",
			expect: func(mock pgxmock.PgxConnIface) {
				mock.ExpectQuery("SELECT version()").WillReturnRows(versionRows("PostgreSQL 17.2")).WillDelayFor(time.Minute)
			},
		}, {
			name: "canceled during sqlite_version",
			expect: func(mock pgxmock.PgxConnIface) {
				mock.ExpectQuery("SELECT version()").WillReturnError(noFunction)
				mock.ExpectQuery("SELECT sqlite_version()").WillReturnRows(pgxmock.NewRows([]string{"sqlite_version()"}).AddRow("3.46.0")).WillDelayFor(time.Minute)
			},
		},
	}
	for _, tt := range canceled {
		t.Run(tt.name, func(t *testing.T) {
			db, mock := newMock(t)
			tt.expect(mock)
			mock.ExpectClose()

			ctx, cancel := context.WithTimeout(t.Context(), cancelDeadline)
			defer cancel()
			_, err := migratorFor(db, migrasql.AutoLock, testMigrations()).Status(ctx)
			if !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "cannot tell which database") {
				t.Fatalf("Status() error = %v, want only the context's error", err)
			}
			finish(t, db, mock, true)
		})
	}
}

func TestTableAndSchema(t *testing.T) {
	db, mock := newMock(t)
	mock.ExpectExec(pgLock).WithArgs(postgresLockKey("app", "history")).WillReturnResult(noRows)
	mock.ExpectExec("CREATE TABLE IF NOT EXISTS app.history (id VARCHAR(191) NOT NULL PRIMARY KEY, applied_at VARCHAR(32) NOT NULL, checksum VARCHAR(255), duration_ms BIGINT)").WillReturnResult(noRows)
	mock.ExpectQuery("SELECT id, applied_at, checksum, duration_ms FROM app.history").WillReturnRows(pgxmock.NewRows(historyCol))
	mock.ExpectBegin()
	mock.ExpectExec("CREATE TABLE a (id int)").WillReturnResult(noRows)
	mock.ExpectExec("INSERT INTO app.history (id, applied_at, checksum, duration_ms) VALUES ('0001_a', '" + nowToken + "', '" + testMigration("0001_a").Checksum() + "', " + msToken + ")").WillReturnResult(oneRow)
	mock.ExpectCommit()
	expectPostgresUnlock(mock)

	migrator := migratorFor(db, migrasql.PostgresLock, testMigrations()[:1])
	migrator.Table, migrator.Schema = "history", "app"
	if _, err := migrator.Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{}); err != nil {
		t.Fatalf("Exec() error = %v", err)
	}
	finish(t, db, mock, false)
}

type sourceFunc func() ([]*migrasql.Migration, error)

func (f sourceFunc) Load(context.Context) ([]*migrasql.Migration, error) { return f() }

func TestSortsCustomSource(t *testing.T) {
	db, mock := newMock(t)
	expectPostgresLock(mock)
	mock.ExpectQuery(probeHistory).WillReturnError(errNoTable)
	expectPostgresUnlock(mock)

	migrator := migratorFor(db, migrasql.PostgresLock, nil)
	migrator.Source = sourceFunc(func() ([]*migrasql.Migration, error) {
		migrations := testMigrations()
		slices.Reverse(migrations)
		return migrations, nil
	})
	planned, err := migrator.Plan(t.Context(), migrasql.Up, migrasql.ExecOptions{})
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	if got, want := ids(planned), []string{"0001_a", "0002_b", "0003_c"}; !slices.Equal(got, want) {
		t.Errorf("Plan() = %q, want %q", got, want)
	}
	finish(t, db, mock, false)
}

func TestConfigErrors(t *testing.T) {
	db, mock := newMock(t)
	closed := sql.OpenDB(&mockConnector{})
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	source := &migrasql.MemoryMigrationSource{}
	cases := []struct {
		name     string
		migrator *migrasql.Migrator
		wantErr  string
	}{
		{name: "no DB", migrator: &migrasql.Migrator{Source: source}, wantErr: "no DB"},
		{name: "no Source", migrator: &migrasql.Migrator{DB: db}, wantErr: "no Source"},
		{name: "invalid Table", migrator: &migrasql.Migrator{DB: db, Source: source, Table: "History"}, wantErr: `Table "History" must be lowercase`},
		{name: "invalid Schema", migrator: &migrasql.Migrator{DB: db, Source: source, Schema: "my-app"}, wantErr: `Schema "my-app" must be lowercase`},
		{
			name: "source error",
			migrator: &migrasql.Migrator{DB: db, Source: sourceFunc(func() ([]*migrasql.Migration, error) {
				return nil, errors.New("broken source")
			})},
			wantErr: "broken source",
		}, {
			name: "invalid source",
			migrator: &migrasql.Migrator{DB: db, Source: sourceFunc(func() ([]*migrasql.Migration, error) {
				return []*migrasql.Migration{{ID: "1_a"}, {ID: "1_a"}}, nil
			})},
			wantErr: `duplicate migration ID "1_a"`,
		}, {
			name: "invalid ID",
			migrator: &migrasql.Migrator{DB: db, Source: sourceFunc(func() ([]*migrasql.Migration, error) {
				return []*migrasql.Migration{{ID: "1_o'brien"}}, nil
			})},
			wantErr: `migration ID "1_o'brien" contains`,
		},
		{name: "closed DB", migrator: &migrasql.Migrator{DB: closed, Source: source}, wantErr: "migrasql: sql: database is closed"},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.migrator.Status(t.Context()); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Status() error = %v, want it to contain %q", err, tt.wantErr)
			}
			if _, err := tt.migrator.Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{}); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Exec() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
	finish(t, db, mock, false)
}

func TestMarkUp(t *testing.T) {
	db, mock := newMock(t)
	expectPostgresSession(mock, pgxmock.NewRows(historyCol))
	mock.ExpectBegin()
	mock.ExpectExec(markHistory(testMigration("0001_a"))).WillReturnResult(oneRow)
	mock.ExpectCommit()
	mock.ExpectBegin()
	mock.ExpectExec(markHistory(testMigration("0002_b"))).WillReturnResult(oneRow)
	mock.ExpectCommit()
	expectPostgresUnlock(mock)

	done, err := migratorFor(db, migrasql.PostgresLock, testMigrations()).Mark(t.Context(), migrasql.Up, migrasql.ExecOptions{Target: "0002_b"})
	if err != nil {
		t.Fatalf("Mark() error = %v", err)
	}
	if got, want := ids(done), []string{"0001_a", "0002_b"}; !slices.Equal(got, want) {
		t.Errorf("Mark() = %q, want %q", got, want)
	}
	finish(t, db, mock, false)
}

func TestEvents(t *testing.T) {
	db, mock := newMock(t)
	expectPostgresSession(mock, pgxmock.NewRows(historyCol).AddRow("0001_a", appliedAt(testNow), editedChecksum, nil))
	mock.ExpectExec("CREATE INDEX CONCURRENTLY b ON a (id)").WillReturnResult(noRows)
	mock.ExpectExec(insertHistory(testMigration("0002_b"))).WillReturnResult(oneRow)
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO a VALUES (1)").WillReturnError(errForced)
	mock.ExpectRollback()
	expectPostgresUnlock(mock)
	mock.ExpectClose()

	var got []string
	migrator := migratorFor(db, migrasql.PostgresLock, testMigrations())
	migrator.OnEvent = func(event migrasql.Event) {
		got = append(got, describeEvent(event))
		if (event.Kind == migrasql.EventFailed) != (event.Err != nil) {
			t.Errorf("event %s has Err = %v", event.Kind, event.Err)
		}
		if event.Marked {
			t.Errorf("event %s is marked, want Exec events", event.Kind)
		}
		if event.Kind == migrasql.EventStatement && event.Line != 0 {
			t.Errorf("statement event has Line = %d, want 0 for a migration built in Go", event.Line)
		}
	}
	done, err := migrator.Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{})
	if !errors.Is(err, errForced) {
		t.Fatalf("Exec() error = %v, want %v", err, errForced)
	}
	if applied, want := ids(done), []string{"0002_b"}; !slices.Equal(applied, want) {
		t.Errorf("Exec() = %q, want %q", applied, want)
	}
	want := []string{
		"lock waiting",
		"locked",
		"changed up 0001_a",
		"started up 0002_b",
		"statement up 0002_b 1 of 1: CREATE INDEX CONCURRENTLY b ON a (id)",
		"completed up 0002_b",
		"started up 0003_c",
		"failed up 0003_c",
	}
	if !slices.Equal(got, want) {
		t.Errorf("events = %q, want %q", got, want)
	}
	finish(t, db, mock, true)
}

// describeEvent formats an event for comparing event sequences.
func describeEvent(event migrasql.Event) string {
	if event.Migration == nil {
		return event.Kind.String()
	}
	text := event.Kind.String() + " " + event.Direction.String() + " " + event.Migration.ID
	if event.Kind == migrasql.EventStatement {
		text += fmt.Sprintf(" %d of %d: %s", event.Statement, event.Statements, event.SQL)
	}
	return text
}

// TestMissingEvents checks that Exec and Mark report each applied migration
// which AllowMissing lets them ignore, sorted by ID, before anything runs.
func TestMissingEvents(t *testing.T) {
	history := func() *pgxmock.Rows {
		return pgxmock.NewRows(historyCol).
			AddRow("0001_a", appliedAt(testNow), nil, nil).
			AddRow("0009_newer", appliedAt(testNow.Add(time.Minute)), nil, nil).
			AddRow("0000_gone", appliedAt(testNow.Add(2*time.Minute)), nil, nil)
	}
	newMigrator := func(db *sql.DB, events *[]string) *migrasql.Migrator {
		migrator := migratorFor(db, nil, testMigrations()[:2])
		migrator.AllowMissing = true
		migrator.OnEvent = func(event migrasql.Event) { *events = append(*events, describeEvent(event)) }
		return migrator
	}

	t.Run("exec up", func(t *testing.T) {
		db, mock := newMock(t)
		mock.ExpectExec(createHistory).WillReturnResult(noRows)
		mock.ExpectQuery(selectHistory).WillReturnRows(history())
		mock.ExpectExec("CREATE INDEX CONCURRENTLY b ON a (id)").WillReturnResult(noRows)
		mock.ExpectExec(insertHistory(testMigration("0002_b"))).WillReturnResult(oneRow)
		mock.ExpectClose()

		var events []string
		if _, err := newMigrator(db, &events).Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{}); err != nil {
			t.Fatalf("Exec() error = %v", err)
		}
		want := []string{"missing up 0000_gone", "missing up 0009_newer", "started up 0002_b", "statement up 0002_b 1 of 1: CREATE INDEX CONCURRENTLY b ON a (id)", "completed up 0002_b"}
		if !slices.Equal(events, want) {
			t.Errorf("events = %q, want %q", events, want)
		}
		finish(t, db, mock, true)
	})

	t.Run("mark down removes the record of a missing migration", func(t *testing.T) {
		db, mock := newMock(t)
		mock.ExpectExec(createHistory).WillReturnResult(noRows)
		mock.ExpectQuery(selectHistory).WillReturnRows(history())
		mock.ExpectBegin()
		mock.ExpectExec(deleteHistory("0000_gone")).WillReturnResult(oneRow)
		mock.ExpectCommit()

		var events []string
		if _, err := newMigrator(db, &events).Mark(t.Context(), migrasql.Down, migrasql.ExecOptions{}); err != nil {
			t.Fatalf("Mark() error = %v", err)
		}
		want := []string{"missing down 0000_gone", "missing down 0009_newer", "started down 0000_gone", "completed down 0000_gone"}
		if !slices.Equal(events, want) {
			t.Errorf("events = %q, want %q", events, want)
		}
		finish(t, db, mock, false)
	})
}

// TestLockEvents checks that every call which takes the lock reports the wait
// and how long it took, and that nothing is reported without a lock.
func TestLockEvents(t *testing.T) {
	t.Run("status waits for the lock", func(t *testing.T) {
		db, mock := newMock(t)
		expectCurrentSchema(mock)
		mock.ExpectExec(pgLock).WithArgs(int64Arg{}).WillReturnResult(noRows).WillDelayFor(30 * time.Millisecond)
		mock.ExpectQuery(probeHistory).WillReturnError(errNoTable)
		expectPostgresUnlock(mock)

		var events []migrasql.Event
		migrator := migratorFor(db, migrasql.PostgresLock, testMigrations())
		migrator.OnEvent = func(event migrasql.Event) { events = append(events, event) }
		if _, err := migrator.Status(t.Context()); err != nil {
			t.Fatalf("Status() error = %v", err)
		}
		if len(events) != 2 || events[0].Kind != migrasql.EventLockWaiting || events[1].Kind != migrasql.EventLocked {
			t.Fatalf("events = %v, want lock waiting then locked", events)
		}
		if events[1].Duration < 30*time.Millisecond {
			t.Errorf("locked after %s, want at least the 30ms wait", events[1].Duration)
		}
		finish(t, db, mock, false)
	})

	t.Run("without a lock", func(t *testing.T) {
		db, mock := newMock(t)
		mock.ExpectExec(createHistory).WillReturnResult(noRows)
		mock.ExpectQuery(selectHistory).WillReturnRows(pgxmock.NewRows(historyCol))
		mock.ExpectBegin()
		mock.ExpectExec("CREATE TABLE a (id int)").WillReturnResult(noRows)
		mock.ExpectExec(insertHistory(testMigration("0001_a"))).WillReturnResult(oneRow)
		mock.ExpectCommit()

		var got []string
		migrator := migratorFor(db, nil, testMigrations()[:1])
		migrator.OnEvent = func(event migrasql.Event) { got = append(got, describeEvent(event)) }
		if _, err := migrator.Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{}); err != nil {
			t.Fatalf("Exec() error = %v", err)
		}
		want := []string{"started up 0001_a", "statement up 0001_a 1 of 1: CREATE TABLE a (id int)", "completed up 0001_a"}
		if !slices.Equal(got, want) {
			t.Errorf("events = %q, want %q", got, want)
		}
		finish(t, db, mock, false)
	})
}

// TestNoTransactionClosesConnection checks that a connection which ran a
// notransaction migration is closed after the lock is released, so session
// state from the migration never reaches the pool, unless ReuseConnection is
// set. Migrations which all run in transactions keep the connection pooled.
func TestNoTransactionClosesConnection(t *testing.T) {
	cases := []struct {
		name      string
		lock      migrasql.LockFunc
		reuse     bool
		discarded bool
	}{
		{name: "closed", lock: migrasql.PostgresLock, discarded: true},
		{name: "closed without a lock", discarded: true},
		{name: "reused", lock: migrasql.PostgresLock, reuse: true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			db, mock := newMock(t)
			if tt.lock != nil {
				expectPostgresLock(mock)
			}
			mock.ExpectExec(createHistory).WillReturnResult(noRows)
			mock.ExpectQuery(selectHistory).WillReturnRows(pgxmock.NewRows(historyCol))
			mock.ExpectExec("CREATE INDEX CONCURRENTLY b ON a (id)").WillReturnResult(noRows)
			mock.ExpectExec(insertHistory(testMigration("0002_b"))).WillReturnResult(oneRow)
			if tt.lock != nil {
				expectPostgresUnlock(mock)
			}
			if tt.discarded {
				mock.ExpectClose()
			}

			migrator := migratorFor(db, tt.lock, testMigrations()[1:2])
			migrator.ReuseConnection = tt.reuse
			if _, err := migrator.Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{}); err != nil {
				t.Fatalf("Exec() error = %v", err)
			}
			finish(t, db, mock, tt.discarded)
		})
	}
}

// TestRejectChanged checks that RejectChanged stops Plan and Exec before any
// statement runs or any migration event is reported, while Mark can still
// remove the record of the changed migration.
func TestRejectChanged(t *testing.T) {
	history := func() *pgxmock.Rows {
		return pgxmock.NewRows(historyCol).AddRow("0001_a", appliedAt(testNow), editedChecksum, nil)
	}
	const wantErr = `applied migration "0001_a" was changed after being applied`
	newMigrator := func(db *sql.DB, events *[]string) *migrasql.Migrator {
		migrator := migratorFor(db, migrasql.PostgresLock, testMigrations())
		migrator.RejectChanged = true
		migrator.OnEvent = func(event migrasql.Event) {
			*events = append(*events, describeEvent(event))
		}
		return migrator
	}

	t.Run("exec", func(t *testing.T) {
		db, mock := newMock(t)
		expectPostgresSession(mock, history())
		expectPostgresUnlock(mock)

		var events []string
		done, err := newMigrator(db, &events).Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{})
		if !errors.Is(err, migrasql.ErrChanged) || !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("Exec() error = %v, want %q", err, wantErr)
		}
		if want := []string{"lock waiting", "locked"}; len(done) != 0 || !slices.Equal(events, want) {
			t.Errorf("Exec() = %q with events %q, want nothing run and only %q", ids(done), events, want)
		}
		finish(t, db, mock, false)
	})

	t.Run("mark", func(t *testing.T) {
		db, mock := newMock(t)
		expectPostgresSession(mock, history())
		mock.ExpectBegin()
		mock.ExpectExec(deleteHistory("0001_a")).WillReturnResult(oneRow)
		mock.ExpectCommit()
		expectPostgresUnlock(mock)

		var events []string
		done, err := newMigrator(db, &events).Mark(t.Context(), migrasql.Down, migrasql.ExecOptions{})
		if err != nil {
			t.Fatalf("Mark() error = %v", err)
		}
		if got, want := ids(done), []string{"0001_a"}; !slices.Equal(got, want) {
			t.Errorf("Mark() = %q, want %q", got, want)
		}
		if want := []string{"lock waiting", "locked", "changed down 0001_a", "started down 0001_a", "completed down 0001_a"}; !slices.Equal(events, want) {
			t.Errorf("events = %q, want %q", events, want)
		}
		finish(t, db, mock, false)
	})
}

// TestStatementLines checks that a migration read from a file reports the
// line of each statement, in the event for a statement which runs and in the
// error for one which fails.
func TestStatementLines(t *testing.T) {
	source := &migrasql.DirMigrationSource{Dir: "../testdata/migrations"}
	migrations, err := source.Load(t.Context())
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	db, mock := newMock(t)
	expectPostgresSession(mock, pgxmock.NewRows(historyCol))
	mock.ExpectBegin()
	mock.ExpectExec("CREATE TABLE users ( id bigint PRIMARY KEY, name text NOT NULL )").WillReturnResult(noRows)
	mock.ExpectExec(insertHistory(migrations[0])).WillReturnResult(oneRow)
	mock.ExpectCommit()
	mock.ExpectExec("CREATE INDEX CONCURRENTLY users_name_idx ON users (name)").WillReturnError(errForced)
	mock.ExpectClose()

	var lines []int
	migrator := &migrasql.Migrator{
		DB:     db,
		Lock:   migrasql.PostgresLock,
		Source: source,
		OnEvent: func(event migrasql.Event) {
			if event.Kind == migrasql.EventStatement {
				lines = append(lines, event.Line)
			}
		},
	}
	done, err := migrator.Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{})
	if err == nil || !strings.Contains(err.Error(), "up 002_index_users.sql: statement 1 of 1 on line 2:") {
		t.Fatalf("Exec() error = %v, want the statement's line", err)
	}
	if got, want := ids(done), []string{"001_create_users.sql"}; !slices.Equal(got, want) {
		t.Errorf("Exec() = %q, want %q", got, want)
	}
	if want := []int{2}; !slices.Equal(lines, want) {
		t.Errorf("statement event lines = %v, want %v", lines, want)
	}
	finish(t, db, mock, true)
}
