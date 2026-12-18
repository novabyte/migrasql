# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html). Until v1.0.0, a minor release may change the API; each such change is listed under Changed or Removed and starts with **Breaking:**.

## [Unreleased]

The first preview release will be v0.9.0. It requires Go 1.26 or later.

### Added

- Applies plain SQL migrations with any `database/sql` driver for PostgreSQL and compatible databases, MySQL, MariaDB, or SQLite, using only the Go standard library. Each file has an Up section and an optional Down section, and files written for sql-migrate work as they are.
- Splits files into statements without markers, including PostgreSQL dollar-quoted and `BEGIN ATOMIC` bodies, and the `BEGIN ... END` bodies of triggers, procedures, functions, and events. Client commands such as psql's `\set`, `COPY ... FROM STDIN`, and `DELIMITER` are errors.
- Runs each migration in a transaction together with its history record, or outside one when marked `notransaction`, and records applied migrations in one history table whose SQL is the same on every supported database. Each record holds when the migration was applied, its checksum, and how long its Up statements took, which `MigrationStatus.Duration`, `status`, and `status -json` show.
- Locks with a PostgreSQL advisory lock or MySQL's `GET_LOCK`, or asks the database which applies with `AutoLock`, so migrators that start at the same time wait for each other.
- Reports applied migrations that were edited, by a checksum of their Up section's text, as a warning or, with `RejectChanged`, an error. Line endings, trailing spaces, and adding a Down section don't count as edits. Missing files, out-of-order migrations, and rollbacks without Down statements are errors unless allowed, and wrap `ErrChanged`, `ErrMissing`, `ErrOutOfOrder`, or `ErrNoDown`.
- `Status`, `Plan`, `Exec`, and `Mark`, progress events through `OnEvent`, and `LogEvents` for `log/slog`. `Exec` with `Down` rolls back only the most recently applied migration unless `ExecOptions` sets `Max`, `Target`, or `All`.
- Package `pgcheck` finds statements PostgreSQL won't run inside a transaction, without a database.
- Package `cli` is the command line tool as a library, with the commands `up`, `down`, `redo`, `reset`, `status`, `mark`, `unmark`, `new`, `validate`, and `version`, and can run an application's embedded migrations as its own subcommand. Command `migrasql` builds it with the pgx driver.
