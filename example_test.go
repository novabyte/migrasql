// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package migrasql_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"testing/fstest"

	"github.com/novabyte/migrasql"
)

// The program must import a database/sql driver, such as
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

// Status lists every migration with its state, and whether it was edited
// after it was applied.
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

// Mark records migrations as applied without running them, to adopt a
// database whose schema was created before it used migrasql.
func ExampleMigrator_Mark() {
	var db *sql.DB // open with sql.Open and a registered driver

	migrator := &migrasql.Migrator{DB: db, Source: &migrasql.DirMigrationSource{Dir: "migrations"}}
	_, err := migrator.Mark(context.Background(), migrasql.Up, migrasql.ExecOptions{Target: "20260301000000_existing_schema.sql"})
	if err != nil {
		log.Fatal(err)
	}
}

// A LockFunc can prepare the connection of each call as well as lock it.
// CockroachDB has no lock which lasts for a session, but v26.3 and later have
// transaction-level advisory locks, in preview. This LockFunc holds one in a
// transaction on a second connection for the whole call, so the pool must
// allow two open connections. It also turns off autocommit_before_ddl, so that
// a migration which fails is rolled back as a whole, and
// create_table_with_schema_locked, so that a later migration can alter the
// tables in its transaction.
func ExampleLockFunc_cockroachDB() {
	var db *sql.DB // a CockroachDB v26.3 or later database, from sql.Open

	// Any number, the same in every program which migrates the database.
	const lockKey int64 = 4281738227
	settings := []string{"autocommit_before_ddl", "create_table_with_schema_locked"}
	lock := func(ctx context.Context, conn *sql.Conn, schema, table string) (func(context.Context) error, error) {
		for _, setting := range settings {
			if _, err := conn.ExecContext(ctx, "SET "+setting+" = off"); err != nil {
				return nil, err
			}
		}
		// The transaction outlasts ctx, which limits only the wait.
		tx, err := db.BeginTx(context.WithoutCancel(ctx), nil)
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", lockKey); err != nil {
			tx.Rollback()
			return nil, err
		}
		return func(ctx context.Context) error {
			// Ending the transaction releases the lock.
			err := tx.Rollback()
			for _, setting := range settings {
				_, resetErr := conn.ExecContext(ctx, "RESET "+setting)
				err = errors.Join(err, resetErr)
			}
			return err
		}, nil
	}

	migrator := &migrasql.Migrator{DB: db, Source: &migrasql.DirMigrationSource{Dir: "migrations"}, Lock: lock}
	if _, err := migrator.Exec(context.Background(), migrasql.Up, migrasql.ExecOptions{}); err != nil {
		log.Fatal(err)
	}
}

// FSMigrationSource reads any fs.FS. This example uses an fstest.MapFS;
// migrations embedded in the program work the same way:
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
	migrations, err := source.Load(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	for _, migration := range migrations {
		fmt.Println(migration.ID, migration.UpStatements, migration.DownStatements)
	}
}
