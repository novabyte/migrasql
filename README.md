migrasql
===

> A minimal schema migration tool and library in Go.

migrasql applies schema migrations to a database and records which ones have run. Each migration is a `.sql` file with the statements that apply it and, optionally, the statements that roll it back. migrasql splits each file into statements, runs each migration in a transaction together with its history record, and can hold a lock so that two deploys never migrate the same database at the same time.

It's built for PostgreSQL first, and supports MySQL, MariaDB, and SQLite on a best-effort basis. Use it as a Go library with any `database/sql` driver, as a command line tool, or as a `migrate` subcommand of your own application.

migrasql was created and is maintained by Chris Molozian ([@novabyte](https://github.com/novabyte)) and contributors.

## Features

* **Plain SQL files** - Each file has an Up section and an optional Down section. Files written for [sql-migrate](https://github.com/rubenv/sql-migrate) work as they are.
* **Statements split for you** - Function bodies, triggers, and stored procedures need no special markers and no `DELIMITER`.
* **No dependencies** - The library and its command line package use only the Go standard library, and work with any `database/sql` driver.
* **One history table for every database** - The same SQL creates and updates it on PostgreSQL, MySQL, MariaDB, and SQLite.
* **Safe concurrent deploys** - A database lock makes migrators that start at the same time wait for each other.
* **Edit detection** - A checksum shows when a migration was edited after it was applied, as a warning or, if you prefer, an error.
* **Guard rails** - Missing files, migrations applied out of order, and rollbacks without Down statements are errors unless you allow them.
* **Command line tool** - Run it as a Go tool of your module, or build it into your application as a `migrate` subcommand.
* **Transaction checks** - Find statements PostgreSQL refuses to run inside a transaction, such as `CREATE INDEX CONCURRENTLY`, before they reach a database.
* **Built for CI** - Dry runs that print the SQL, JSON logs, `log/slog` integration, and exit statuses scripts can act on.

Have a look at the [package documentation](https://pkg.go.dev/github.com/novabyte/migrasql) for the full reference, and at [`example_test.go`](example_test.go) for examples.

## Getting Started

migrasql requires Go 1.26 or later. These steps use PostgreSQL; for other databases see [Other Databases](#other-databases).

1. Add the command line tool to your module. It includes the pgx driver for PostgreSQL.

   ```sh
   go get -tool github.com/novabyte/migrasql/cmd/migrasql@latest
   ```

2. Create a migration. The `new` command creates its file in the `migrations` directory, named with the current time:

   ```sh
   go tool migrasql new create_users
   ```

   Write the statements which apply the migration after `-- +migrate Up`, and the ones which roll it back after `-- +migrate Down`:

   ```sql
   -- +migrate Up
   CREATE TABLE users (
     id bigint PRIMARY KEY,
     name text NOT NULL
   );

   -- +migrate Down
   DROP TABLE users;
   ```

3. Set the database URL, and apply the pending migrations:

   ```sh
   export DATABASE_URL='postgres://app@localhost:5432/app'
   go tool migrasql up
   ```

   ```
   applying 20261218090000_create_users.sql ... done (3ms)
   ```

4. Check which migrations are applied:

   ```sh
   go tool migrasql status
   ```

   ```
   ID                               STATE    APPLIED AT               DURATION
   20261218090000_create_users.sql  applied  2026-12-18 09:05:12 UTC  2ms

   1 applied, 0 pending, 0 missing
   ```

5. Now add an `email text` column to the `CREATE TABLE` in the applied migration, and create a second migration with `go tool migrasql new index_users`. migrasql notices the edit by its checksum, so `status` reports it, and `up` warns before it applies the new migration:

   ```
   ID                               STATE              APPLIED AT               DURATION
   20261218090000_create_users.sql  applied (changed)  2026-12-18 09:05:12 UTC  2ms
   20261218091500_index_users.sql   pending            -                        -

   1 applied, 1 pending, 0 missing
   ```

   ```
   warning: 20261218090000_create_users.sql was changed after it was applied, its Up section no longer matches the recorded checksum
   applying 20261218091500_index_users.sql ... done (3ms)
   ```

   An applied migration never runs again, so the database still has no `email` column: put the change in a migration of its own and restore the edited file. The checksum covers the text of the Up section, comments included, but not line endings or trailing spaces, so a Windows checkout or an editor's cleanup doesn't trigger it. In CI, `-reject-changed` turns the warning into an error before anything runs.

## Usage

### Migration Files

Each migration is a `.sql` file, and its filename is its ID. Migrations are applied in the order of their filenames, compared as plain text, so start each name with a timestamp, as `new` does, or with a zero-padded number such as `0001_create_users.sql`.

Statements end with `;`. A `;` inside a string, a quoted name, a comment, parentheses, a PostgreSQL `$$` body, or the `BEGIN ... END` body of a trigger, procedure, function, or event doesn't end the statement, so none of these need special markers:

```sql
-- +migrate Up
CREATE FUNCTION touch() RETURNS trigger AS $$
BEGIN
  NEW.updated_at := now();
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
```

Each migration runs in a transaction together with its history record, so a failed migration is rolled back with its record. MySQL and MariaDB commit each DDL statement as it runs, so there, keep each migration to one DDL statement where you can. For statements which can't run in a transaction, add `notransaction` to the directive, and make the migration safe to run again, since a failure leaves its earlier statements applied:

```sql
-- +migrate Up notransaction
DROP INDEX CONCURRENTLY IF EXISTS users_email_idx;
CREATE INDEX CONCURRENTLY users_email_idx ON users (email);

-- +migrate Down notransaction
DROP INDEX CONCURRENTLY IF EXISTS users_email_idx;
```

The [package documentation](https://pkg.go.dev/github.com/novabyte/migrasql#hdr-Migration_Files) has the full rules for files and statements, and notes for each database, such as how MySQL comments and SQLite table rebuilds work.

### Command Line

```text
up        Apply pending migrations
down      Roll back the last applied migration, or more with -n, -to or -all
redo      Roll back the last applied migration and apply it again
reset     Roll back every applied migration, then apply every migration
status    Show applied, pending and missing migrations
mark      Record pending migrations as applied without running them
unmark    Remove applied migrations from the history without rolling them back
new       Create a new migration file in -dir
validate  Check the migrations parse and follow the rules, without a database
```

```sh
go tool migrasql validate                # check every file, without a database
go tool migrasql up -dry-run             # print the SQL which would run
go tool migrasql up -to 0003_orders.sql  # apply up to and including one migration
go tool migrasql down -n 2               # roll back the last two migrations
go tool migrasql status -json            # print the status as JSON
go tool migrasql reset -yes              # roll back everything and apply it again
```

The URL is read from `DATABASE_URL`, or from another variable with `-url-env NAME`, and its scheme picks the driver and the lock: `postgres://` uses an advisory lock, `mysql://` uses `GET_LOCK`, and `sqlite:` has none. Run `go tool migrasql help <command>` for its flags, and see [package cli](https://pkg.go.dev/github.com/novabyte/migrasql/cli) for the full reference.

### Library

A `Migrator` applies the migrations from a source to a database. Embed the migrations so the program you deploy carries them:

```go
//go:embed migrations/*.sql
var migrations embed.FS

func migrate(ctx context.Context, db *sql.DB) error {
    migrator := &migrasql.Migrator{
        DB:      db,
        Source:  &migrasql.FSMigrationSource{FileSystem: migrations, RootDir: "migrations"},
        Lock:    migrasql.PostgresLock,
        OnEvent: migrasql.LogEvents(slog.Default()),
    }
    _, err := migrator.Exec(ctx, migrasql.Up, migrasql.ExecOptions{})
    return err
}
```

| Method | What it does |
|--------|--------------|
| `Exec` | Applies (`Up`) or rolls back (`Down`) migrations. `ExecOptions` limits how many with `Max`, where to stop with `Target`, or rolls back every one with `All`. |
| `Status` | Lists each migration as pending, applied, or missing, with when it was applied, how long it took, and whether it was edited since. It doesn't change the database. |
| `Plan` | Returns the migrations which `Exec` would run, without running them. |
| `Mark` | Records migrations as applied, or removes them from the history, without running them. |

`Exec` with `Down` rolls back only the most recently applied migration unless you pass `Max`, `Target`, or `All`, as the `down` command does, so a call without options can never empty a database.

**Refusals.** When `Plan`, `Exec`, or `Mark` refuse to run, the error wraps `ErrChanged`, `ErrMissing`, `ErrOutOfOrder`, or `ErrNoDown`. A deploy can act on the reason, such as letting an operator approve a migration from a merged branch which sorts before applied ones:

```go
_, err := migrator.Exec(ctx, migrasql.Up, migrasql.ExecOptions{})
if errors.Is(err, migrasql.ErrOutOfOrder) && os.Getenv("MIGRATE_ALLOW_OUT_OF_ORDER") == "1" {
    migrator.AllowOutOfOrder = true
    _, err = migrator.Exec(ctx, migrasql.Up, migrasql.ExecOptions{})
}
if err != nil {
    return err
}
```

The message names the migrations, and the `Migrator` field which allows them:

```
migrasql: pending migration "20261218085000_add_phone.sql" is out of order, it sorts before applied migration "20261218091500_index_users.sql"; set AllowOutOfOrder to apply it
```

### Testing Migrations

`pgcheck.Check` finds statements which PostgreSQL won't run inside a transaction, in migrations not marked `notransaction`. It needs no database, so a test catches them before they reach one:

```go
func TestMigrations(t *testing.T) {
    source := &migrasql.FSMigrationSource{FileSystem: migrations, RootDir: "migrations"}
    all, err := source.Load(t.Context()) // fails if a file doesn't parse
    if err != nil {
        t.Fatal(err)
    }
    for _, warning := range pgcheck.Check(all) {
        t.Error(warning)
    }
}
```

```
0003_name_index.sql up statement 1 on line 2: CREATE INDEX CONCURRENTLY cannot run inside a transaction block on PostgreSQL, add notransaction to the "+migrate Up" directive
```

`go tool migrasql validate` runs the same check from the command line.

### Adopting an Existing Database

A database whose schema already exists, perhaps created by another tool, needs its history recorded rather than its migrations run. Write migrations which recreate the current schema, then mark them as applied:

```sh
go tool migrasql mark -to 0005_base.sql
```

```
marking applied 0001_users.sql ... done (1ms)
...
marking applied 0005_base.sql ... done (1ms)
```

From Go, `migrator.Mark(ctx, migrasql.Up, migrasql.ExecOptions{Target: "0005_base.sql"})` does the same. Migrations after the target stay pending, and `up` applies them as usual.

### In Your Application

Your application can run its own migrations as a subcommand, such as `app migrate up`, so the program you deploy needs no separate tool. Pass package `cli` the `Migrator` your application already uses:

```go
func main() {
    db, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))
    if err != nil {
        log.Fatal(err)
    }
    migrator := &migrasql.Migrator{
        DB:     db,
        Source: &migrasql.FSMigrationSource{FileSystem: migrations, RootDir: "migrations"},
        Lock:   migrasql.PostgresLock,
    }

    if len(os.Args) > 1 && os.Args[1] == "migrate" {
        ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
        code := cli.Run(ctx, os.Args[2:], cli.Options{Name: "app migrate", Migrator: migrator, Dir: "cmd/app/migrations"})
        stop()
        os.Exit(code)
    }

    // Start the application.
}
```

Commands use the application's database without closing it, and its table, schema, and lock, which a flag changes only when it's given. `Dir` is where `app migrate new` adds files, so set it to the directory you embed.

### Other Databases

The `migrasql` command includes only the pgx driver, so it doesn't add other drivers to your module. For MySQL, MariaDB, SQLite, or another PostgreSQL driver, build the same tool with the driver you need:

```go
// cmd/migrate/main.go
package main

import (
    _ "github.com/go-sql-driver/mysql"

    "github.com/novabyte/migrasql/cli"
)

func main() {
    cli.Main(cli.Options{})
}
```

```sh
go get -tool ./cmd/migrate
DATABASE_URL='mysql://app@localhost:3306/app' go tool migrate up
```

### Operations

* **Progress** - `-v` also shows each statement, with its line and how long it took, and each wait for the lock:

  ```
  waiting for the migration lock
  acquired the migration lock (1ms)
  applying 20261218091500_index_users.sql
    statement 1 of 1 on line 2 (3ms): CREATE INDEX CONCURRENTLY users_name_idx ON users (name)
    done (3ms)
  ```

* **CI logs** - `-log-format json` writes JSON lines to stderr, including the error of a failed command. `-v` adds the statements, with their SQL:

  ```
  {"time":"2026-12-18T09:15:23.554672Z","level":"INFO","msg":"migration started","migration":"20261218091500_seed_users.sql","direction":"up","marked":false}
  {"time":"2026-12-18T09:15:23.557685Z","level":"INFO","msg":"migration completed","migration":"20261218091500_seed_users.sql","direction":"up","marked":false,"duration":2778333}
  ```

* **Edited migrations** - With `-reject-changed`, `up`, `down`, `redo`, `reset`, and `-dry-run` fail before running anything, and `status` exits with status 1 after its output. If an edit was intended, record the new checksum: `unmark -to` the migration before the edited one, then `mark -to` the last applied one.
* **Exit status** - 0 on success, 1 on failure, 2 for an invalid command line, and 130 or 143 when Ctrl-C or SIGTERM stopped a command. A stopped command still releases the lock; a second Ctrl-C ends the program at once.
* **Secrets** - Error messages never include the database URL. Prefer an environment variable to `-url`, which shows up in process listings and shell history. Only the debug records of statements include SQL.
* **Read replicas** - `status` and `-dry-run` only read the history table, so they work on a read replica. Only commands which change the database create it.

## Versioning

migrasql's first releases are v0.9.x, so it can run in production before its API is frozen at v1.0.0. Until then, a minor release may change the API, as Go allows for v0 modules; [CHANGELOG.md](CHANGELOG.md) lists each breaking change.

## Contribute

Bug reports and pull requests are welcome on GitHub. If you'd like to add a feature, please open an issue first to discuss it.

The codebase requires Go 1.26 or later, and has three Go modules: the library with packages `cli` and `pgcheck` at the root, with no dependencies; the command line tool in `cmd/migrasql`; and mocked and real-database tests, with their test-only dependencies, in `tests`. Run these commands from the repository root:

```sh
task                                 # check formatting, vet, lint, and test every module, as CI does
go test -race ./...                  # test the library, cli, pgcheck, and the SQL parser
(cd tests && go test -race ./...)    # run the mocked tests, and the real-database tests on SQLite
(cd cmd/migrasql && go build ./...)  # build the command line tool
task vulncheck                       # check every module for known vulnerabilities
task fuzz FUZZTIME=30s               # fuzz the SQL parser
```

The tests in `tests` also run against PostgreSQL and MySQL or MariaDB when these are set:

```sh
export MIGRASQL_TEST_POSTGRES_URL='postgres://postgres@127.0.0.1:5432/postgres?sslmode=disable'
export MIGRASQL_TEST_MYSQL_DSN='root:secret@tcp(127.0.0.1:3306)/'
```

## License

This project is licensed under the [Apache License 2.0](LICENSE).
