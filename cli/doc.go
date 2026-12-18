// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

// Package cli is the migrasql command line tool, as a library. It has no
// dependencies beyond the standard library and migrasql, and opens databases
// with any database/sql driver the program registers.
//
// The ready-made tool in github.com/novabyte/migrasql/cmd/migrasql includes the
// pgx driver for PostgreSQL. To use another driver, or migrations embedded in
// the program, write a small main package which imports the driver and calls
// [Main]:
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
//		})
//	}
//
// Declare it as a tool of the module with "go get -tool ./cmd/migrate" and run
// it with "go tool migrate up".
//
// An application server can instead run its migrations as a subcommand of its
// own, such as "app migrate up", by passing [Run] the Migrator it already uses
// as Options.Migrator. Commands then use the application's database, without
// closing it, and its migrations, table, schema and lock, and the matching
// flags change those only when they are given. See the subcommand example.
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
//	unmark    Remove applied migrations from the history without rolling them back
//	new       Create a new migration file in -dir
//	validate  Check the migrations parse and follow the rules, without a database
//	version   Print the version
//	help      Show help for a command
//
// Run "migrasql help <command>" for the flags of a command. Flags may come
// before or after the command name. Every command accepts -dir (default
// "migrations"), -table and -schema for the history table, -lock (auto,
// postgres, mysql or none), -timeout, which includes the wait for the lock,
// -allow-out-of-order, -allow-missing, -allow-no-down, -reject-changed, -v to
// also show each statement and each wait for the lock, and -log-format json
// for JSON lines on stderr. up and down take -n, -to and -dry-run, and down
// also takes -all; mark and unmark take -n and -to, and unmark takes -all. An
// explicit -n must be 1 or more. status takes -json and, with
// -reject-changed, exits with status 1 after its output when an applied
// migration was edited. reset requires -yes, because it rolls back every
// migration.
//
// # Database URL
//
// The database URL is read from DATABASE_URL, from the variable named by
// -url-env, or from -url. Prefer an environment variable, since a URL given
// with -url shows up in process listings and shell history. Errors never
// include the URL. Its scheme picks the driver, among those the program
// registers, and the lock which -lock auto uses:
//
//	postgres://app@localhost:5432/app  pgx or pgx/v5, then postgres (lib/pq)   advisory lock
//	mysql://app@localhost:3306/app     mysql (go-sql-driver)                   GET_LOCK
//	sqlite:app.db or file:app.db       sqlite (modernc), then sqlite3 (mattn)  no lock
//
// The scheme may be in any case, and postgres and mysql URLs need the "//"
// after it. A mysql URL is converted into the driver's data source name
// format, so percent-encode special characters such as / ? # % in its user
// name and password. The path of a sqlite URL is percent-decoded, so
// "sqlite:my%20app.db" opens "my app.db". -driver chooses the driver: a
// postgres, mysql or sqlite URL is still converted for it, and any other URL
// or data source name is passed to it unchanged.
//
// # Exit Status
//
// [Run] returns 0 on success, 1 when a command fails, and 2 for an invalid
// command line. [Main] stops a command on an interrupt or termination signal,
// and still releases the migration lock, which can take up to 30 seconds if
// the database stops responding. A second signal ends the program at once,
// and the database releases the lock when the connection closes. A command
// which a signal stopped exits with 128 plus the signal number, such as 130
// for an interrupt.
package cli
