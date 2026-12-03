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
	"cmp"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// DefaultTable is the name of the history table when Migrator.Table is empty.
const DefaultTable = "migrasql_migrations"

// maxNameLength is the longest Table or Schema name, which is the identifier
// limit of PostgreSQL.
const maxNameLength = 63

// unlockTimeout limits how long releasing the lock may take. Unlocking ignores
// the caller's cancellation so the lock is not left held, so it needs its own
// limit in case the database stops responding.
const unlockTimeout = 30 * time.Second

// Migrator runs migrations from a source against a database and records the
// migrations which are applied in a history table.
//
// The history table is managed with SQL which PostgreSQL, MySQL, MariaDB and
// SQLite all accept, so a Migrator works with any database/sql driver for
// them. All work for one call happens on a single connection from DB. Exec
// creates the history table if it does not exist; Status and Plan only read
// it.
type Migrator struct {
	// DB is the database to migrate.
	DB *sql.DB
	// Source provides the migrations.
	Source MigrationSource
	// Lock, if set, is held for the whole of each Status, Plan and Exec
	// call, so Migrators with the same Schema and Table wait for each other.
	// Use PostgresLock or MySQLLock, or a LockFunc of your own. If Lock is
	// nil nothing is locked, so do not run two Migrators against the same
	// database at the same time. SQLite has no lock which lasts longer than
	// a transaction, so leave Lock nil for SQLite.
	Lock LockFunc
	// Table is the name of the history table. Empty means DefaultTable. It
	// is written into SQL without quotes, so it must be lowercase letters,
	// digits and underscores, start with a letter or underscore, be at most
	// 63 characters, and not be a reserved word.
	Table string
	// Schema, if set, is the schema which holds the history table: a schema
	// in PostgreSQL, a database in MySQL or an attached database in SQLite.
	// It must already exist, and has the same rules as Table.
	Schema string
	// AllowOutOfOrder, if true, lets Up apply a pending migration whose ID
	// sorts before an applied migration from the source, for example after
	// two branches which both add migrations are merged. Otherwise Up
	// returns an error.
	AllowOutOfOrder bool
	// AllowMissing, if true, lets Up and Down run when the history table
	// has applied migrations which the source does not have. Otherwise they
	// return an error. Down still fails if it needs to roll one back.
	AllowMissing bool
}

// ExecOptions limits which migrations Plan and Exec choose.
type ExecOptions struct {
	// Max, if above zero, is the most migrations to run.
	Max int
	// Target, if set, is the ID of the migration to stop at. Up applies
	// pending migrations up to and including Target. Down rolls back the
	// migrations applied after Target and leaves Target applied.
	Target string
}

// MigrationState is whether a migration has been applied.
type MigrationState int

const (
	// Pending means the migration is in the source but not applied.
	Pending MigrationState = iota
	// Applied means the migration is in the source and applied.
	Applied
	// Missing means the migration is applied but not in the source.
	Missing
)

// String returns the MigrationState as readable text.
func (s MigrationState) String() string {
	switch s {
	case Pending:
		return "pending"
	case Applied:
		return "applied"
	case Missing:
		return "missing"
	default:
		panic("unreachable")
	}
}

// MigrationStatus describes one migration in the source or the history table.
type MigrationStatus struct {
	// ID is the migration identifier.
	ID string
	// State is whether the migration is pending, applied or missing.
	State MigrationState
	// AppliedAt is when the migration was applied, or zero when it is
	// pending.
	AppliedAt time.Time
	// Migration is the migration from the source, or nil when it is missing.
	Migration *Migration
}

// Status returns every migration in the source and the history table, sorted
// by ID. It does not change the database. If the history table cannot be
// read, for example because it does not exist yet, every migration in the
// source is reported as pending.
func (m *Migrator) Status(ctx context.Context) ([]MigrationStatus, error) {
	var statuses []MigrationStatus
	err := m.session(ctx, false, func(s *session) error {
		statuses = s.statuses()
		return nil
	})
	return statuses, err
}

func (s *session) statuses() []MigrationStatus {
	statuses := make([]MigrationStatus, 0, len(s.migrations)+len(s.applied))
	known := make(map[string]bool, len(s.migrations))
	for _, migration := range s.migrations {
		known[migration.ID] = true
		status := MigrationStatus{ID: migration.ID, State: Pending, Migration: migration}
		if appliedAt, ok := s.applied[migration.ID]; ok {
			status.State, status.AppliedAt = Applied, appliedAt
		}
		statuses = append(statuses, status)
	}
	for id, appliedAt := range s.applied {
		if !known[id] {
			statuses = append(statuses, MigrationStatus{ID: id, State: Missing, AppliedAt: appliedAt})
		}
	}
	slices.SortFunc(statuses, func(a, b MigrationStatus) int {
		return strings.Compare(a.ID, b.ID)
	})
	return statuses
}

// Plan returns the migrations which Exec would run, in the order it would run
// them, without running them. It does not change the database. Like Status,
// it treats a history table which cannot be read as having nothing applied.
func (m *Migrator) Plan(ctx context.Context, direction MigrationDirection, opts ExecOptions) ([]*Migration, error) {
	var planned []*Migration
	err := m.session(ctx, false, func(s *session) error {
		var err error
		planned, err = m.plan(s, direction, opts)
		return err
	})
	return planned, err
}

// Exec runs migrations in the given direction and returns the ones which
// completed, which is fewer than planned if an error stops it. Up applies
// pending migrations in ascending order by ID. Down rolls back applied
// migrations in the reverse of the order they were applied; with no Max or
// Target in opts it rolls back every applied migration.
//
// Each migration runs in its own transaction with the change to the history
// table, unless it is marked notransaction for that direction. Some
// databases, such as MySQL and MariaDB, commit DDL statements as they run, so
// a migration which fails part way through can leave earlier DDL statements
// applied even when it runs in a transaction.
func (m *Migrator) Exec(ctx context.Context, direction MigrationDirection, opts ExecOptions) ([]*Migration, error) {
	var done []*Migration
	err := m.session(ctx, true, func(s *session) error {
		planned, err := m.plan(s, direction, opts)
		if err != nil {
			return err
		}
		for _, migration := range planned {
			if err := m.run(ctx, s, migration, direction); err != nil {
				return err
			}
			done = append(done, migration)
		}
		return nil
	})
	return done, err
}

type session struct {
	conn       *sql.Conn
	table      string
	migrations []*Migration
	applied    map[string]time.Time
}

// session reads and checks the source, then on a single connection takes the
// lock if there is one, reads the history table and passes the result to fn
// while it holds the lock. If create is true it creates the history table
// first; otherwise a history table which cannot be read means nothing is
// applied.
func (m *Migrator) session(ctx context.Context, create bool, fn func(*session) error) (err error) {
	switch {
	case m.DB == nil:
		return errors.New("migrasql: Migrator has no DB")
	case m.Source == nil:
		return errors.New("migrasql: Migrator has no Source")
	}
	tableName := cmp.Or(m.Table, DefaultTable)
	if err := checkName("Table", tableName); err != nil {
		return err
	}
	table := tableName
	if m.Schema != "" {
		if err := checkName("Schema", m.Schema); err != nil {
			return err
		}
		table = m.Schema + "." + tableName
	}

	migrations, err := m.Source.GetMigrations()
	if err != nil {
		return err
	}
	migrations = slices.Clone(migrations)
	if err := sortMigrations(migrations); err != nil {
		return err
	}

	conn, err := m.DB.Conn(ctx)
	if err != nil {
		return fmt.Errorf("migrasql: %w", err)
	}
	defer conn.Close()

	if m.Lock != nil {
		unlock, lockErr := m.Lock(ctx, conn, m.Schema, tableName)
		if lockErr != nil {
			discard(conn)
			return fmt.Errorf("migrasql: lock: %w", lockErr)
		}
		defer func() {
			unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), unlockTimeout)
			defer cancel()
			if unlockErr := unlock(unlockCtx); unlockErr != nil && !errors.Is(unlockErr, sql.ErrConnDone) {
				discard(conn)
				err = errors.Join(err, fmt.Errorf("migrasql: unlock: %w", unlockErr))
			}
		}()
	}

	applied := make(map[string]time.Time)
	exists := true
	if create {
		if _, err := conn.ExecContext(ctx, createTableSQL(table)); err != nil {
			return fmt.Errorf("migrasql: create history table: %w", err)
		}
	} else if exists, err = tableExists(ctx, conn, table); err != nil {
		return fmt.Errorf("migrasql: check history table: %w", err)
	}
	if exists {
		if err := readApplied(ctx, conn, table, applied); err != nil {
			return err
		}
	}
	return fn(&session{conn: conn, table: table, migrations: migrations, applied: applied})
}

// checkName reports a Table or Schema name which cannot be written into SQL
// without quotes on every database. Lowercase is required because PostgreSQL
// folds unquoted names to lowercase while MySQL keeps their case.
func checkName(field, name string) error {
	valid := name != "" && len(name) <= maxNameLength && (name[0] < '0' || name[0] > '9')
	for i := 0; valid && i < len(name); i++ {
		c := name[i]
		valid = c == '_' || ('a' <= c && c <= 'z') || ('0' <= c && c <= '9')
	}
	if !valid {
		return fmt.Errorf("migrasql: %s %q must be lowercase letters, digits and underscores, start with a letter or underscore, and be at most %d characters", field, name, maxNameLength)
	}
	return nil
}

func createTableSQL(table string) string {
	return fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s (id VARCHAR(%d) NOT NULL PRIMARY KEY, applied_at VARCHAR(32) NOT NULL)", table, maxIDLength)
}

// tableExists reports whether the history table can be read, using a query
// which returns no rows. Databases report a missing table in different ways,
// so any error other than the end of ctx counts as a missing table.
func tableExists(ctx context.Context, conn *sql.Conn, table string) (bool, error) {
	rows, err := conn.QueryContext(ctx, "SELECT id, applied_at FROM "+table+" WHERE 1 = 0")
	if err == nil {
		for rows.Next() {
		}
		err = errors.Join(rows.Err(), rows.Close())
	}
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return false, ctxErr
		}
		return false, nil
	}
	return true, nil
}

// literal quotes text as a SQL string. It is only used for migration IDs,
// which sortMigrations has checked, and applied_at values from
// formatAppliedAt, so there are no quotes or backslashes to escape.
func literal(text string) string {
	return "'" + text + "'"
}

// discard closes the connection instead of returning it to the pool, which
// ends its session and so releases any lock it may still hold.
func discard(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
}

func readApplied(ctx context.Context, conn *sql.Conn, table string, applied map[string]time.Time) error {
	rows, err := conn.QueryContext(ctx, "SELECT id, applied_at FROM "+table)
	if err != nil {
		return fmt.Errorf("migrasql: read history table: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			id        string
			appliedAt appliedTime
		)
		if err := rows.Scan(&id, &appliedAt); err != nil {
			return fmt.Errorf("migrasql: read history table: %w", err)
		}
		applied[id] = appliedAt.Time
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("migrasql: read history table: %w", err)
	}
	return nil
}

// appliedAtLayout is the format of the applied_at column: UTC RFC 3339 text
// with exactly six fractional digits. A text column behaves the same on every
// database, unlike timestamp types (MySQL TIMESTAMP ends in 2038 and shifts
// values through the session time zone, Postgres has no DATETIME and SQLite
// has no date type). The fixed width keeps the text in time order.
const appliedAtLayout = "2006-01-02T15:04:05.000000Z"

func formatAppliedAt(t time.Time) string {
	return t.UTC().Format(appliedAtLayout)
}

// appliedTime scans an applied_at value written with appliedAtLayout.
type appliedTime struct {
	time.Time
}

func (t *appliedTime) Scan(src any) error {
	var text string
	switch v := src.(type) {
	case []byte:
		text = string(v)
	case string:
		text = v
	default:
		return fmt.Errorf("cannot scan %T into applied_at, want text", src)
	}
	parsed, err := time.Parse(appliedAtLayout, text)
	if err != nil {
		return fmt.Errorf("cannot parse applied_at %q, want the format %s", text, appliedAtLayout)
	}
	t.Time = parsed
	return nil
}

func (m *Migrator) plan(s *session, direction MigrationDirection, opts ExecOptions) ([]*Migration, error) {
	if opts.Max < 0 {
		return nil, fmt.Errorf("migrasql: Max is %d, want zero or more", opts.Max)
	}

	byID := make(map[string]*Migration, len(s.migrations))
	for _, migration := range s.migrations {
		byID[migration.ID] = migration
	}
	appliedIDs := make([]string, 0, len(s.applied))
	for id := range s.applied {
		appliedIDs = append(appliedIDs, id)
	}
	slices.SortFunc(appliedIDs, func(a, b string) int {
		return cmp.Or(s.applied[a].Compare(s.applied[b]), strings.Compare(a, b))
	})
	if !m.AllowMissing {
		for _, id := range slices.Sorted(slices.Values(appliedIDs)) {
			if byID[id] == nil {
				return nil, fmt.Errorf("migrasql: applied migration %q is not in the source, set AllowMissing to ignore it", id)
			}
		}
	}

	var planned []*Migration
	switch direction {
	case Up:
		if opts.Target != "" && byID[opts.Target] == nil {
			return nil, fmt.Errorf("migrasql: target migration %q is not in the source", opts.Target)
		}
		for _, migration := range s.migrations {
			if opts.Target != "" && migration.ID > opts.Target {
				break
			}
			if _, ok := s.applied[migration.ID]; !ok {
				planned = append(planned, migration)
			}
		}
		if opts.Max > 0 && len(planned) > opts.Max {
			planned = planned[:opts.Max]
		}
		if !m.AllowOutOfOrder {
			var lastApplied string
			for _, id := range appliedIDs {
				if byID[id] != nil && id > lastApplied {
					lastApplied = id
				}
			}
			for _, migration := range planned {
				if migration.ID < lastApplied {
					return nil, fmt.Errorf("migrasql: pending migration %q sorts before applied migration %q, set AllowOutOfOrder to apply it", migration.ID, lastApplied)
				}
			}
		}
	case Down:
		if opts.Target != "" {
			if _, ok := s.applied[opts.Target]; !ok {
				return nil, fmt.Errorf("migrasql: target migration %q is not applied", opts.Target)
			}
		}
		for _, id := range slices.Backward(appliedIDs) {
			if (opts.Target != "" && id == opts.Target) || (opts.Max > 0 && len(planned) == opts.Max) {
				break
			}
			migration := byID[id]
			if migration == nil {
				return nil, fmt.Errorf("migrasql: applied migration %q is not in the source, so it cannot be rolled back", id)
			}
			planned = append(planned, migration)
		}
	default:
		return nil, fmt.Errorf("migrasql: unknown direction %d", int(direction))
	}
	return planned, nil
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (m *Migrator) run(ctx context.Context, s *session, migration *Migration, direction MigrationDirection) error {
	statements, noTransaction := migration.UpStatements, migration.NoTransactionUp
	record := "INSERT INTO " + s.table + " (id, applied_at) VALUES (" + literal(migration.ID) + ", " + literal(formatAppliedAt(time.Now())) + ")"
	if direction == Down {
		statements, noTransaction = migration.DownStatements, migration.NoTransactionDown
		record = "DELETE FROM " + s.table + " WHERE id = " + literal(migration.ID)
	}

	execAll := func(exec execer) error {
		for i, statement := range statements {
			if _, err := exec.ExecContext(ctx, statement); err != nil {
				return fmt.Errorf("migrasql: %s %s: statement %d of %d: %w", direction, migration.ID, i+1, len(statements), err)
			}
		}
		if _, err := exec.ExecContext(ctx, record); err != nil {
			return fmt.Errorf("migrasql: %s %s: update history table: %w", direction, migration.ID, err)
		}
		return nil
	}

	if noTransaction {
		if err := execAll(s.conn); err != nil {
			return fmt.Errorf("%w (ran without a transaction, so earlier statements were not rolled back)", err)
		}
		return nil
	}

	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("migrasql: %s %s: begin transaction: %w", direction, migration.ID, err)
	}
	if err := execAll(tx); err != nil {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("migrasql: %s %s: rollback: %w", direction, migration.ID, rollbackErr))
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migrasql: %s %s: commit: %w", direction, migration.ID, err)
	}
	return nil
}
