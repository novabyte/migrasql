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

package migrasql_test

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"log/slog"
	"testing/fstest"

	"github.com/novabyte/migrasql"
)

// The program must import a database/sql driver, for example
// _ "github.com/jackc/pgx/v5/stdlib" for PostgreSQL.
func ExampleMigrator_Exec() {
	db, err := sql.Open("pgx", "postgres://app@localhost/app")
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	migrator := &migrasql.Migrator{
		DB:      db,
		Source:  &migrasql.DirMigrationSource{Dir: "migrations"},
		Lock:    migrasql.PostgresLock,
		OnEvent: migrasql.LogEvents(slog.Default()),
	}
	applied, err := migrator.Exec(context.Background(), migrasql.Up, migrasql.ExecOptions{})
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("applied %d migrations", len(applied))
}

func ExampleMigrator_Status() {
	var db *sql.DB // open with sql.Open and a registered driver

	migrator := &migrasql.Migrator{DB: db, Source: &migrasql.DirMigrationSource{Dir: "migrations"}}
	statuses, err := migrator.Status(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	for _, status := range statuses {
		fmt.Println(status.ID, status.State, status.Changed)
	}
}

// Mark records migrations as applied without running them, for a database
// whose schema was created before it used migrasql.
func ExampleMigrator_Mark() {
	var db *sql.DB // open with sql.Open and a registered driver

	migrator := &migrasql.Migrator{DB: db, Source: &migrasql.DirMigrationSource{Dir: "migrations"}}
	_, err := migrator.Mark(context.Background(), migrasql.Up, migrasql.ExecOptions{Target: "20260301000000_existing_schema.sql"})
	if err != nil {
		log.Fatal(err)
	}
}

// Migrations embedded in the program with an embed.FS work the same way:
//
//	//go:embed migrations/*.sql
//	var migrations embed.FS
//
//	source := &migrasql.FSMigrationSource{FileSystem: migrations, RootDir: "migrations"}
func ExampleFSMigrationSource() {
	files := fstest.MapFS{
		"migrations/001_users.sql": {Data: []byte("-- +migrate Up\nCREATE TABLE users (id bigint PRIMARY KEY);\n\n-- +migrate Down\nDROP TABLE users;\n")},
		"migrations/002_names.sql": {Data: []byte("-- +migrate Up\nALTER TABLE users ADD COLUMN name text;\n")},
	}
	source := &migrasql.FSMigrationSource{FileSystem: files, RootDir: "migrations"}
	migrations, err := source.GetMigrations()
	if err != nil {
		log.Fatal(err)
	}
	for _, migration := range migrations {
		fmt.Println(migration.ID, migration.UpStatements, migration.DownStatements)
	}
}

// CheckPostgres finds statements which PostgreSQL won't run in a transaction,
// so a test can report them before a migration reaches a database.
func ExampleCheckPostgres() {
	files := fstest.MapFS{
		"001_users.sql":       {Data: []byte("-- +migrate Up\nCREATE TABLE users (id bigint PRIMARY KEY, email text);\n")},
		"002_users_email.sql": {Data: []byte("-- +migrate Up\nCREATE INDEX CONCURRENTLY users_email ON users (email);\n\n-- +migrate Down notransaction\nDROP INDEX CONCURRENTLY users_email;\n")},
	}
	source := &migrasql.FSMigrationSource{FileSystem: files}
	migrations, err := source.GetMigrations()
	if err != nil {
		log.Fatal(err)
	}
	for _, warning := range migrasql.CheckPostgres(migrations) {
		fmt.Println(warning)
	}
	// Output:
	// 002_users_email.sql up statement 1 on line 2: CREATE INDEX CONCURRENTLY cannot run inside a transaction block on PostgreSQL, add notransaction to the "+migrate Up" directive
}
