// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"context"
	"database/sql"
	"flag"
	"io/fs"
	"log"
	"os"

	"github.com/novabyte/migrasql"
	"github.com/novabyte/migrasql/cli"
)

// An application server can run its own migrations as a subcommand, such as
// "app migrate up", with the migrations and database it already has. The
// migrations are usually embedded in the program:
//
//	//go:embed migrations/*.sql
//	var migrations embed.FS
//
// This application reads its database from a configuration file, which a
// -config flag names. OpenDB opens it only for the commands which need it, so
// "app migrate help" works without a database.
func Example_subcommand() {
	var migrations fs.FS                                  // the embedded migrations
	var openConfigured func(file string) (*sql.DB, error) // opens the database the configuration names
	migrator := &migrasql.Migrator{
		Source: &migrasql.FSMigrationSource{FileSystem: migrations, RootDir: "migrations"},
		Lock:   migrasql.PostgresLock,
		Table:  "app_migrations",
	}

	configFile := "app.yml"
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		cli.Main(cli.Options{
			Name:     "app migrate",
			Args:     os.Args[2:],
			Migrator: migrator,
			Flags: func(flags *flag.FlagSet) {
				flags.StringVar(&configFile, "config", configFile, "configuration `file`")
			},
			OpenDB: func(context.Context) (*sql.DB, error) { return openConfigured(configFile) },
			// Where "app migrate new" adds files, relative to the module
			// root, so they are embedded on the next build.
			Dir: "cmd/app/migrations",
		})
	}

	// Otherwise serve, after applying any pending migrations.
	db, err := openConfigured(configFile)
	if err != nil {
		log.Fatal(err)
	}
	migrator.DB = db
	if _, err := migrator.Exec(context.Background(), migrasql.Up, migrasql.ExecOptions{}); err != nil {
		log.Fatal(err)
	}
}
