// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

/*
Package cli is the migrasql command line tool, as a library. It has no
dependencies beyond the standard library and migrasql, and opens databases
with any database/sql driver the program registers.

The ready-made tool in github.com/novabyte/migrasql/cmd/migrasql includes the
pgx driver for PostgreSQL. To use another driver, or migrations embedded in
the program, write a small main package which imports the driver and calls
Main:

	package main

	import (
		"embed"

		_ "github.com/jackc/pgx/v5/stdlib"
		"github.com/novabyte/migrasql"
		"github.com/novabyte/migrasql/cli"
	)

	//go:embed migrations/*.sql
	var migrations embed.FS

	func main() {
		cli.Main(cli.Options{
			Migrator: &migrasql.Migrator{
				Source: &migrasql.FSMigrationSource{FileSystem: migrations, RootDir: "migrations"},
			},
		})
	}

Declare it as a tool of the module with "go get -tool ./cmd/migrate" and run
it with "go tool migrate up".

An application server can instead run its migrations as a subcommand of its
own, such as "app migrate up", by passing Run the Migrator it already uses
as Options.Migrator. Commands then use the application's database, without
closing it, and its migrations, table, schema and lock, and the matching
flags change those only when they are given. See the subcommand example.
*/
package cli
