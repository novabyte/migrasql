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

package tests

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/novabyte/migrasql"
	"github.com/pashagolub/pgxmock/v4"
)

const (
	pgLock   = "SELECT pg_advisory_lock($1)"
	pgUnlock = "SELECT pg_advisory_unlock($1)"

	createHistory = "CREATE TABLE IF NOT EXISTS migrasql_migrations (id VARCHAR(191) NOT NULL PRIMARY KEY, applied_at VARCHAR(32) NOT NULL, checksum VARCHAR(64))"
	probeHistory  = "SELECT id, applied_at, checksum FROM migrasql_migrations WHERE 1 = 0"
	selectHistory = "SELECT id, applied_at, checksum FROM migrasql_migrations"

	appliedAtLayout = "2006-01-02T15:04:05.000000Z"
	// nowToken in an expected statement matches an applied_at value for the
	// current time, which the test cannot know in advance.
	nowToken = "{now}"
)

var (
	testNow    = time.Date(2026, 3, 12, 12, 0, 0, 0, time.UTC)
	errForced  = errors.New("forced failure")
	errNoTable = errors.New(`relation "migrasql_migrations" does not exist`)
	noRows     = pgxmock.NewResult("EXEC", 0)
	oneRow     = pgxmock.NewResult("EXEC", 1)
	historyCol = []string{"id", "applied_at", "checksum"}
)

func insertHistory(migration *migrasql.Migration) string {
	return "INSERT INTO migrasql_migrations (id, applied_at, checksum) VALUES ('" + migration.ID + "', '" + nowToken + "', '" + migration.Checksum() + "')"
}

func deleteHistory(id string) string {
	return "DELETE FROM migrasql_migrations WHERE id = '" + id + "'"
}

func appliedAt(t time.Time) string {
	return t.UTC().Format(appliedAtLayout)
}

// matchQuery compares statements exactly, except that nowToken in the
// expected statement matches an applied_at value within a minute of now.
var matchQuery = pgxmock.QueryMatcherFunc(func(expected, actual string) error {
	pattern := regexp.QuoteMeta(expected)
	pattern = strings.ReplaceAll(pattern, regexp.QuoteMeta(nowToken), `([0-9T:.Z-]+)`)
	match := regexp.MustCompile("^" + pattern + "$").FindStringSubmatch(actual)
	if match == nil {
		return fmt.Errorf("actual sql %q does not match expected %q", actual, expected)
	}
	for _, stamp := range match[1:] {
		if t, err := time.Parse(appliedAtLayout, stamp); err != nil || time.Since(t).Abs() >= time.Minute {
			return fmt.Errorf("actual sql %q has applied_at %q, want the current time as %s", actual, stamp, appliedAtLayout)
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

func expectPostgresLock(mock pgxmock.PgxConnIface) {
	mock.ExpectExec(pgLock).WithArgs(int64Arg{}).WillReturnResult(noRows)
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
		AddRow("0001_a", appliedAt(testNow), nil).
		AddRow("0003_c", appliedAt(testNow.Add(2*time.Minute)), nil).
		AddRow("0002_b", appliedAt(testNow.Add(time.Minute)), nil))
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

// TestExecDownLeavesPendingMigrations checks that Down only rolls back applied
// migrations. A pending migration between applied ones must not have its Up
// statements run, and its history must not change. The ordered expectations
// fail on any statement for 0002_b.
func TestExecDownLeavesPendingMigrations(t *testing.T) {
	cases := []struct {
		name string
		opts migrasql.ExecOptions
		want []string
	}{
		{name: "max", opts: migrasql.ExecOptions{Max: 1}, want: []string{"0003_c"}},
		{name: "target", opts: migrasql.ExecOptions{Target: "0001_a"}, want: []string{"0003_c"}},
		{name: "all", want: []string{"0003_c", "0001_a"}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			db, mock := newMock(t)
			expectPostgresSession(mock, pgxmock.NewRows(historyCol).
				AddRow("0001_a", appliedAt(testNow), nil).
				AddRow("0003_c", appliedAt(testNow.Add(time.Minute)), nil))
			mock.ExpectBegin()
			mock.ExpectExec("DELETE FROM a").WillReturnResult(oneRow)
			mock.ExpectExec(deleteHistory("0003_c")).WillReturnResult(oneRow)
			mock.ExpectCommit()
			if slices.Contains(tt.want, "0001_a") {
				mock.ExpectBegin()
				mock.ExpectExec("DROP TABLE a").WillReturnResult(noRows)
				mock.ExpectExec(deleteHistory("0001_a")).WillReturnResult(oneRow)
				mock.ExpectCommit()
			}
			expectPostgresUnlock(mock)

			done, err := migratorFor(db, migrasql.PostgresLock, testMigrations()).Exec(t.Context(), migrasql.Down, tt.opts)
			if err != nil {
				t.Fatalf("Exec() error = %v", err)
			}
			if got := ids(done); !slices.Equal(got, tt.want) {
				t.Errorf("Exec() = %q, want %q", got, tt.want)
			}
			finish(t, db, mock, false)
		})
	}
}

func TestExecDownToLastApplied(t *testing.T) {
	db, mock := newMock(t)
	expectPostgresSession(mock, pgxmock.NewRows(historyCol).
		AddRow("0001_a", appliedAt(testNow), nil).
		AddRow("0002_b", appliedAt(testNow.Add(time.Minute)), nil))
	expectPostgresUnlock(mock)

	done, err := migratorFor(db, migrasql.PostgresLock, testMigrations()).Exec(t.Context(), migrasql.Down, migrasql.ExecOptions{Target: "0002_b"})
	if err != nil {
		t.Fatalf("Exec() error = %v", err)
	}
	if len(done) != 0 {
		t.Errorf("Exec() = %q, want nothing rolled back", ids(done))
	}
	finish(t, db, mock, false)
}

func TestExecDirMigrationSource(t *testing.T) {
	source := &migrasql.DirMigrationSource{Dir: "../testdata/migrations"}
	migrations, err := source.GetMigrations()
	if err != nil {
		t.Fatalf("GetMigrations() error = %v", err)
	}
	db, mock := newMock(t)
	expectPostgresSession(mock, pgxmock.NewRows(historyCol))
	mock.ExpectBegin()
	mock.ExpectExec("CREATE TABLE users ( id bigint PRIMARY KEY, name text NOT NULL )").WillReturnResult(noRows)
	mock.ExpectExec(insertHistory(migrations[0])).WillReturnResult(oneRow)
	mock.ExpectCommit()
	expectPostgresUnlock(mock)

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
	done, err := migrator.Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{Max: 1})
	if err != nil {
		t.Fatalf("Exec() error = %v", err)
	}
	if got, want := ids(done), []string{"001_create_users.sql"}; !slices.Equal(got, want) {
		t.Errorf("Exec() = %q, want %q", got, want)
	}
	if want := []int{2}; !slices.Equal(lines, want) {
		t.Errorf("statement event lines = %v, want %v", lines, want)
	}
	finish(t, db, mock, false)
}

func TestStatusWithoutHistoryTable(t *testing.T) {
	db, mock := newMock(t)
	expectPostgresLock(mock)
	mock.ExpectQuery(probeHistory).WillReturnError(errNoTable)
	expectPostgresUnlock(mock)

	statuses, err := migratorFor(db, migrasql.PostgresLock, testMigrations()).Status(t.Context())
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	if len(statuses) != 3 {
		t.Fatalf("Status() returned %d entries, want 3", len(statuses))
	}
	for _, status := range statuses {
		if status.State != migrasql.Pending {
			t.Errorf("Status() %s is %s, want pending", status.ID, status.State)
		}
	}
	finish(t, db, mock, false)
}

func TestStatusCancelledDuringProbe(t *testing.T) {
	db, mock := newMock(t)
	expectPostgresLock(mock)
	mock.ExpectQuery(probeHistory).WillReturnRows(pgxmock.NewRows(historyCol)).WillDelayFor(time.Minute)
	expectPostgresUnlock(mock)

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	statuses, err := migratorFor(db, migrasql.PostgresLock, testMigrations()).Status(ctx)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "check history table") {
		t.Fatalf("Status() = %d entries, error = %v, want the check cancelled", len(statuses), err)
	}
	finish(t, db, mock, false)
}

func TestStatus(t *testing.T) {
	cases := []struct {
		name      string
		appliedAt any
		checksum  any
	}{
		{name: "string", appliedAt: appliedAt(testNow), checksum: testMigration("0001_a").Checksum()},
		{name: "bytes", appliedAt: []byte(appliedAt(testNow)), checksum: []byte(testMigration("0001_a").Checksum())},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			db, mock := newMock(t)
			expectPostgresLock(mock)
			mock.ExpectQuery(probeHistory).WillReturnRows(pgxmock.NewRows(historyCol))
			mock.ExpectQuery(selectHistory).WillReturnRows(pgxmock.NewRows(historyCol).
				AddRow("0000_gone", tt.appliedAt, nil).
				AddRow("0001_a", tt.appliedAt, tt.checksum).
				AddRow("0002_b", tt.appliedAt, tt.checksum))
			expectPostgresUnlock(mock)

			got, err := migratorFor(db, migrasql.PostgresLock, testMigrations()).Status(t.Context())
			if err != nil {
				t.Fatalf("Status() error = %v", err)
			}
			want := []struct {
				id      string
				state   migrasql.MigrationState
				applied bool
				changed bool
			}{
				{"0000_gone", migrasql.Missing, true, false},
				{"0001_a", migrasql.Applied, true, false},
				{"0002_b", migrasql.Applied, true, true},
				{"0003_c", migrasql.Pending, false, false},
			}
			if len(got) != len(want) {
				t.Fatalf("Status() returned %d entries, want %d", len(got), len(want))
			}
			for i, w := range want {
				g := got[i]
				if g.ID != w.id || g.State != w.state || g.AppliedAt.Equal(testNow) != w.applied || g.Changed != w.changed {
					t.Errorf("Status()[%d] = {%s %s %v changed=%t}, want {%s %s applied=%v changed=%t}", i, g.ID, g.State, g.AppliedAt, g.Changed, w.id, w.state, w.applied, w.changed)
				}
			}
			finish(t, db, mock, false)
		})
	}
}

func TestPlanIsReadOnly(t *testing.T) {
	db, mock := newMock(t)
	expectPostgresLock(mock)
	mock.ExpectQuery(probeHistory).WillReturnRows(pgxmock.NewRows(historyCol))
	mock.ExpectQuery(selectHistory).WillReturnRows(pgxmock.NewRows(historyCol).AddRow("0001_a", appliedAt(testNow), nil))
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
	mock.ExpectQuery(selectHistory).WillReturnRows(pgxmock.NewRows(historyCol).AddRow("0001_a", "2026-03-12 12:00:00", nil))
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
			name: "lock",
			expect: func(mock pgxmock.PgxConnIface) {
				mock.ExpectExec(pgLock).WithArgs(int64Arg{}).WillReturnError(errForced)
				mock.ExpectClose()
			},
			wantErr:   []string{"migrasql: lock:"},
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

			done, err := migratorFor(db, migrasql.PostgresLock, tt.migrations).Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{})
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

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err := migratorFor(db, migrasql.PostgresLock, nil).Exec(ctx, migrasql.Up, migrasql.ExecOptions{})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Exec() error = %v, want the query cancelled", err)
	}
	if strings.Contains(err.Error(), "unlock") {
		t.Errorf("Exec() error = %q, want the unlock to succeed", err)
	}
	finish(t, db, mock, false)
}

func TestMySQLLock(t *testing.T) {
	expectLock := func(mock pgxmock.PgxConnIface, result int64) {
		mock.ExpectQuery("SELECT DATABASE()").WillReturnRows(pgxmock.NewRows([]string{"DATABASE()"}).AddRow("app"))
		mock.ExpectQuery("SELECT GET_LOCK(?, ?)").WithArgs(lockNameArg{}, 365*24*60*60).WillReturnRows(pgxmock.NewRows([]string{"GET_LOCK"}).AddRow(result))
	}
	expectUnlock := func(mock pgxmock.PgxConnIface) {
		mock.ExpectQuery("SELECT RELEASE_LOCK(?)").WithArgs(lockNameArg{}).WillReturnRows(pgxmock.NewRows([]string{"RELEASE_LOCK"}).AddRow(int64(1)))
	}

	t.Run("exec", func(t *testing.T) {
		db, mock := newMock(t)
		expectLock(mock, 1)
		mock.ExpectExec(createHistory).WillReturnResult(noRows)
		mock.ExpectQuery(selectHistory).WillReturnRows(pgxmock.NewRows(historyCol))
		mock.ExpectBegin()
		mock.ExpectExec("CREATE TABLE a (id int)").WillReturnResult(noRows)
		mock.ExpectExec(insertHistory(testMigration("0001_a"))).WillReturnResult(oneRow)
		mock.ExpectCommit()
		expectUnlock(mock)

		if _, err := migratorFor(db, migrasql.MySQLLock, testMigrations()[:1]).Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{}); err != nil {
			t.Fatalf("Exec() error = %v", err)
		}
		finish(t, db, mock, false)
	})

	t.Run("schema skips the current database", func(t *testing.T) {
		db, mock := newMock(t)
		mock.ExpectQuery("SELECT GET_LOCK(?, ?)").WithArgs(lockNameArg{}, 365*24*60*60).WillReturnRows(pgxmock.NewRows([]string{"GET_LOCK"}).AddRow(int64(1)))
		mock.ExpectQuery("SELECT id, applied_at, checksum FROM app.migrasql_migrations WHERE 1 = 0").WillReturnError(errNoTable)
		expectUnlock(mock)

		migrator := migratorFor(db, migrasql.MySQLLock, testMigrations())
		migrator.Schema = "app"
		if _, err := migrator.Status(t.Context()); err != nil {
			t.Fatalf("Status() error = %v", err)
		}
		finish(t, db, mock, false)
	})

	t.Run("lock not acquired", func(t *testing.T) {
		db, mock := newMock(t)
		expectLock(mock, 0)
		mock.ExpectClose()

		_, err := migratorFor(db, migrasql.MySQLLock, testMigrations()).Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{})
		if err == nil || !strings.Contains(err.Error(), "did not acquire the lock") {
			t.Fatalf("Exec() error = %v, want the lock not acquired", err)
		}
		finish(t, db, mock, true)
	})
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

	t.Run("sqlite has no lock", func(t *testing.T) {
		db, mock := newMock(t)
		mock.ExpectQuery("SELECT version()").WillReturnError(noFunction)
		mock.ExpectQuery("SELECT sqlite_version()").WillReturnRows(pgxmock.NewRows([]string{"sqlite_version()"}).AddRow("3.46.0"))
		mock.ExpectQuery(probeHistory).WillReturnError(errNoTable)

		var events []string
		migrator := migratorFor(db, migrasql.AutoLock, testMigrations())
		migrator.OnEvent = func(event migrasql.Event) { events = append(events, event.Kind.String()) }
		if _, err := migrator.Status(t.Context()); err != nil {
			t.Fatalf("Status() error = %v", err)
		}
		if want := []string{"lock waiting", "locked"}; !slices.Equal(events, want) {
			t.Errorf("events = %q, want %q", events, want)
		}
		finish(t, db, mock, false)
	})

	t.Run("unknown database", func(t *testing.T) {
		db, mock := newMock(t)
		mock.ExpectQuery("SELECT version()").WillReturnRows(versionRows("CockroachDB CCL v24.1.0"))
		mock.ExpectClose()

		_, err := migratorFor(db, migrasql.AutoLock, testMigrations()).Status(t.Context())
		if err == nil || !strings.Contains(err.Error(), `migrasql: lock: cannot choose a lock for this database, version() is "CockroachDB CCL v24.1.0"`) {
			t.Fatalf("Status() error = %v, want no lock chosen", err)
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
}

func TestWithoutLock(t *testing.T) {
	t.Run("exec", func(t *testing.T) {
		db, mock := newMock(t)
		mock.ExpectExec(createHistory).WillReturnResult(noRows)
		mock.ExpectQuery(selectHistory).WillReturnRows(pgxmock.NewRows(historyCol))
		mock.ExpectBegin()
		mock.ExpectExec("CREATE TABLE a (id int)").WillReturnResult(noRows)
		mock.ExpectExec(insertHistory(testMigration("0001_a"))).WillReturnResult(oneRow)
		mock.ExpectCommit()

		if _, err := migratorFor(db, nil, testMigrations()[:1]).Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{}); err != nil {
			t.Fatalf("Exec() error = %v", err)
		}
		finish(t, db, mock, false)
	})

	t.Run("status without history table", func(t *testing.T) {
		db, mock := newMock(t)
		mock.ExpectQuery(probeHistory).WillReturnError(errors.New("no such table: migrasql_migrations"))

		if _, err := migratorFor(db, nil, testMigrations()).Status(t.Context()); err != nil {
			t.Fatalf("Status() error = %v", err)
		}
		finish(t, db, mock, false)
	})
}

func TestTableAndSchema(t *testing.T) {
	db, mock := newMock(t)
	expectPostgresLock(mock)
	mock.ExpectExec("CREATE TABLE IF NOT EXISTS app.history (id VARCHAR(191) NOT NULL PRIMARY KEY, applied_at VARCHAR(32) NOT NULL, checksum VARCHAR(64))").WillReturnResult(noRows)
	mock.ExpectQuery("SELECT id, applied_at, checksum FROM app.history").WillReturnRows(pgxmock.NewRows(historyCol))
	mock.ExpectBegin()
	mock.ExpectExec("CREATE TABLE a (id int)").WillReturnResult(noRows)
	mock.ExpectExec("INSERT INTO app.history (id, applied_at, checksum) VALUES ('0001_a', '" + nowToken + "', '" + testMigration("0001_a").Checksum() + "')").WillReturnResult(oneRow)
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

func (f sourceFunc) GetMigrations() ([]*migrasql.Migration, error) { return f() }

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

func TestMark(t *testing.T) {
	t.Run("up records without running statements", func(t *testing.T) {
		db, mock := newMock(t)
		expectPostgresSession(mock, pgxmock.NewRows(historyCol))
		mock.ExpectBegin()
		mock.ExpectExec(insertHistory(testMigration("0001_a"))).WillReturnResult(oneRow)
		mock.ExpectCommit()
		mock.ExpectBegin()
		mock.ExpectExec(insertHistory(testMigration("0002_b"))).WillReturnResult(oneRow)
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
	})

	t.Run("down removes records of migrations without down statements", func(t *testing.T) {
		migrations := testMigrations()
		migrations[0].DownStatements = nil
		db, mock := newMock(t)
		expectPostgresSession(mock, pgxmock.NewRows(historyCol).AddRow("0001_a", appliedAt(testNow), nil))
		mock.ExpectBegin()
		mock.ExpectExec(deleteHistory("0001_a")).WillReturnResult(oneRow)
		mock.ExpectCommit()
		expectPostgresUnlock(mock)

		done, err := migratorFor(db, migrasql.PostgresLock, migrations).Mark(t.Context(), migrasql.Down, migrasql.ExecOptions{})
		if err != nil {
			t.Fatalf("Mark() error = %v", err)
		}
		if got, want := ids(done), []string{"0001_a"}; !slices.Equal(got, want) {
			t.Errorf("Mark() = %q, want %q", got, want)
		}
		finish(t, db, mock, false)
	})
}

func TestExecDownWithoutDownStatements(t *testing.T) {
	migrations := testMigrations()
	migrations[0].DownStatements = nil
	history := func() *pgxmock.Rows {
		return pgxmock.NewRows(historyCol).AddRow("0001_a", appliedAt(testNow), nil)
	}

	t.Run("error", func(t *testing.T) {
		db, mock := newMock(t)
		expectPostgresSession(mock, history())
		expectPostgresUnlock(mock)

		_, err := migratorFor(db, migrasql.PostgresLock, migrations).Exec(t.Context(), migrasql.Down, migrasql.ExecOptions{Max: 1})
		if err == nil || !strings.Contains(err.Error(), `migration "0001_a" has no Down statements`) {
			t.Fatalf("Exec() error = %v, want no Down statements", err)
		}
		finish(t, db, mock, false)
	})

	t.Run("allowed", func(t *testing.T) {
		db, mock := newMock(t)
		expectPostgresSession(mock, history())
		mock.ExpectBegin()
		mock.ExpectExec(deleteHistory("0001_a")).WillReturnResult(oneRow)
		mock.ExpectCommit()
		expectPostgresUnlock(mock)

		migrator := migratorFor(db, migrasql.PostgresLock, migrations)
		migrator.AllowNoDown = true
		if _, err := migrator.Exec(t.Context(), migrasql.Down, migrasql.ExecOptions{Max: 1}); err != nil {
			t.Fatalf("Exec() error = %v", err)
		}
		finish(t, db, mock, false)
	})
}

func TestEvents(t *testing.T) {
	db, mock := newMock(t)
	expectPostgresSession(mock, pgxmock.NewRows(historyCol).AddRow("0001_a", appliedAt(testNow), "edited"))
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
	if got, want := ids(done), []string{"0002_b"}; !slices.Equal(got, want) {
		t.Errorf("Exec() = %q, want %q", got, want)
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
		text += fmt.Sprintf(" %d of %d: %s", event.StatementNumber, event.Statements, event.Statement)
	}
	return text
}

// TestLockEvents checks that every call which takes the lock reports the wait
// and how long it took, and that nothing is reported without a lock.
func TestLockEvents(t *testing.T) {
	t.Run("status waits for the lock", func(t *testing.T) {
		db, mock := newMock(t)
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
		return pgxmock.NewRows(historyCol).AddRow("0001_a", appliedAt(testNow), "edited")
	}
	const wantErr = `applied migration "0001_a" was changed after it was applied`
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
		if err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("Exec() error = %v, want %q", err, wantErr)
		}
		if want := []string{"lock waiting", "locked"}; len(done) != 0 || !slices.Equal(events, want) {
			t.Errorf("Exec() = %q with events %q, want nothing run and only %q", ids(done), events, want)
		}
		finish(t, db, mock, false)
	})

	t.Run("plan", func(t *testing.T) {
		db, mock := newMock(t)
		expectPostgresLock(mock)
		mock.ExpectQuery(probeHistory).WillReturnRows(pgxmock.NewRows(historyCol))
		mock.ExpectQuery(selectHistory).WillReturnRows(history())
		expectPostgresUnlock(mock)

		var events []string
		if _, err := newMigrator(db, &events).Plan(t.Context(), migrasql.Up, migrasql.ExecOptions{}); err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("Plan() error = %v, want %q", err, wantErr)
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

func TestStatementErrorNamesLine(t *testing.T) {
	db, mock := newMock(t)
	expectPostgresSession(mock, pgxmock.NewRows(historyCol))
	mock.ExpectBegin()
	mock.ExpectExec("CREATE TABLE users ( id bigint PRIMARY KEY, name text NOT NULL )").WillReturnError(errForced)
	mock.ExpectRollback()
	expectPostgresUnlock(mock)

	migrator := &migrasql.Migrator{
		DB:     db,
		Lock:   migrasql.PostgresLock,
		Source: &migrasql.DirMigrationSource{Dir: "../testdata/migrations"},
	}
	_, err := migrator.Exec(t.Context(), migrasql.Up, migrasql.ExecOptions{Max: 1})
	if err == nil || !strings.Contains(err.Error(), "up 001_create_users.sql: statement 1 of 1 on line 2:") {
		t.Fatalf("Exec() error = %v, want the statement's line", err)
	}
	finish(t, db, mock, false)
}
