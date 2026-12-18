// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"context"
	"database/sql"
	"io/fs"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/novabyte/migrasql"
	"github.com/novabyte/migrasql/cli"
)

// An application server can run its own migrations as a subcommand, such as
// "app migrate up", with the database and settings it already has. The
// migrations are usually embedded in the program:
//
//	//go:embed migrations/*.sql
//	var migrations embed.FS
func Example_subcommand() {
	var db *sql.DB       // the application's database, from sql.Open
	var migrations fs.FS // the embedded migrations
	migrator := &migrasql.Migrator{
		DB:     db,
		Source: &migrasql.FSMigrationSource{FileSystem: migrations, RootDir: "migrations"},
		Lock:   migrasql.PostgresLock,
		Table:  "app_migrations",
	}

	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		// After the first signal, which stops the command, a second one
		// ends the program at once.
		context.AfterFunc(ctx, stop)
		code := cli.Run(ctx, os.Args[2:], cli.Options{
			Name:     "app migrate",
			Migrator: migrator,
			// Where "app migrate new" adds files, relative to the module
			// root, so they are embedded on the next build.
			Dir: "cmd/app/migrations",
		})
		stop()
		os.Exit(code)
	}

	// Otherwise serve, after applying any pending migrations.
	if _, err := migrator.Exec(context.Background(), migrasql.Up, migrasql.ExecOptions{}); err != nil {
		log.Fatal(err)
	}
}
