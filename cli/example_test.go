// Copyright 2026 Christopher Molozian, and contributors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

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
