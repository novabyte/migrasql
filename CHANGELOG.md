# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html). Until v1.0.0, a minor release may change the API; each such change is listed under Changed or Removed and starts with **Breaking:**.

## [Unreleased]

### Changed

- **Breaking:** `cli`: the command line can no longer override settings the program provides. With the program's database, in `Options.Migrator.DB` or `Options.OpenDB`, there is no `-url`, `-url-env`, or `-driver`. When the `Migrator` sets `Table`, `Schema`, or `Lock`, there is no `-table`, `-schema`, or `-lock`. To keep a setting adjustable, leave it unset or add your own flag with `Options.Flags`.
- **Breaking:** Migration files: `BEGIN`, `START TRANSACTION`, `COMMIT`, `END`, `ROLLBACK`, and `ABORT` are errors in a section which runs in a transaction. They broke the migration's transaction, so a failure after them left earlier statements applied but not recorded. Remove them, and mark the section `notransaction` if it can't run in one transaction. A `notransaction` section must end each transaction it begins, and can't end one it didn't begin. This affects sql-migrate files which split a migration with `COMMIT; BEGIN;`; the package docs show how to rewrite them.
- `cli`: with embedded migrations, `new` fails when its directory doesn't exist, instead of creating it.
- Sources: `Load` reports every file which doesn't parse, one per line, instead of stopping at the first, so `validate` lists them all.
- Error hints: `AutoLock` on CockroachDB says it has no session lock and suggests running without one. `Down` on a migration missing from the source also suggests running the release which has it.

### Added

- `cli`: `Options.OpenDB` opens the program's database only for commands which need one, so `help` and `validate` work without it.
- `cli`: `Options.Flags` adds the program's own flags, such as `-config`.
- `cli`: `Options.Args` sets the arguments for `Main`, so a subcommand such as `app migrate` gets its signal handling and exit statuses.
- `EventMissing`: `Exec` and `Mark` report each applied migration which `AllowMissing` lets them ignore, such as one a newer release applied. The command line tool prints a warning, and `LogEvents` logs it at WARN.

### Fixed

- Documentation: CockroachDB has no `pg_advisory_lock`, so `PostgresLock` fails there; the docs said it locked nothing but succeeded. They now also explain two settings to turn off for migrations: `autocommit_before_ddl`, which since v25.2 can leave a failed migration half applied, and `create_table_with_schema_locked`, which since v26.1 stops later migrations from altering tables. There's a `LockFunc` example that handles all three.

## [0.9.0] - 2026-12-18

The first preview release. It requires Go 1.26 or later. The library has no dependencies outside the standard library; the `migrasql` command adds the pgx driver.

### Added

- Plain SQL migration files: an Up section after `-- +migrate Up` and an optional Down section after `-- +migrate Down`. Files written for sql-migrate work as they are. Migrations run in the text order of their filenames, and numbered names whose text order contradicts their numbers, such as `2_a.sql` and `10_b.sql`, are an error.
- Statement splitting without markers: a `;` inside a string, a quoted name, a comment, parentheses, a dollar-quoted body, or the `BEGIN ... END` body of a trigger, procedure, function, or event doesn't end a statement. Client commands, such as psql's `\set`, `COPY ... FROM STDIN`, and the mysql client's `DELIMITER`, are errors.
- Sources: `FSMigrationSource` reads any `fs.FS`, such as an `embed.FS`, `DirMigrationSource` reads a directory, and `MemoryMigrationSource` holds migrations built in Go.
- `Migrator`: `Exec` applies or rolls back migrations, `Status` lists them as pending, applied, or missing, `Plan` returns what `Exec` would run, and `Mark` records or removes migrations without running them. `Exec` with `Down` rolls back one migration unless `ExecOptions` sets `Max`, `Target`, or `All`.
- Transactions: each migration runs in a transaction together with its history record, unless it is marked `notransaction`. After a `notransaction` migration, the connection is closed rather than returned to the pool, so its session settings don't reach other queries.
- One history table, `migrasql_migrations` by default, created with the same SQL on PostgreSQL, MySQL, MariaDB, and SQLite. It records when each migration was applied, a checksum of its Up section, and how long it took.
- Locks: `PostgresLock` and `MySQLLock` make migrators that start at the same time wait for each other, and `AutoLock` asks the database which one applies.
- Guard rails: an edited migration is reported by its checksum, as a warning or, with `RejectChanged`, an error. Missing files, out-of-order migrations, and rollbacks without Down statements are errors unless `AllowMissing`, `AllowOutOfOrder`, or `AllowNoDown` is set. The errors wrap `ErrChanged`, `ErrMissing`, `ErrOutOfOrder`, and `ErrNoDown`. With `AllowMissing`, `Mark` with `Down` removes the record of a migration whose file is gone.
- Progress: `Migrator.OnEvent` reports each migration, statement, and wait for the lock, and `LogEvents` logs them with `log/slog`.
- Package `pgcheck`: `Check` finds statements PostgreSQL won't run inside a transaction, such as `CREATE INDEX CONCURRENTLY`, `VACUUM`, and PostgreSQL 19's `REPACK (CONCURRENTLY)`, without a database, so a test can catch them.
- Package `cli`: the command line tool as a library, with the commands `up`, `down`, `redo`, `reset`, `status`, `mark`, `unmark`, `new`, `validate`, and `version`. It picks the driver and the lock from the database URL, never prints the URL, and can run an application's embedded migrations as its own `migrate` subcommand.
- Command `migrasql`: package `cli` with the pgx driver for PostgreSQL, ready for `go get -tool`.

[Unreleased]: https://github.com/novabyte/migrasql/compare/v0.9.0...HEAD
[0.9.0]: https://github.com/novabyte/migrasql/releases/tag/v0.9.0
