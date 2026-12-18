// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

// Package cli is the migrasql command line tool, as a library. It depends only
// on the standard library and migrasql, and opens databases with the
// database/sql drivers which the program registers.
//
// The ready-made tool in github.com/novabyte/migrasql/cmd/migrasql includes
// only the pgx driver for PostgreSQL. To use another driver, or migrations
// embedded in the program, write a small main package which imports the
// driver and calls [Main]:
//
//	package main
//
//	import (
//		"embed"
//
//		_ "github.com/jackc/pgx/v5/stdlib"
//		"github.com/novabyte/migrasql"
//		"github.com/novabyte/migrasql/cli"
//	)
//
//	//go:embed migrations/*.sql
//	var migrations embed.FS
//
//	func main() {
//		cli.Main(cli.Options{
//			Migrator: &migrasql.Migrator{
//				Source: &migrasql.FSMigrationSource{FileSystem: migrations, RootDir: "migrations"},
//			},
//			// Where "new" writes files, relative to the module root, so
//			// that the next build embeds them.
//			Dir: "cmd/migrate/migrations",
//		})
//	}
//
// Add it to the module as a tool with "go get -tool ./cmd/migrate", and run it
// with "go tool migrate up". With migrations built into the program, -dir only
// tells new where to write files, and is an error for every other command. new
// refuses a directory which doesn't exist, as where the program is deployed.
//
// An application server can instead run its migrations as a subcommand of its
// own, such as "app migrate up", by calling [Main] with Options.Args set to the
// arguments after "migrate", and Options.Migrator set to the Migrator it
// already uses. Commands then use the application's migrations, and its
// database: Migrator.DB, which they never close, or the one Options.OpenDB
// opens, only for the commands which need it. Options.Flags adds the
// application's own flags, such as the ones which choose its configuration.
// Flags which would choose another database, or another table, schema or lock
// than the application's, are left out. See the subcommand example.
//
// # Commands
//
//	Usage: migrasql [flags] <command> [command flags]
//
//	up        Apply pending migrations
//	down      Roll back the last applied migration, or more with -n, -to or -all
//	redo      Roll back the last applied migration and apply it again
//	reset     Roll back every applied migration, then apply every migration
//	status    Show applied, pending and missing migrations
//	mark      Record pending migrations as applied without running them
//	unmark    Record the last applied migration as not applied without rolling it back
//	new       Create a new migration file in -dir
//	validate  Check that the migrations parse and follow the rules, without a database
//	version   Print the version
//	help      Show help for a command
//
// Run "migrasql help <command>" for the flags of a command. Flags may come
// before or after the command name.
//
// up applies every pending migration, and down rolls back only the most
// recently applied one. Both take -n to run at most that many, -to to stop at a
// migration, which up applies and down leaves applied, and -dry-run to print
// the SQL instead of running it. down also takes -all, which rolls back every
// applied migration and cannot be combined with -n or -to. An explicit -n must
// be 1 or more.
//
// redo rolls back the most recently applied migration and applies it again,
// even if it was applied out of order. It refuses, before rolling anything
// back, if applying the migration again would first apply a pending one. reset
// rolls back every applied migration, as down -all does, then applies every
// migration. It requires -yes, since rolling back can delete data.
//
// status prints a table with each migration's ID, its state (applied, pending
// or missing, followed by "(changed)" when an applied migration's Up section
// was edited), when it was applied, and how long its Up statements took, then
// the number of migrations in each state. The DURATION column shows "-" when
// the duration is unknown, as for a migration recorded by mark. With -json,
// status prints a JSON array of objects with the fields id, state, applied_at,
// checksum, changed and duration_ms, and leaves out applied_at, checksum and
// duration_ms when they are unknown.
//
// mark and unmark take -n and -to as up and down do, and unmark also takes
// -all, but they only change the history table: mark records pending
// migrations as applied without running them, and unmark removes the records of
// applied migrations without rolling them back. They ignore -reject-changed, so
// they can record the new checksum of an edited migration. With
// -allow-missing, unmark also removes the records of applied migrations whose
// files are gone, which down refuses to roll back.
//
// new writes a migration file with empty Up and Down sections to -dir, and
// creates the directory if needed. The file is named after the current UTC time
// and the given name, in lowercase with each run of characters other than
// letters and digits replaced by "_": "new 'Add users'" creates a file such as
// 20260312113045_add_users.sql.
//
// validate loads the migrations as every other command does, which checks each
// file and the migration IDs, but needs no database. It also warns about
// statements which PostgreSQL refuses inside a transaction, unless the database
// URL or -driver names another database. Warnings don't change the exit status.
//
// Every command accepts these flags, apart from those for settings which the
// program provides, as described above:
//
//	-url, -url-env, -driver  the database; see Database URL
//	-dir                     the directory of migration files (default "migrations")
//	-table, -schema          the name (default migrasql_migrations) and schema of the history table
//	-lock                    the migration lock: auto (the default), postgres, mysql or none
//	-timeout                 a time limit for the command, which includes the wait for the lock
//	-allow-out-of-order      apply pending migrations which sort before applied ones
//	-allow-missing           ignore applied migrations which are not in the source
//	-allow-no-down           roll back a migration without Down statements by only removing its record
//	-reject-changed          fail instead of warning when an applied migration was changed
//	-v                       also show each statement and each wait for the lock
//	-log-format              text, or json for JSON lines on stderr, errors included
//
// With -reject-changed, status exits with status 1 after its output when an
// applied migration was changed. -lock postgres takes a PostgreSQL advisory
// lock, and -lock mysql a GET_LOCK lock, which MariaDB also supports. -lock auto
// picks one for the database, as described below, and none for SQLite. With the
// program's database, -lock auto uses [migrasql.AutoLock].
//
// # Database URL
//
// The database URL is the value of -url or else of the environment variable
// which -url-env names, DATABASE_URL by default. Prefer the environment
// variable, since a URL given with -url shows up in process listings and shell
// history. Errors never include the URL. When the program provides a database,
// commands use it, and -url, -url-env and -driver are left out.
//
// The URL's scheme, in any letter case, picks the driver among those the
// program registers, and the lock which -lock auto takes:
//
//	postgres://, postgresql://  pgx, then pgx/v5, then postgres (lib/pq)  advisory lock
//	mysql://, mariadb://        mysql (go-sql-driver)                     GET_LOCK
//	sqlite:, sqlite3:, file:    sqlite (modernc), then sqlite3 (mattn)    none
//
// For example: postgres://app@localhost:5432/app, mysql://app@localhost:3306/app
// or sqlite:app.db.
//
// CockroachDB takes postgres:// URLs but has no advisory lock, so use it with
// -lock none and one migrator at a time. Add autocommit_before_ddl=off and
// create_table_with_schema_locked=off to its URL, so that a migration which
// fails is rolled back as a whole, and a later one can alter the tables; see
// the notes on CockroachDB in package migrasql.
//
// postgres and mysql URLs need the "//" after the scheme. A mysql URL is
// converted into the driver's data source name format, so percent-encode
// / ? # % in its user name and password. The path of a sqlite URL is
// percent-decoded, so "sqlite:my%20app.db" opens "my app.db", and
// "sqlite:///var/lib/app.db" opens an absolute path. A file: URL is passed to
// the driver without decoding.
//
// -driver names the driver instead. A postgres, mysql or sqlite URL is still
// converted for it, and any other URL or data source name is passed to it
// unchanged. For those, -lock auto picks the lock by the driver's name, and
// none if it doesn't recognize the name.
//
// # Exit Status
//
// [Run] returns 0 on success, 1 when a command fails, and 2 for an invalid
// command line, and [Main] exits with that status. On an interrupt or
// termination signal, Main stops the command, which still releases the
// migration lock; that can take up to 30 seconds if the database stops
// responding. A second signal ends the program at once, and the database
// releases the lock when the connection closes. A command which fails after a
// signal exits with 128 plus the signal number, such as 130 for an interrupt.
package cli
