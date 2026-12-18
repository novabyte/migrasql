// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package migrasql

import (
	"cmp"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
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

// Errors which Plan, Exec and Mark wrap when they refuse to run, so that a
// caller can tell the reasons apart with errors.Is. The error messages also
// name the migrations, and the Migrator field which allows them, if there is
// one.
var (
	// ErrChanged means that RejectChanged is set, and an applied
	// migration's Up section no longer matches the checksum recorded when
	// it was applied. Mark never returns it.
	ErrChanged = errors.New("changed after being applied")
	// ErrMissing means an applied migration is not in the source, and
	// either AllowMissing is not set, or Exec would have to roll it back.
	ErrMissing = errors.New("not in the source")
	// ErrOutOfOrder means a pending migration sorts before an applied one,
	// and AllowOutOfOrder is not set.
	ErrOutOfOrder = errors.New("out of order")
	// ErrNoDown means Down would roll back a migration which has no Down
	// statements, and AllowNoDown is not set. Mark never returns it.
	ErrNoDown = errors.New("no Down statements")
)

// Migrator applies migrations from a source to a database, and records them
// in a history table.
//
// The history table SQL works on PostgreSQL, MySQL, MariaDB and SQLite, so a
// Migrator works with any database/sql driver for them. Each call does all
// its work on one connection from DB. If the call ran a notransaction
// section, it closes that connection at the end instead of returning it to
// the pool, unless ReuseConnection is set. Exec and Mark create the history
// table if it doesn't exist; Status and Plan only read it.
type Migrator struct {
	// DB is the database to migrate.
	DB *sql.DB
	// Source provides the migrations.
	Source MigrationSource
	// Lock, if set, is held for the whole of each Status, Plan, Exec and
	// Mark call, so that Migrators with the same Schema and Table wait for
	// each other. Use PostgresLock or MySQLLock, AutoLock to let the
	// database decide, or a LockFunc of your own. If Lock is nil, nothing
	// is locked, so don't run two Migrators on the same database at the
	// same time. Leave it nil for SQLite, which has no lock that outlasts a
	// transaction.
	Lock LockFunc
	// Table is the name of the history table, DefaultTable if empty. It is
	// written into SQL without quotes, so it must be lowercase letters,
	// digits and underscores, start with a letter or underscore, be at most
	// 63 characters, and not be a reserved word.
	Table string
	// Schema, if set, holds the history table: a schema in PostgreSQL, a
	// database in MySQL, or an attached database in SQLite. It must already
	// exist, and follows the same rules as Table.
	Schema string
	// AllowOutOfOrder, if true, lets Up apply a pending migration whose ID
	// sorts before an applied migration from the source, as after merging
	// two branches which both add migrations. Otherwise Up returns an error
	// wrapping ErrOutOfOrder.
	AllowOutOfOrder bool
	// AllowMissing, if true, lets Up and Down run when the history table
	// has applied migrations which the source doesn't have, and Exec and
	// Mark report each of them as EventMissing. Otherwise they return an
	// error wrapping ErrMissing. Exec with Down still fails if it has to
	// roll one back, while Mark with Down removes its record.
	//
	// A program with built-in migrations sets it so that an older release
	// still runs on a database which a newer release migrated. It also
	// ignores a migration whose file was deleted or renamed by mistake. To
	// tell those apart, compare the IDs of the missing migrations with the
	// source's: only a newer release adds IDs which sort after all of them.
	AllowMissing bool
	// AllowNoDown, if true, lets Down roll back a migration which has no
	// Down statements by only removing it from the history table.
	// Otherwise Plan and Exec return an error wrapping ErrNoDown, so that a
	// rollback never silently does nothing. Leave the Down section out of a
	// migration which can't be undone, such as one which creates the whole
	// schema, and AllowNoDown unset: removing its record would leave its
	// tables, so applying it again would fail.
	AllowNoDown bool
	// RejectChanged, if true, makes Plan and Exec return an error wrapping
	// ErrChanged when an applied migration's Up section no longer matches
	// the checksum recorded when it was applied. Otherwise Status reports
	// the migration as Changed, and Exec reports EventChanged and carries
	// on. Mark ignores RejectChanged, so that it can still repair the
	// history table, such as by recording an edited migration again with
	// its new checksum.
	RejectChanged bool
	// ReuseConnection, if true, returns the connection to DB's pool after a
	// call which ran a notransaction section. By default the connection is
	// closed instead, because statements run outside a transaction can
	// change session state, such as with SET in PostgreSQL or MySQL or
	// PRAGMA in SQLite, which would carry over to later queries. Set it for
	// an in-memory SQLite database, which closing its connection deletes. A
	// failed notransaction section always closes the connection.
	ReuseConnection bool
	// OnEvent, if set, is called as a call makes progress, for example to
	// print it, or to log it with LogEvents. When Lock is set, every call
	// reports EventLockWaiting and EventLocked. Exec and Mark also report
	// their migrations, and Exec reports each statement. OnEvent runs on
	// the goroutine which made the call and, except for EventLockWaiting,
	// while the lock is held, so it should return quickly.
	OnEvent func(Event)
}

// ExecOptions limits which migrations Plan, Exec and Mark choose. The zero
// value chooses every pending migration for Up, and only the most recently
// applied migration for Down.
type ExecOptions struct {
	// Max, if above zero, is the most migrations to choose. A negative Max
	// is an error.
	Max int
	// Target, if set, is the ID of the migration to stop at. Up chooses the
	// pending migrations up to and including Target, which must be in the
	// source. Down chooses the migrations applied after Target, which must
	// be applied, and leaves Target applied.
	Target string
	// All, if true, makes Down choose every applied migration. It has no
	// effect on Up, and combining it with Max or Target is an error.
	All bool
}

// MigrationState is the state of a migration: pending, applied or missing.
type MigrationState int

const (
	// Pending means the migration is in the source but not applied.
	Pending MigrationState = iota
	// Applied means the migration is in the source and applied.
	Applied
	// Missing means the migration is applied but not in the source.
	Missing
)

// String returns "pending", "applied" or "missing", or "MigrationState(n)"
// for any other value.
func (s MigrationState) String() string {
	switch s {
	case Pending:
		return "pending"
	case Applied:
		return "applied"
	case Missing:
		return "missing"
	default:
		return fmt.Sprintf("MigrationState(%d)", int(s))
	}
}

// MigrationStatus describes a migration in the source, the history table, or
// both.
type MigrationStatus struct {
	// ID is the migration's ID.
	ID string
	// State is whether the migration is pending, applied or missing.
	State MigrationState
	// AppliedAt is when the migration was applied, in UTC, or zero when it
	// is pending.
	AppliedAt time.Time
	// Checksum is the checksum recorded when the migration was applied, or
	// empty when it is pending or none was recorded.
	Checksum string
	// Changed reports whether the migration is applied and its Up section
	// no longer matches the recorded Checksum, which means the migration
	// was edited after it was applied. A Checksum which is not 64 lowercase
	// hex digits, such as one in a format of a later release, never counts
	// as changed.
	Changed bool
	// Duration is how long the migration's Up statements took when Exec
	// applied it, rounded up to whole milliseconds, so at least 1ms. It is
	// zero when not known, such as for a migration which Mark recorded.
	Duration time.Duration
	// Migration is the migration from the source, or nil when it is
	// missing.
	Migration *Migration
}

// EventKind is the kind of an Event.
type EventKind int

const (
	// EventStarted is reported before a migration runs.
	EventStarted EventKind = iota
	// EventCompleted is reported after a migration has run and the history
	// table has been updated.
	EventCompleted
	// EventFailed is reported when a migration fails. Err holds the error.
	EventFailed
	// EventChanged is reported by Exec and Mark before any migration runs,
	// for each applied migration whose Up section no longer matches the
	// checksum recorded when it was applied. It is a warning: the call
	// carries on.
	EventChanged
	// EventLockWaiting is reported before the lock is requested, so that a
	// caller can show that it may wait for another Migrator. It is reported
	// only when Lock is set. Migration is nil.
	EventLockWaiting
	// EventLocked is reported once the lock is held. Duration is how long
	// the wait took. Migration is nil.
	EventLocked
	// EventStatement is reported by Exec after each statement which
	// succeeds. SQL, Statement, Statements and Line describe the statement,
	// and Duration is how long it took. A failed statement is reported only
	// by the EventFailed of its migration.
	EventStatement
	// EventMissing is reported by Exec and Mark before any migration runs,
	// for each applied migration which is not in the source, when
	// AllowMissing lets the call go on: one which a newer release applied,
	// or whose file was deleted or renamed. Migration has only its ID set.
	// It is a warning: the call carries on.
	EventMissing
)

// String returns the kind in lowercase words, such as "lock waiting", or
// "EventKind(n)" for any other value.
func (k EventKind) String() string {
	switch k {
	case EventStarted:
		return "started"
	case EventCompleted:
		return "completed"
	case EventFailed:
		return "failed"
	case EventChanged:
		return "changed"
	case EventLockWaiting:
		return "lock waiting"
	case EventLocked:
		return "locked"
	case EventStatement:
		return "statement"
	case EventMissing:
		return "missing"
	default:
		return fmt.Sprintf("EventKind(%d)", int(k))
	}
}

// Event describes progress through a Migrator call. See Migrator.OnEvent.
type Event struct {
	// Kind is what happened.
	Kind EventKind
	// Direction is the direction of the Exec or Mark call. It is not set
	// for EventLockWaiting and EventLocked.
	Direction MigrationDirection
	// Migration is the migration the event is about, or nil for
	// EventLockWaiting and EventLocked.
	Migration *Migration
	// Marked is true when the event comes from Mark, which runs no
	// statements. It is not set for EventLockWaiting and EventLocked.
	Marked bool
	// Duration is how long the migration took for EventCompleted and
	// EventFailed, how long the statement took for EventStatement, and how
	// long the wait took for EventLocked.
	Duration time.Duration
	// Err is the error, for EventFailed.
	Err error
	// SQL is the text of the statement, for EventStatement.
	SQL string
	// Statement is the position of the statement in its migration,
	// counting from 1, for EventStatement.
	Statement int
	// Statements is how many statements the migration runs in this
	// direction, for EventStatement.
	Statements int
	// Line is the line of the statement in its migration file, for
	// EventStatement, or zero when it is not known.
	Line int
}

// Status returns every migration in the source and the history table, sorted
// by ID. It doesn't change the database. If the history table can't be read,
// for example because it doesn't exist yet, every migration in the source is
// reported as pending.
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
		if record, ok := s.applied[migration.ID]; ok {
			status.State, status.AppliedAt, status.Checksum, status.Duration = Applied, record.at, record.checksum, record.duration
			status.Changed = record.changed(migration)
		}
		statuses = append(statuses, status)
	}
	for id, record := range s.applied {
		if !known[id] {
			statuses = append(statuses, MigrationStatus{ID: id, State: Missing, AppliedAt: record.at, Checksum: record.checksum, Duration: record.duration})
		}
	}
	slices.SortFunc(statuses, func(a, b MigrationStatus) int {
		return strings.Compare(a.ID, b.ID)
	})
	return statuses
}

// Plan returns the migrations which Exec would run with the same arguments,
// in the order it would run them, without running them. Like Status, it
// doesn't change the database, and treats a history table which can't be
// read as empty.
func (m *Migrator) Plan(ctx context.Context, direction MigrationDirection, opts ExecOptions) ([]*Migration, error) {
	var planned []*Migration
	err := m.session(ctx, false, func(s *session) error {
		var err error
		planned, err = m.plan(s, direction, opts, false)
		return err
	})
	return planned, err
}

// Exec runs migrations in the given direction, and returns the ones which
// completed, which are fewer than planned if an error stops it. Up applies
// pending migrations in ascending order of ID. Down rolls back applied
// migrations, the most recently applied first. With empty opts, Down rolls
// back only the most recently applied migration; Max, Target and All choose
// more.
//
// Each migration runs in its own transaction, together with its change to
// the history table, unless its section is marked notransaction. Some
// databases, such as MySQL and MariaDB, commit DDL statements as they run,
// so on them a migration which fails part way through can leave its earlier
// DDL statements applied, even in a transaction.
func (m *Migrator) Exec(ctx context.Context, direction MigrationDirection, opts ExecOptions) ([]*Migration, error) {
	return m.exec(ctx, direction, opts, false)
}

// Mark changes the history table as Exec would, without running any
// migration statements: Up records the chosen migrations as applied, with no
// duration, and Down removes their records. It chooses migrations as Exec
// does, except that it ignores RejectChanged, accepts migrations without
// Down statements and, with AllowMissing, removes the records of missing
// migrations, which it returns with only their ID set. It returns the
// migrations it changed. Use it to adopt a database whose schema already
// exists, by marking the migrations which created it, or to repair the
// history table.
func (m *Migrator) Mark(ctx context.Context, direction MigrationDirection, opts ExecOptions) ([]*Migration, error) {
	return m.exec(ctx, direction, opts, true)
}

func (m *Migrator) exec(ctx context.Context, direction MigrationDirection, opts ExecOptions, mark bool) ([]*Migration, error) {
	var done []*Migration
	err := m.session(ctx, true, func(s *session) error {
		planned, err := m.plan(s, direction, opts, mark)
		if err != nil {
			return err
		}
		// plan has refused missing migrations unless AllowMissing is set.
		// s.migrations is sorted by ID.
		for _, id := range slices.Sorted(maps.Keys(s.applied)) {
			if _, ok := slices.BinarySearchFunc(s.migrations, id, func(migration *Migration, id string) int { return strings.Compare(migration.ID, id) }); !ok {
				m.report(Event{Kind: EventMissing, Direction: direction, Migration: &Migration{ID: id}, Marked: mark})
			}
		}
		for _, migration := range s.migrations {
			if record, ok := s.applied[migration.ID]; ok && record.changed(migration) {
				m.report(Event{Kind: EventChanged, Direction: direction, Migration: migration, Marked: mark})
			}
		}
		for _, migration := range planned {
			m.report(Event{Kind: EventStarted, Direction: direction, Migration: migration, Marked: mark})
			start := time.Now()
			if err := m.run(ctx, s, migration, direction, mark); err != nil {
				m.report(Event{Kind: EventFailed, Direction: direction, Migration: migration, Marked: mark, Duration: time.Since(start), Err: err})
				return err
			}
			m.report(Event{Kind: EventCompleted, Direction: direction, Migration: migration, Marked: mark, Duration: time.Since(start)})
			done = append(done, migration)
		}
		return nil
	})
	return done, err
}

func (m *Migrator) report(event Event) {
	if m.OnEvent != nil {
		m.OnEvent(event)
	}
}

type session struct {
	conn          *sql.Conn
	table         string
	migrations    []*Migration
	applied       map[string]appliedRecord
	noTransaction bool
}

// appliedRecord is a row of the history table.
type appliedRecord struct {
	at       time.Time
	checksum string
	duration time.Duration
}

// changed reports whether the migration no longer matches the checksum
// recorded when it was applied. A record without a checksum, or with one in
// another format, never counts as changed.
func (r appliedRecord) changed(migration *Migration) bool {
	return isChecksum(r.checksum) && r.checksum != migration.Checksum()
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

	migrations, err := m.Source.Load(ctx)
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
	s := &session{conn: conn, table: table, migrations: migrations, applied: make(map[string]appliedRecord)}
	// Deferred before the unlock so it runs after it: the lock is released
	// normally, then the connection is closed rather than pooled.
	defer func() {
		if s.noTransaction && !m.ReuseConnection {
			discard(conn)
		}
	}()

	if m.Lock != nil {
		m.report(Event{Kind: EventLockWaiting})
		waitStart := time.Now()
		unlock, lockErr := m.Lock(ctx, conn, m.Schema, tableName)
		if lockErr == nil && unlock == nil {
			lockErr = errors.New("the LockFunc returned no unlock function")
		}
		if lockErr != nil {
			discard(conn)
			return fmt.Errorf("migrasql: lock: %w", lockErr)
		}
		// Deferred before EventLocked is reported, so the lock is released
		// even if OnEvent panics.
		defer func() {
			unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), unlockTimeout)
			defer cancel()
			// ErrConnDone and ErrBadConn mean database/sql has already
			// closed the connection, for example because the driver closed
			// it when ctx ended, which ends the session and its lock.
			if unlockErr := unlock(unlockCtx); unlockErr != nil && !errors.Is(unlockErr, sql.ErrConnDone) && !errors.Is(unlockErr, driver.ErrBadConn) {
				discard(conn)
				err = errors.Join(err, fmt.Errorf("migrasql: unlock: %w", unlockErr))
			}
		}()
		m.report(Event{Kind: EventLocked, Duration: time.Since(waitStart)})
	}

	exists := true
	if create {
		if _, err := conn.ExecContext(ctx, createTableSQL(table)); err != nil {
			return fmt.Errorf("migrasql: create history table: %w", err)
		}
	} else if exists, err = tableExists(ctx, conn, table); err != nil {
		return fmt.Errorf("migrasql: check history table: %w", err)
	}
	if exists {
		if err := readApplied(ctx, conn, table, s.applied); err != nil {
			return err
		}
	}
	return fn(s)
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

// createTableSQL creates the history table. checksum is wider than the 64 hex
// digits of Checksum so that a later release can store another format, and
// duration_ms is NULL for a migration which Mark recorded.
func createTableSQL(table string) string {
	return fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s (id VARCHAR(%d) NOT NULL PRIMARY KEY, applied_at VARCHAR(32) NOT NULL, checksum VARCHAR(255), duration_ms BIGINT)", table, maxIDLength)
}

// historyColumns are the columns of the history table which are read and
// written. They are always named, so a later release can add columns which
// this one ignores.
const historyColumns = "id, applied_at, checksum, duration_ms"

// tableExists reports whether the history table can be read, using a query
// which returns no rows. Databases report a missing table in different ways,
// so any error other than the end of ctx counts as a missing table.
func tableExists(ctx context.Context, conn *sql.Conn, table string) (bool, error) {
	rows, err := conn.QueryContext(ctx, "SELECT "+historyColumns+" FROM "+table+" WHERE 1 = 0")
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
// which sortMigrations has checked, applied_at values from formatAppliedAt
// and hex checksums, so there are no quotes or backslashes to escape.
func literal(text string) string {
	return "'" + text + "'"
}

// discard closes the connection instead of returning it to the pool, which
// ends its session and so releases any lock it may still hold.
func discard(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
}

func readApplied(ctx context.Context, conn *sql.Conn, table string, applied map[string]appliedRecord) error {
	rows, err := conn.QueryContext(ctx, "SELECT "+historyColumns+" FROM "+table)
	if err != nil {
		return fmt.Errorf("migrasql: read history table: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			id         string
			appliedAt  appliedTime
			checksum   sql.NullString
			durationMS sql.NullInt64
		)
		if err := rows.Scan(&id, &appliedAt, &checksum, &durationMS); err != nil {
			return fmt.Errorf("migrasql: read history table: %w", err)
		}
		applied[id] = appliedRecord{at: appliedAt.Time, checksum: checksum.String, duration: time.Duration(max(durationMS.Int64, 0)) * time.Millisecond}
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

// roundUpMilliseconds returns d in whole milliseconds, rounded up, and at least
// one, so that a recorded duration is never zero, which means unknown.
func roundUpMilliseconds(d time.Duration) int64 {
	return max(1, int64((d+time.Millisecond-1)/time.Millisecond))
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

// plan chooses the migrations to run. Unless mark is true, rolling back a
// migration without Down statements is an error unless AllowNoDown is set, and
// a changed applied migration is an error if RejectChanged is set.
func (m *Migrator) plan(s *session, direction MigrationDirection, opts ExecOptions, mark bool) ([]*Migration, error) {
	if opts.Max < 0 {
		return nil, fmt.Errorf("migrasql: Max is %d, want zero or more", opts.Max)
	}
	if opts.All && (opts.Max > 0 || opts.Target != "") {
		return nil, errors.New("migrasql: All cannot be combined with Max or Target")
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
		return cmp.Or(s.applied[a].at.Compare(s.applied[b].at), strings.Compare(a, b))
	})
	if !m.AllowMissing {
		for _, id := range slices.Sorted(slices.Values(appliedIDs)) {
			if byID[id] == nil {
				return nil, fmt.Errorf("migrasql: applied migration %q is %w; set AllowMissing to ignore it", id, ErrMissing)
			}
		}
	}
	if m.RejectChanged && !mark {
		var changed []string
		for _, migration := range s.migrations {
			if record, ok := s.applied[migration.ID]; ok && record.changed(migration) {
				changed = append(changed, strconv.Quote(migration.ID))
			}
		}
		switch {
		case len(changed) == 1:
			return nil, fmt.Errorf("migrasql: applied migration %s was %w, its Up section no longer matches the recorded checksum; restore it, or unset RejectChanged to only warn", changed[0], ErrChanged)
		case len(changed) > 1:
			return nil, fmt.Errorf("migrasql: applied migrations %s were %w, their Up sections no longer match the recorded checksums; restore them, or unset RejectChanged to only warn", strings.Join(changed, ", "), ErrChanged)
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
					return nil, fmt.Errorf("migrasql: pending migration %q is %w, it sorts before applied migration %q; set AllowOutOfOrder to apply it", migration.ID, ErrOutOfOrder, lastApplied)
				}
			}
		}
	case Down:
		if opts.Target != "" {
			if _, ok := s.applied[opts.Target]; !ok {
				return nil, fmt.Errorf("migrasql: target migration %q is not applied", opts.Target)
			}
		}
		limit := opts.Max
		if limit == 0 && opts.Target == "" && !opts.All {
			limit = 1
		}
		for _, id := range slices.Backward(appliedIDs) {
			if (opts.Target != "" && id == opts.Target) || (limit > 0 && len(planned) == limit) {
				break
			}
			migration := byID[id]
			if migration == nil {
				// AllowMissing is set, or the check above would have failed.
				if !mark {
					return nil, fmt.Errorf("migrasql: applied migration %q is %w, so it can't be rolled back; restore its file or run the release which has it, or remove its record with Mark", id, ErrMissing)
				}
				// The ID comes from the history table, and run writes it
				// into SQL, so it must follow the same rules as the source.
				if err := checkID(id); err != nil {
					return nil, err
				}
				migration = &Migration{ID: id}
			}
			if !mark && !m.AllowNoDown && len(migration.DownStatements) == 0 {
				return nil, fmt.Errorf("migrasql: migration %q has %w; set AllowNoDown to only remove it from the history table", id, ErrNoDown)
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

// run applies or rolls back one migration with its change to the history
// table. If mark is true only the history table changes.
func (m *Migrator) run(ctx context.Context, s *session, migration *Migration, direction MigrationDirection, mark bool) error {
	statements, noTransaction := migration.UpStatements, migration.NoTransactionUp
	if direction == Down {
		statements, noTransaction = migration.DownStatements, migration.NoTransactionDown
	}
	if mark {
		statements, noTransaction = nil, false
	}

	execAll := func(exec execer) error {
		started := time.Now()
		for i, statement := range statements {
			line := migration.StatementLine(direction, i)
			start := time.Now()
			if _, err := exec.ExecContext(ctx, statement); err != nil {
				location := fmt.Sprintf("statement %d of %d", i+1, len(statements))
				if line > 0 {
					location += fmt.Sprintf(" on line %d", line)
				}
				return fmt.Errorf("migrasql: %s %s: %s: %w", direction, migration.ID, location, err)
			}
			m.report(Event{
				Kind:       EventStatement,
				Direction:  direction,
				Migration:  migration,
				Duration:   time.Since(start),
				SQL:        statement,
				Statement:  i + 1,
				Statements: len(statements),
				Line:       line,
			})
		}
		record := "DELETE FROM " + s.table + " WHERE id = " + literal(migration.ID)
		if direction == Up {
			durationMS := "NULL"
			if !mark {
				durationMS = strconv.FormatInt(roundUpMilliseconds(time.Since(started)), 10)
			}
			record = "INSERT INTO " + s.table + " (" + historyColumns + ") VALUES (" + literal(migration.ID) + ", " + literal(formatAppliedAt(time.Now())) + ", " + literal(migration.Checksum()) + ", " + durationMS + ")"
		}
		if _, err := exec.ExecContext(ctx, record); err != nil {
			return fmt.Errorf("migrasql: %s %s: update history table: %w", direction, migration.ID, err)
		}
		return nil
	}

	if noTransaction {
		s.noTransaction = true
		if err := execAll(s.conn); err != nil {
			// The statements may have left session state behind, such as
			// an open transaction of their own or a changed setting,
			// close the connection rather than return it to the pool.
			discard(s.conn)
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
