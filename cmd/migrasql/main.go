// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

// Command migrasql applies SQL schema migrations to a PostgreSQL database.
//
// Add it to a module as a tool and run it with the go command:
//
//	go get -tool github.com/novabyte/migrasql/cmd/migrasql@latest
//	DATABASE_URL=postgres://user:pass@localhost/app go tool migrasql up
//
// Run "go tool migrasql help" for the commands and flags. It includes the
// pgx driver only; for other databases see package
// github.com/novabyte/migrasql/cli.
package main

import (
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/novabyte/migrasql/cli"
)

func main() {
	cli.Main(cli.Options{})
}
