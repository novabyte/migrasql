// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

/*
Package migrasql applies SQL schema migrations with database/sql. It has no
dependencies beyond the standard library, and works with any driver for
PostgreSQL and compatible databases, MySQL, MariaDB or SQLite.

A migration is a ".sql" file whose statements follow a "-- +migrate Up"
comment, with an optional "-- +migrate Down" section to roll it back:

	-- +migrate Up
	CREATE TABLE users (id UUID PRIMARY KEY, name TEXT NOT NULL);

	-- +migrate Down
	DROP TABLE users;

Migrations come from a MigrationSource: FSMigrationSource reads any fs.FS,
such as an embed.FS, DirMigrationSource reads a directory and
MemoryMigrationSource holds them in memory. A Migrator applies them to a
database, records each one in a history table, and can report their Status,
Plan what would run, roll them back or Mark them as applied without running
them. Use Migrator.Lock with PostgresLock or MySQLLock so that concurrent
migrators wait for each other if needed, or AutoLock to have the database
asked which of them applies. Package github.com/novabyte/migrasql/pgcheck
finds statements which PostgreSQL won't run inside a transaction, without a
database, for example in a test.

Package github.com/novabyte/migrasql/cli provides the same as a command line
tool, and github.com/novabyte/migrasql/cmd/migrasql builds it with the pgx
driver for PostgreSQL. An application server can use package cli to run its
embedded migrations as a "migrate" subcommand of its own, with its Migrator.
*/
package migrasql
