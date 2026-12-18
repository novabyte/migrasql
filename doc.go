// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

// Package migrasql applies SQL schema migrations with database/sql. It has no
// dependencies beyond the standard library, and works with any driver for
// PostgreSQL and compatible databases, MySQL, MariaDB or SQLite.
//
// A migration is a ".sql" file whose statements follow a "-- +migrate Up"
// comment, with an optional "-- +migrate Down" section to roll it back:
//
//	-- +migrate Up
//	CREATE TABLE users (id UUID PRIMARY KEY, name TEXT NOT NULL);
//
//	-- +migrate Down
//	DROP TABLE users;
//
// Migrations come from a [MigrationSource]: [FSMigrationSource] reads any
// fs.FS, such as an embed.FS, [DirMigrationSource] reads a directory and
// [MemoryMigrationSource] holds them in memory. A [Migrator] applies them to a
// database, records each one in a history table, and can report their Status,
// Plan what would run, roll them back or Mark them as applied without running
// them. Use Migrator.Lock with [PostgresLock] or [MySQLLock] so that concurrent
// migrators wait for each other if needed, or [AutoLock] to have the database
// asked which of them applies:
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
// in a test. Package github.com/novabyte/migrasql/cli provides the same as a
// command line tool, and github.com/novabyte/migrasql/cmd/migrasql builds it
// with the pgx driver for PostgreSQL. An application server can use package
// cli to run its embedded migrations as a "migrate" subcommand of its own,
// with its Migrator.
//
// # Migration Files
//
// Each file is one migration, and its filename is its ID. Migrations are
// applied in the order of their IDs, compared as plain text, so start each
// name with a timestamp, such as "20260312120000_create_users.sql", or with a
// zero-padded number, such as "0001_create_users.sql". An ID may only use
// ASCII letters, digits, '.', '_' and '-', may be at most 191 characters, and
// must be unique ignoring case. Numbered IDs whose text order contradicts
// their numbers, such as "2_a.sql" and "10_b.sql", are an error.
//
// Directives are matched without regard to case, and can also be written as
// "/* +migrate Up */". The Up directive is required and the Down directive is
// optional; each may appear once, in either order, and SQL before the first
// one is an error. "notransaction" after a direction, as in
// "-- +migrate Up notransaction", runs that section outside a transaction.
// The sql-migrate directives "+migrate StatementBegin" and
// "+migrate StatementEnd" are accepted and ignored, so files written for
// sql-migrate work as they are.
//
// Statements end with ';'. A ';' inside a string, a quoted name, a comment,
// parentheses, a PostgreSQL dollar-quoted body, or the BEGIN ... END body of
// a trigger, procedure, function or event doesn't end the statement, so
// routine bodies need no special markers. The same goes for PostgreSQL BEGIN
// ATOMIC bodies, MariaDB BEGIN NOT ATOMIC blocks and the actions of a
// PostgreSQL CREATE RULE ... DO INSTEAD (...; ...). Comments are removed,
// except MySQL's "/*! */", MariaDB's "/*M! */" and optimizer hints "/*+ */",
// which the database reads.
//
// Statements are sent to the database itself, not through a client such as
// psql or mysql, so client commands are errors: psql meta-commands such as
// \set and \connect, COPY ... FROM STDIN, and the mysql client's DELIMITER.
// Files may use LF, CRLF or CR line endings, and may start with a UTF-8 byte
// order mark.
//
// # Sources
//
// [FSMigrationSource] reads the ".sql" files directly in RootDir of any
// fs.FS, and ignores subdirectories and other files. With an embed.FS the
// migrations are built into the program, so it carries them wherever it is
// deployed:
//
//	//go:embed migrations/*.sql
//	var migrations embed.FS
//
//	source := &migrasql.FSMigrationSource{FileSystem: migrations, RootDir: "migrations"}
//
// [DirMigrationSource] reads a directory on disk through an os.Root, so a
// symbolic link which leads outside the directory is an error.
// [MemoryMigrationSource] holds migrations built in Go. Each of their
// statements is sent as written, one string each, their checksum covers
// UpStatements, and their errors have no line numbers.
//
// A source of your own implements Load, which should stop with an error when
// its context ends if it does slow work, such as reading from a network.
// Whatever the source, the Migrator sorts the migrations and checks their IDs
// again, so a source can't break the rules.
//
// # Applying and Rolling Back
//
// [Migrator.Exec] with [Up] applies the pending migrations in ascending order
// of their IDs. ExecOptions.Target stops after that migration, which must be
// in the source, and ExecOptions.Max applies at most that many. Exec with
// [Down] rolls back applied migrations, the most recently applied first. With
// no options it rolls back only the most recently applied migration:
// ExecOptions.Max rolls back at most that many, ExecOptions.Target rolls back
// the migrations applied after it and leaves it applied, and ExecOptions.All
// rolls back every applied migration:
//
//	rolledBack, err := migrator.Exec(ctx, migrasql.Down, migrasql.ExecOptions{All: true})
//
// Exec returns the migrations which completed, which are fewer than it
// planned when one fails. [Migrator.Plan] returns the migrations which Exec
// would run with the same options, in the order it would run them, without
// running them. [Migrator.Status] lists every migration in the source and the
// history table as [Pending], [Applied] or [Missing], with when it was
// applied, how long it took, and whether it was changed since. Neither
// changes the database.
//
// Before they run anything, Plan, Exec and [Migrator.Mark] refuse migrations
// which are likely to be mistakes:
//
//   - An applied migration which is not in the source, such as one whose file
//     was deleted or which a newer release applied, is an error wrapping
//     [ErrMissing], unless Migrator.AllowMissing is set. Down still fails if
//     it would have to roll one back.
//   - A pending migration whose ID sorts before an applied one, as after
//     merging two branches which both add migrations, is an error wrapping
//     [ErrOutOfOrder], unless Migrator.AllowOutOfOrder is set. Down doesn't
//     check the order.
//   - Rolling back a migration without Down statements is an error wrapping
//     [ErrNoDown], unless Migrator.AllowNoDown is set, which then only removes
//     the migration from the history table. Mark doesn't check this.
//   - An applied migration whose Up section was edited is an error wrapping
//     [ErrChanged] only when Migrator.RejectChanged is set; see Changed
//     Migrations.
//
// # Transactions and Failures
//
// Each migration runs in its own transaction together with its history
// record. A failed migration is rolled back with its record and the run
// stops there; the migrations before it stay applied. MySQL and MariaDB
// commit each DDL statement as it runs, so on them a failed migration can
// leave its earlier DDL statements applied even inside a transaction. Keep
// each migration to one DDL statement where you can.
//
// Put statements which can't run inside a transaction in their own migration
// marked notransaction. Such a migration has no transaction to roll back, so
// its earlier statements stay applied when one fails. Its statements can also
// change settings for the rest of the session, such as with SET, which carry
// over to the later migrations of the same call, so reset them at the end of
// the migration. After a call which ran a notransaction migration, the
// Migrator closes its connection instead of returning it to the pool, so
// those settings never reach other queries. Set Migrator.ReuseConnection for
// an in-memory SQLite database, which closing the connection deletes.
//
// If the context of a call ends, the call stops with an error, and the
// transaction of the migration which was running is rolled back. The
// migrations which completed before it stay applied.
//
// # History Table
//
// Applied migrations are recorded in the table named by Migrator.Table and
// Migrator.Schema, [DefaultTable] unless set:
//
//	CREATE TABLE IF NOT EXISTS migrasql_migrations (
//		id VARCHAR(191) NOT NULL PRIMARY KEY,
//		applied_at VARCHAR(32) NOT NULL, -- UTC, such as 2026-03-12T12:00:00.000000Z
//		checksum VARCHAR(255),           -- SHA-256 of the Up section, in hex
//		duration_ms BIGINT               -- how long the Up statements took, or NULL
//	)
//
// The same SQL works on PostgreSQL, MySQL, MariaDB and SQLite, so no setting
// depends on the database. applied_at is text in a fixed format, because no
// timestamp type behaves the same way on all of them. duration_ms is rounded
// up to a whole millisecond, and is NULL for a migration which Mark recorded.
// The checksum column is wider than a SHA-256 digest, so that a later release
// can store another format, which this one never reports as changed. The
// Migrator names the columns it reads and writes, so it ignores any column a
// later release adds. Exec and Mark create the table; Status and Plan only
// read it, so they also work on a read replica, and report every migration as
// pending when the table doesn't exist yet.
//
// Table and Schema are written into SQL without quotes, so they must be
// lowercase letters, digits and underscores, start with a letter or
// underscore, and be at most 63 characters. Schema is a schema in PostgreSQL,
// a database in MySQL, and an attached database in SQLite, and it must
// already exist. A SQLite database is attached to one connection, so limit the
// pool to it with db.SetMaxOpenConns(1).
//
// # Changed Migrations
//
// The checksum of a migration read from a file covers the text of its Up
// section, from after the Up directive to the next directive or the end of
// the file. Line endings, spaces and tabs at the ends of lines, and blank
// lines around the section don't count, so a checkout with other line
// endings, an editor which strips trailing spaces, or adding a Down section
// doesn't change it. Any other edit to the section does, including to its
// comments and indentation. The text is hashed as written rather than as the
// statements parsed from it, so a later release which splits or compacts
// statements differently doesn't change it either.
//
// When an applied migration's Up section is edited, Status reports it as
// Changed, and Exec reports [EventChanged] and carries on. An applied
// migration never runs again, so the edit has no effect on the database; put
// the change in a new migration and restore the file. With
// Migrator.RejectChanged, Plan and Exec fail with [ErrChanged] instead,
// before they run anything.
//
// To keep an intended edit, such as a fixed comment, record the new checksum:
// Mark Down with the migration before the edited one as the Target, or with
// All if there is none, then Mark Up with the last applied migration as the
// Target, so no pending migration is recorded by mistake. Mark ignores
// RejectChanged, so it can repair the history table.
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
// current time and its checksum without running a statement. The migrations
// after the Target stay pending, and Exec applies them as usual. Mark with
// Down removes records without rolling anything back, the most recent one
// unless Max, Target or All choose more. A project moving from
// sql-migrate, whose files work as they are, adopts its database the same
// way, with the last migration in sql-migrate's history as the Target.
//
// # Locking
//
// A lock makes migrators which start at the same time wait for each other.
// PostgresLock takes a session-level advisory lock and MySQLLock uses
// GET_LOCK. Both are keyed by the history table, so migrators with a
// different Table or Schema don't wait for each other. Without a Schema the
// key uses the current schema on PostgreSQL and the current database on
// MySQL. SQLite has no lock which lasts across transactions, so leave
// Migrator.Lock nil for it and run one migrator at a time. AutoLock asks the
// database which it is on each call, locks like PostgresLock or MySQLLock,
// or not at all on SQLite, and fails on any other database.
//
// Both locks wait as long as the context allows, so give the call a context
// with a deadline to limit the wait. The Migrator holds the lock for the whole
// call, on one connection, and releases it when the call ends, even when its
// context has ended, allowing the database 30 seconds to respond. If releasing
// fails, it closes the connection, which ends the session and its lock.
//
// The lock needs one server session for the whole call. Connect to PostgreSQL
// directly or through a session-mode pool, not a transaction-mode pool such
// as PgBouncer with pool_mode=transaction, Supabase's port 6543 or Neon's
// "-pooler" host.
//
// A [LockFunc] of your own must take a lock which belongs to the session of
// the connection it is given, so that closing the connection releases it, and
// return the function which releases it.
//
// # Errors
//
// A statement which fails stops its migration, with an error which names the
// direction, the migration, and the statement's position and line, and wraps
// the driver's error, so errors.As finds it:
//
//	migrasql: up 0003_seed.sql: statement 2 of 3 on line 7: ERROR: duplicate key value violates unique constraint "users_pkey" (SQLSTATE 23505)
//
// When Plan, Exec or Mark refuse to run, the error wraps [ErrChanged],
// [ErrMissing], [ErrOutOfOrder] or [ErrNoDown], so the reason can be checked
// with errors.Is. The message names the migrations, and the Migrator field
// which allows them:
//
//	migrasql: pending migration "0004_phone.sql" is out of order, it sorts before applied migration "0005_index.sql"; set AllowOutOfOrder to apply it
//
// # Events and Logging
//
// Set Migrator.OnEvent to follow a call as it runs. With a Lock, every call
// reports [EventLockWaiting] before it asks for the lock and [EventLocked] once
// it holds it. Exec and Mark then report EventChanged for each applied
// migration which was edited, and for each migration they run,
// [EventStarted], then [EventCompleted], or [EventFailed] with the error. Exec
// also reports [EventStatement] after each statement, with its SQL, its
// position and line, and how long it took. The events of Mark have Marked
// set. OnEvent is called on the goroutine which made the call and, apart
// from EventLockWaiting, while the lock is held, so it should return quickly.
//
// [LogEvents] logs each event with log/slog:
//
//	migrator.OnEvent = migrasql.LogEvents(slog.Default())
//
// Migrations which start and complete are logged at INFO, changed migrations
// at WARN, failures at ERROR, and statements and waits for the lock at DEBUG.
// Only the statement records include SQL, which can contain secrets such as
// passwords, so enable the debug level only where that is acceptable.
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
// To check that every Down section runs, and leaves a database which the Up
// sections apply to again, apply the migrations to a new, empty database,
// roll them all back, and apply them again:
//
//	migrator := &migrasql.Migrator{DB: db, Source: source}
//	for _, step := range []struct {
//		direction migrasql.MigrationDirection
//		opts      migrasql.ExecOptions
//	}{{migrasql.Up, migrasql.ExecOptions{}}, {migrasql.Down, migrasql.ExecOptions{All: true}}, {migrasql.Up, migrasql.ExecOptions{}}} {
//		if _, err := migrator.Exec(t.Context(), step.direction, step.opts); err != nil {
//			t.Fatalf("%s: %v", step.direction, err)
//		}
//	}
//
// A migration without Down statements fails the rollback with ErrNoDown,
// unless AllowNoDown is set. For an in-memory SQLite database, call
// db.SetMaxOpenConns(1) so that every query reaches the same database, and set
// ReuseConnection, since closing the connection deletes it.
//
// # PostgreSQL
//
// PostgreSQL refuses to run these statements inside a transaction, so put each
// in a migration marked notransaction: CREATE INDEX CONCURRENTLY, DROP INDEX
// CONCURRENTLY, REINDEX ... CONCURRENTLY, REINDEX SCHEMA, DATABASE and
// SYSTEM, ALTER TABLE ... DETACH PARTITION ... CONCURRENTLY, VACUUM, CLUSTER
// without a table name, CREATE and DROP DATABASE, ALTER DATABASE ... SET
// TABLESPACE, CREATE and DROP TABLESPACE, CREATE SUBSCRIPTION unless
// create_slot or connect is false, DROP SUBSCRIPTION, and ALTER SYSTEM.
// Package pgcheck finds them by their keywords, so it can't see statements
// run by a DO block or a function. A failed CREATE INDEX CONCURRENTLY leaves an
// invalid index behind, so make the migration safe to run again:
//
//	-- +migrate Up notransaction
//	DROP INDEX CONCURRENTLY IF EXISTS users_email_idx;
//	CREATE INDEX CONCURRENTLY users_email_idx ON users (email);
//
//	-- +migrate Down notransaction
//	DROP INDEX CONCURRENTLY IF EXISTS users_email_idx;
//
// A migration which waits for a busy table blocks every query queued behind
// it, so limit the wait inside its transaction:
//
//	-- +migrate Up
//	SET LOCAL lock_timeout = '5s';
//	ALTER TABLE users ADD COLUMN email text;
//
// A plain SET lasts for the rest of the session, as do changes to search_path
// and role, so a notransaction migration, which has no transaction for SET
// LOCAL, should RESET what it sets. Without Migrator.Schema the history table
// goes in the first schema of the search_path, so set Schema if migrations
// change the search_path. The pgx driver prepares statements on the server by
// default; for a pooler which doesn't support that, add
// default_query_exec_mode=simple_protocol to the URL.
//
// Amazon RDS and Aurora, Cloud SQL, AlloyDB, Neon, Supabase, TimescaleDB and
// Citus behave like PostgreSQL. CockroachDB accepts pg_advisory_lock but
// doesn't lock, so run one migrator at a time on it. YugabyteDB needs a
// version with advisory locks turned on. Amazon Redshift and Aurora DSQL are
// not supported.
//
// # MySQL and MariaDB
//
// Strings are read the standard SQL way, as PostgreSQL and SQLite read them,
// so write a quote inside a string by doubling it, which MySQL accepts in
// every SQL mode. A backslash before a quote doesn't escape it, so it ends
// the string early and splits the statement in the wrong place:
//
//	ALTER TABLE users MODIFY email varchar(255) COMMENT 'the user''s login email';
//
// Write comments with "-- ". A '#' starts a comment only at the start of a
// line and when followed by a space or the end of the line; any other '#' is
// read as SQL. Names in backticks are quoted names, on every database, so
// they may contain ';', "--" or quotes.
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
// inside a transaction, so mark the migration notransaction, and begin and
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
// the two, the rebuild is applied but not recorded. If a statement fails, the
// connection is closed, so your open transaction is rolled back and the
// PRAGMA doesn't carry over to later queries.
package migrasql
