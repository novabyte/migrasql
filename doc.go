// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

// Package migrasql applies SQL schema migrations through database/sql. It
// uses only the standard library, and works with any driver for PostgreSQL
// and compatible databases, MySQL, MariaDB or SQLite.
//
// A migration is a ".sql" file with an Up section and an optional Down
// section, which rolls it back:
//
//	-- +migrate Up
//	CREATE TABLE users (id UUID PRIMARY KEY, name TEXT NOT NULL);
//
//	-- +migrate Down
//	DROP TABLE users;
//
// A [MigrationSource] loads migrations: [FSMigrationSource] from any fs.FS,
// such as an embed.FS, [DirMigrationSource] from a directory, and
// [MemoryMigrationSource] from memory. A [Migrator] applies them to a
// database and records each one in a history table. It also reports their
// status, plans a run without running it, rolls migrations back, and marks
// them as applied without running them. Set Migrator.Lock to [PostgresLock]
// or [MySQLLock] so that migrators which start at the same time wait for each
// other, or to [AutoLock] to let the database decide:
//
//	migrator := &migrasql.Migrator{
//		DB:     db,
//		Source: &migrasql.FSMigrationSource{FileSystem: migrations, RootDir: "migrations"},
//		Lock:   migrasql.PostgresLock,
//	}
//	applied, err := migrator.Exec(ctx, migrasql.Up, migrasql.ExecOptions{})
//
// Package github.com/novabyte/migrasql/pgcheck finds statements which
// PostgreSQL won't run inside a transaction, without a database, for example
// in a test. Package github.com/novabyte/migrasql/cli is the command line
// tool as a library, and github.com/novabyte/migrasql/cmd/migrasql builds it
// with the pgx driver for PostgreSQL. An application can also use package cli
// to run its embedded migrations as a "migrate" subcommand of its own.
//
// # Migration Files
//
// Each file is one migration, and its filename is its ID. Migrations are
// applied in the order of their IDs, compared as plain text, so start each
// name with a timestamp, such as "20260312120000_create_users.sql", or a
// zero-padded number, such as "0001_create_users.sql". An ID may use only
// ASCII letters, digits, '.', '_' and '-', may be at most 191 characters, and
// must be unique ignoring case. IDs whose text order contradicts their
// leading numbers, such as "10_b.sql" sorting before "2_a.sql", are an error.
//
// The Up directive is required and the Down directive is optional. Each may
// appear once, in either order, and SQL before the first one is an error.
// Directives are matched in any case, and may also be written as
// "/* +migrate Up */". Adding notransaction, as in
// "-- +migrate Up notransaction", runs that section outside a transaction.
// The sql-migrate directives "+migrate StatementBegin" and
// "+migrate StatementEnd" are accepted and ignored, so files written for
// sql-migrate work as they are, unless they begin or end transactions
// themselves.
//
// Statements end with ';'. A ';' doesn't end a statement inside a string, a
// quoted name, a comment, parentheses, a PostgreSQL dollar-quoted body, or
// the BEGIN ... END body of a trigger, procedure, function or event, so
// routine bodies need no markers. The same goes for PostgreSQL BEGIN ATOMIC
// bodies, MariaDB BEGIN NOT ATOMIC blocks, and the actions of a PostgreSQL
// CREATE RULE ... DO INSTEAD (...; ...). Comments are removed, except MySQL's
// "/*! */", MariaDB's "/*M! */" and optimizer hints "/*+ */", which the
// database reads.
//
// Statements go straight to the database, not through a client such as psql
// or mysql, so client commands are errors: psql meta-commands such as \set
// and \connect, COPY ... FROM STDIN, and the mysql client's DELIMITER. Files
// may use LF, CRLF or CR line endings, and may start with a UTF-8 byte order
// mark.
//
// In a section which runs in a transaction, a statement which begins or ends
// one is an error: BEGIN, START TRANSACTION, COMMIT, END, ROLLBACK or ABORT.
// It would break the migration's transaction: a COMMIT, for example, commits
// the earlier statements before the migration is recorded, so a failure
// after it leaves them applied. ROLLBACK TO a savepoint is allowed. To run
// statements in transactions of your own, mark the section notransaction.
// Such a section must end each transaction it begins, since the migration is
// recorded after it, on the same connection, and an open transaction would
// be rolled back with the record. It can't end a transaction it didn't begin
// either.
//
// # Sources
//
// [FSMigrationSource] reads the ".sql" files directly in RootDir of an
// fs.FS, and ignores subdirectories and other files. With an embed.FS, the
// migrations are built into the program:
//
//	//go:embed migrations/*.sql
//	var migrations embed.FS
//
//	source := &migrasql.FSMigrationSource{FileSystem: migrations, RootDir: "migrations"}
//
// [DirMigrationSource] reads a directory on disk through an os.Root, so a
// symbolic link which leads outside the directory is an error.
// [MemoryMigrationSource] holds migrations built in Go. Each of their
// statements is sent as one string, as written. Their checksum covers
// UpStatements, and their errors have no line numbers.
//
// A source of your own implements Load. If it does slow work, such as
// reading from a network, it should stop with an error when its context
// ends. The Migrator sorts the migrations of every source and checks their
// IDs, so a source can't break the rules.
//
// # Applying and Rolling Back
//
// [Migrator.Exec] with [Up] applies the pending migrations in ascending order
// of ID. ExecOptions.Target stops after that migration, which must be in the
// source, and ExecOptions.Max applies at most that many.
//
// Exec with [Down] rolls back applied migrations, the most recently applied
// first. With empty ExecOptions, it rolls back only the most recently
// applied migration. ExecOptions.Max rolls back at most that many.
// ExecOptions.Target, which must be applied, rolls back the migrations
// applied after it and keeps it applied. ExecOptions.All rolls back all of
// them:
//
//	rolledBack, err := migrator.Exec(ctx, migrasql.Down, migrasql.ExecOptions{All: true})
//
// Exec returns the migrations which completed, which are fewer than planned
// when one fails. [Migrator.Plan] returns the migrations which Exec would run
// with the same options, in order, without running them. [Migrator.Status]
// lists every migration in the source and the history table as [Pending],
// [Applied] or [Missing], with when it was applied, how long it took, and
// whether it was edited since. Neither Plan nor Status changes the database.
//
// Before they run anything, Plan, Exec and [Migrator.Mark] refuse migrations
// which are likely to be mistakes:
//
//   - An applied migration which is not in the source, such as one whose
//     file was deleted or which a newer release applied, is an error wrapping
//     [ErrMissing], unless Migrator.AllowMissing is set, which allows both,
//     and makes Exec and Mark report each one as [EventMissing]. Exec with
//     Down still fails if it has to roll one back, while Mark with Down
//     removes its record.
//   - A pending migration whose ID sorts before an applied one, as after
//     merging two branches which both add migrations, is an error wrapping
//     [ErrOutOfOrder], unless Migrator.AllowOutOfOrder is set. Down doesn't
//     check the order.
//   - Rolling back a migration without Down statements is an error wrapping
//     [ErrNoDown], unless Migrator.AllowNoDown is set, which then only
//     removes the migration from the history table. Mark doesn't check this.
//   - With Migrator.RejectChanged set, an applied migration whose Up section
//     was edited is an error wrapping [ErrChanged]; see Changed Migrations.
//     Mark doesn't check this.
//
// # Transactions and Failures
//
// Each migration runs in its own transaction, together with its history
// record. When a migration fails, its transaction is rolled back and the call
// stops; the migrations before it stay applied. MySQL and MariaDB commit each
// DDL statement as it runs, so on them a failed migration can leave its
// earlier DDL statements applied, even in a transaction. Keep each migration
// to one DDL statement where you can. CockroachDB does the same by default;
// see CockroachDB for the settings which stop it.
//
// Put statements which can't run inside a transaction in a migration of
// their own, with notransaction on its directive. Such a section has no
// transaction to roll back, so when one of its statements fails, the earlier
// ones stay applied. Its session settings, such as from SET, also carry over
// to the later migrations of the same call, so reset them at the end of the
// section. After a call which ran a notransaction section, the Migrator
// closes its connection instead of returning it to the pool, so those
// settings never reach other queries. Migrator.ReuseConnection turns this
// off, for an in-memory SQLite database, which closing the connection
// deletes.
//
// If the context of a call ends, the call stops with an error, and the
// transaction of the running migration is rolled back. The migrations which
// completed before it stay applied.
//
// # History Table
//
// Applied migrations are recorded in the table named by Migrator.Schema and
// Migrator.Table, [DefaultTable] unless set:
//
//	CREATE TABLE IF NOT EXISTS migrasql_migrations (
//		id VARCHAR(191) NOT NULL PRIMARY KEY,
//		applied_at VARCHAR(32) NOT NULL, -- UTC, such as 2026-03-12T12:00:00.000000Z
//		checksum VARCHAR(255),           -- SHA-256 of the Up section, in hex
//		duration_ms BIGINT               -- how long the Up statements took, or NULL
//	)
//
// The same SQL works on PostgreSQL, MySQL, MariaDB and SQLite, so nothing
// needs to be set for each database. applied_at is text in a fixed format,
// because no timestamp type behaves the same on all of them. duration_ms is
// rounded up to whole milliseconds, so it is at least 1, and is NULL for a
// migration which Mark recorded. The checksum column is wider than a SHA-256
// digest so that a later release can store another format, which this one
// never reports as changed. The Migrator always names the columns it reads
// and writes, so it ignores any column a later release adds.
//
// Exec and Mark create the table. Status and Plan only read it, so they also
// work on a read replica, and they treat every migration as pending when the
// table doesn't exist yet.
//
// Table and Schema are written into SQL without quotes, so they must be
// lowercase letters, digits and underscores, start with a letter or
// underscore, and be at most 63 characters. Schema is a schema in
// PostgreSQL, a database in MySQL, and an attached database in SQLite, and
// it must already exist. SQLite attaches a database to one connection only,
// so to use one as the Schema, call db.SetMaxOpenConns(1) and set
// ReuseConnection, so that the pool keeps that connection.
//
// # Changed Migrations
//
// The checksum of a migration read from a file covers the text of its Up
// section, from after the Up directive to the Down directive or the end of
// the file. The directive itself doesn't count, so adding notransaction to it
// doesn't change the checksum. Line endings, spaces and tabs at the ends of
// lines, and blank lines around the section don't count either, so a
// checkout with other line endings, an editor which strips trailing spaces,
// or a Down section added after the Up section doesn't change it. Any other
// edit to the section does, including to comments and indentation, and a
// comment added above the Down directive. The text is hashed as written, not
// as parsed, so a later release which splits or compacts statements
// differently doesn't change it.
//
// When an applied migration's Up section is edited, Status reports it as
// Changed, and Exec and Mark report [EventChanged] and carry on. An applied
// migration never runs again, so the edit has no effect on the database: put
// the change in a new migration and restore the file. With
// Migrator.RejectChanged set, Plan and Exec fail with [ErrChanged] instead,
// before they run anything.
//
// To keep an intended edit, such as a fixed comment, record the new checksum
// in two steps. First Mark Down with the migration applied just before the
// edited one as the Target, or with All if there is none. Then Mark Up with
// the Target set to the highest ID which the first step removed, so that no
// pending migration is recorded by mistake. Mark ignores RejectChanged, so it can
// make this repair. The migrations it records again get the current time and
// no duration.
//
// # Adopting an Existing Database
//
// A database whose schema was created before it used migrasql, by hand or by
// another tool, needs its history recorded rather than its migrations run.
// Write migrations which create the schema as it is, then Mark them as
// applied, with the last of them as the Target:
//
//	marked, err := migrator.Mark(ctx, migrasql.Up, migrasql.ExecOptions{Target: "0005_base.sql"})
//
// Mark chooses migrations as Exec would, and records each one with the
// current time, its checksum and no duration, without running a statement.
// The migrations after the Target stay pending, and Exec applies them as
// usual. Mark with Down removes records without rolling anything back: the
// most recent one, or more with Max, Target or All. A project moving from
// sql-migrate keeps its files, except where a file ends sql-migrate's
// transaction early with COMMIT and BEGIN. Such a section needs
// notransaction. If it did so to run a statement which can't run in a
// transaction, remove the COMMIT and BEGIN. If it did so to run the rest in a
// second transaction, keep the BEGIN, and move the COMMIT to the end of the
// section. It adopts its database the same way, with the last migration in
// sql-migrate's history as the Target.
//
// # Locking
//
// A lock makes migrators which start at the same time wait for each other.
// [PostgresLock] takes a session-level advisory lock, and [MySQLLock] uses
// GET_LOCK. Both are keyed by the history table, so migrators with a
// different Table or Schema don't wait for each other. Without a Schema, the
// key uses the current schema on PostgreSQL and the current database on
// MySQL. SQLite has no lock which outlasts a transaction, so leave
// Migrator.Lock nil for it and run one migrator at a time. [AutoLock] asks
// the database what it is on each call, then locks like PostgresLock or
// MySQLLock, or not at all on SQLite. It fails on any other database.
//
// Both locks wait as long as the context allows. The Migrator holds the lock
// for the whole call, on one connection. It releases the lock when the call
// ends, even if the call's context has ended, and allows the database 30
// seconds to respond. If releasing fails, it closes the connection, which
// ends the session and its lock.
//
// A deadline on the call's context limits the wait and the migrations
// together. To limit only the wait, give the lock a deadline of its own; the
// function which releases the lock gets another context, so the deadline
// doesn't reach it:
//
//	migrator.Lock = func(ctx context.Context, conn *sql.Conn, schema, table string) (func(context.Context) error, error) {
//		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
//		defer cancel()
//		return migrasql.PostgresLock(ctx, conn, schema, table)
//	}
//
// The lock needs one server session for the whole call. Connect to
// PostgreSQL directly or through a session-mode pool, not a transaction-mode
// pool such as PgBouncer with pool_mode=transaction, Supabase's port 6543 or
// Neon's "-pooler" host.
//
// A [LockFunc] of your own should take a lock which belongs to the session of
// the connection it is given, so that closing the connection releases it,
// and return a function which releases it. It may also prepare the
// connection, such as by changing a session setting which that function
// restores.
//
// # Errors
//
// A failed statement stops its migration. The error names the direction, the
// migration, and the statement's position and line, and wraps the driver's
// error for errors.As:
//
//	migrasql: up 0003_seed.sql: statement 2 of 3 on line 7: ERROR: duplicate key value violates unique constraint "users_pkey" (SQLSTATE 23505)
//
// When Plan, Exec or Mark refuse to run, the error wraps [ErrChanged],
// [ErrMissing], [ErrOutOfOrder] or [ErrNoDown], for errors.Is. Its message
// names the migrations, and the Migrator field which allows them, if there is
// one:
//
//	migrasql: pending migration "0004_phone.sql" is out of order, it sorts before applied migration "0005_index.sql"; set AllowOutOfOrder to apply it
//
// # Events and Logging
//
// Set Migrator.OnEvent to follow a call as it runs. With a Lock, every call
// reports [EventLockWaiting] before it asks for the lock, and [EventLocked]
// once it holds it. Exec and Mark then report [EventMissing] for each applied
// migration which is not in the source, when AllowMissing is set,
// [EventChanged] for each which was edited, and for each migration they run,
// [EventStarted] followed by [EventCompleted] or [EventFailed]. Exec also
// reports [EventStatement] after each statement, with its SQL, position, line
// and duration. Events from Mark have Marked set. OnEvent runs on the
// goroutine which made the call and, apart from EventLockWaiting, while the
// lock is held, so it should return quickly.
//
// EventLockWaiting comes on every call with a Lock, even when no other
// Migrator holds the lock. To report only a wait which lasts, start a timer
// on it, and stop the timer on EventLocked and when the call returns, since a
// lock which fails reports no EventLocked:
//
//	var waiting *time.Timer
//	migrator.OnEvent = func(event migrasql.Event) {
//		switch event.Kind {
//		case migrasql.EventLockWaiting:
//			waiting = time.AfterFunc(time.Second, func() { log.Print("waiting for another migrator") })
//		case migrasql.EventLocked:
//			waiting.Stop()
//		}
//	}
//
// [LogEvents] logs each event with log/slog:
//
//	migrator.OnEvent = migrasql.LogEvents(slog.Default())
//
// Started and completed migrations are logged at INFO, changed and missing
// migrations at WARN, failures at ERROR, and statements and lock waits at
// DEBUG. Only the statement records include SQL, which can contain secrets
// such as passwords, so enable the debug level only where that is
// acceptable.
//
// # Testing
//
// Loading the migrations in a test catches files which don't parse and IDs
// which break the rules, before they reach a database. Check in package
// github.com/novabyte/migrasql/pgcheck also finds PostgreSQL statements which
// need notransaction:
//
//	func TestMigrations(t *testing.T) {
//		all, err := source.Load(t.Context())
//		if err != nil {
//			t.Fatal(err)
//		}
//		for _, warning := range pgcheck.Check(all) {
//			t.Error(warning)
//		}
//	}
//
// To check that every Down section works, and leaves a database which the Up
// sections apply to again, apply the migrations to a new, empty database,
// roll them all back, and apply them again:
//
//	migrator := &migrasql.Migrator{DB: db, Source: source}
//	steps := []struct {
//		direction migrasql.MigrationDirection
//		opts      migrasql.ExecOptions
//	}{
//		{migrasql.Up, migrasql.ExecOptions{}},
//		{migrasql.Down, migrasql.ExecOptions{All: true}},
//		{migrasql.Up, migrasql.ExecOptions{}},
//	}
//	for _, step := range steps {
//		if _, err := migrator.Exec(t.Context(), step.direction, step.opts); err != nil {
//			t.Fatalf("%s: %v", step.direction, err)
//		}
//	}
//
// A migration without Down statements fails the rollback with ErrNoDown,
// unless AllowNoDown is set. If the first migration has none on purpose,
// such as one which creates the whole schema, roll back to it instead, with
// ExecOptions.Target set to its ID. For an in-memory SQLite database, call
// db.SetMaxOpenConns(1) so that every query reaches the same database, and
// set ReuseConnection.
//
// # PostgreSQL
//
// PostgreSQL refuses to run some statements inside a transaction, so put them
// in a section marked notransaction. They include CREATE INDEX CONCURRENTLY,
// DROP INDEX CONCURRENTLY, REINDEX ... CONCURRENTLY, REINDEX SCHEMA, DATABASE
// and SYSTEM, ALTER TABLE ... DETACH PARTITION ... CONCURRENTLY, VACUUM,
// CLUSTER without a table name, REPACK without a table name or with
// CONCURRENTLY or ANALYZE, CREATE and DROP DATABASE, ALTER DATABASE ... SET
// TABLESPACE, CREATE and DROP TABLESPACE, CREATE SUBSCRIPTION unless
// create_slot or connect is false, ALTER SUBSCRIPTION ... REFRESH
// PUBLICATION, and SET, ADD or DROP PUBLICATION unless refresh is false, DROP
// SUBSCRIPTION, ALTER SYSTEM, and DISCARD ALL.
// Package pgcheck finds these by their keywords, so it can't see statements
// run by a DO block or a function. A failed CREATE INDEX CONCURRENTLY leaves
// an invalid index behind, so make the migration safe to run again:
//
//	-- +migrate Up notransaction
//	DROP INDEX CONCURRENTLY IF EXISTS users_email_idx;
//	CREATE INDEX CONCURRENTLY users_email_idx ON users (email);
//
//	-- +migrate Down notransaction
//	DROP INDEX CONCURRENTLY IF EXISTS users_email_idx;
//
// A migration which waits for a lock on a busy table blocks every query
// queued behind it, so limit the wait inside its transaction:
//
//	-- +migrate Up
//	SET LOCAL lock_timeout = '5s';
//	ALTER TABLE users ADD COLUMN email text;
//
// A plain SET lasts for the rest of the session, as do other changes to
// search_path and role. A notransaction section has no transaction for SET
// LOCAL, so it should RESET what it sets. Without Migrator.Schema, the
// history table goes in the first existing schema of the search_path, so set
// Schema if migrations change the search_path. The pgx driver prepares
// statements on the server by default; for a pooler which doesn't support
// that, add default_query_exec_mode=simple_protocol to the URL.
//
// Amazon RDS and Aurora, Cloud SQL, AlloyDB, Neon, Supabase, TimescaleDB and
// Citus behave like PostgreSQL. YugabyteDB needs a version with advisory locks
// turned on. Amazon Redshift and Aurora DSQL are not supported.
//
// # CockroachDB
//
// CockroachDB has no lock which lasts for a session: it has no
// pg_advisory_lock, and its pg_try_advisory_lock always succeeds without
// locking. So PostgresLock fails on it and AutoLock refuses it. Leave
// Migrator.Lock nil and run one migrator at a time, or use a LockFunc of your
// own. CockroachDB v26.3 and later have transaction-level advisory locks, in
// preview, which a LockFunc can hold for the whole call in a transaction on a
// second connection, as in the CockroachDB example of LockFunc.
//
// Two session settings, on by default in recent versions, break the
// transaction of each migration, so turn them off for migrations:
//
//   - Since v25.2, autocommit_before_ddl commits the open transaction before
//     each DDL statement. A migration which fails part way then leaves its
//     earlier statements applied but not recorded, and applying it again
//     fails.
//   - Since v26.1, create_table_with_schema_locked creates each table
//     schema-locked, and a later migration can't alter a schema-locked table
//     inside its transaction. Tables created without it lose the faster path
//     it gives changefeeds.
//
// With the pgx driver, turn both off in the database URL, as in
// postgres://root@localhost:26257/app?autocommit_before_ddl=off&create_table_with_schema_locked=off,
// which also works with v24.1, which ignores the second setting it lacks. Or
// set them in a LockFunc which resets them when it unlocks, as in the
// CockroachDB example of LockFunc.
//
// # MySQL and MariaDB
//
// Strings are read the standard SQL way, as PostgreSQL and SQLite read them,
// so write a quote inside a string by doubling it, which MySQL accepts in
// every SQL mode. A backslash doesn't escape a quote, so a quote after a
// backslash ends the string early and splits the statement in the wrong
// place:
//
//	ALTER TABLE users MODIFY email varchar(255) COMMENT 'the user''s login email';
//
// Write comments with "-- ". A '#' starts a comment only at the start of a
// line, and only when whitespace follows it; any other '#' is read as SQL. Names in
// backticks are quoted names, on every database, so they may contain ';',
// "--" or quotes.
//
// Write stored programs with ordinary ';' separators, without DELIMITER. If
// a body is a single IF, WHILE, LOOP, REPEAT or FOR statement, wrap it in
// BEGIN ... END, or its first ';' ends the statement:
//
//	CREATE TRIGGER users_default_name BEFORE INSERT ON users FOR EACH ROW
//	BEGIN
//		IF NEW.name IS NULL THEN SET NEW.name = 'unknown'; END IF;
//	END;
//
// # SQLite
//
// Quote names with double quotes, such as "end date", not with square
// brackets, which are read as punctuation with SQL inside them.
//
// Changes which ALTER TABLE can't make need the table rebuilt. Turn foreign
// keys off for the rebuild, or dropping the old table deletes its rows first
// and runs any ON DELETE CASCADE actions. PRAGMA foreign_keys has no effect
// inside a transaction, so mark the section notransaction, and begin and
// commit the transaction yourself:
//
//	-- +migrate Up notransaction
//	PRAGMA foreign_keys = OFF;
//	BEGIN;
//	CREATE TABLE users_new (id INTEGER PRIMARY KEY, name TEXT NOT NULL);
//	INSERT INTO users_new (id, name) SELECT id, name FROM users;
//	DROP TABLE users;
//	ALTER TABLE users_new RENAME TO users;
//	CREATE INDEX users_name_idx ON users (name);
//	COMMIT;
//	PRAGMA foreign_keys = ON;
//
// Dropping the old table also drops its indexes and triggers, so create them
// again after the rename. Run PRAGMA foreign_key_check yourself afterwards,
// since it reports problems as rows, which migrasql doesn't read. The
// migration is recorded after your COMMIT, so if the process stops between
// the two, the rebuild is applied but not recorded. If a statement fails,
// the Migrator closes the connection, which rolls back your open transaction
// and keeps the PRAGMA from reaching later queries.
package migrasql
