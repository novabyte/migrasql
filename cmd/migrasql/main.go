// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

// Command migrasql applies SQL schema migrations to a PostgreSQL database. It
// is the command line tool of package github.com/novabyte/migrasql/cli,
// built with the pgx driver.
//
// Add it to a module as a tool, and run it with the go command:
//
//	go get -tool github.com/novabyte/migrasql/cmd/migrasql@latest
//	DATABASE_URL=postgres://user:pass@localhost/app go tool migrasql up
//
// To keep pgx out of the module's go.mod, track the tool in a separate
// modfile:
//
//	cp go.mod tools.mod && cp go.sum tools.sum
//	go get -tool -modfile=tools.mod github.com/novabyte/migrasql/cmd/migrasql@latest
//	go tool -modfile=tools.mod migrasql up
//
// Or install it as a standalone program with
// "go install github.com/novabyte/migrasql/cmd/migrasql@latest".
//
// The help command lists the commands and flags, as in
// "go tool migrasql help". The command includes only the pgx driver; for
// other databases, see package github.com/novabyte/migrasql/cli.
package main

import (
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/novabyte/migrasql/cli"
)

func main() {
	cli.Main(cli.Options{})
}
