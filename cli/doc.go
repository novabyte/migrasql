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
			Source: &migrasql.FSMigrationSource{FileSystem: migrations, RootDir: "migrations"},
		})
	}

Declare it as a tool of the module with "go get -tool ./cmd/migrate" and run
it with "go tool migrate up".
*/
package cli
