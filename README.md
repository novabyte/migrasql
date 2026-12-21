migrasql
===

> A minimal schema migration tool and library in Go.

migrasql applies schema migrations to a database and records which ones have run. Each migration is a `.sql` file with the statements that apply it and, optionally, the statements that roll it back. migrasql splits the file into statements and runs each migration in a transaction with its history record. A lock keeps two deploys from migrating the same database at once.

It's built for PostgreSQL first, and supports MySQL, MariaDB, and SQLite on a best-effort basis. Use it as a Go library with any `database/sql` driver, as a command line tool, or as a `migrate` subcommand of your own application.

migrasql was created and is maintained by Chris Molozian ([@novabyte](https://github.com/novabyte)) and contributors.

## Features

* **Plain SQL files** - An Up section and an optional Down section. Files written for [sql-migrate](https://github.com/rubenv/sql-migrate) work as they are, unless they commit or begin transactions themselves.
* **Statements split for you** - Function bodies, triggers, and stored procedures need no special markers and no `DELIMITER`.
* **No dependencies** - The library and package `cli` use only the Go standard library, and work with any `database/sql` driver.
* **One history table** - The same SQL creates it on PostgreSQL, MySQL, MariaDB, and SQLite.
* **Safe concurrent deploys** - A database lock makes migrators that start at the same time wait for each other.
* **Edit detection** - A checksum shows when an applied migration was edited, as a warning or an error.
* **Guard rails** - Missing files, out-of-order migrations, and rollbacks without Down statements are errors unless you allow them. A rollback undoes one migration unless you ask for more.
* **Command line tool** - Run it as a Go tool of your module, or as a `migrate` subcommand of your application.
* **Transaction checks** - Find statements PostgreSQL won't run in a transaction, such as `CREATE INDEX CONCURRENTLY`, without a database.
* **A formatter** - `migrasqlfmt` lays out migration files in a consistent style, and checks that the SQL it prints means the same as what it read.
* **Built for CI** - Dry runs that print the SQL, JSON logs, `log/slog` integration, and exit statuses scripts can act on.

Have a look at the [package documentation](https://pkg.go.dev/github.com/novabyte/migrasql) for the full reference, and at [`example_test.go`](example_test.go) for examples.

## Getting Started

migrasql requires Go 1.26 or later. These steps use PostgreSQL. For other databases, see [Other Databases](#other-databases).

1. Add the command line tool to your module. It includes the pgx driver for PostgreSQL.

   ```sh
   go get -tool github.com/novabyte/migrasql/cmd/migrasql@latest
   ```

2. Create a migration. The `new` command adds a file to the `migrations` directory, named with the current time:

   ```sh
   go tool migrasql new create_users
   ```

   ```
   created migrations/20261218090000_create_users.sql
   ```

   Write the statements that apply the migration after `-- +migrate Up`, and the ones that roll it back after `-- +migrate Down`:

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

5. Now add an `email text` column to the `CREATE TABLE` in the applied migration, and create a second migration with `go tool migrasql new index_users`. migrasql notices the edit by its checksum. `status` reports it, and `up` warns before it applies the new migration:

   ```
   ID                               STATE              APPLIED AT               DURATION
   20261218090000_create_users.sql  applied (changed)  2026-12-18 09:05:12 UTC  2ms
   20261218091500_index_users.sql   pending            -                        -

   1 applied, 1 pending, 0 missing
   ```

   ```
   warning: 20261218090000_create_users.sql was changed after being applied, its Up section no longer matches the recorded checksum
   applying 20261218091500_index_users.sql ... done (3ms)
   ```

   An applied migration never runs again, so the database still has no `email` column. Restore the file, and put the change in a new migration. Line endings, trailing spaces, and blank lines around the Up section don't count as edits. In CI, `-reject-changed` turns the warning into an error.

## Usage

### Migration Files

Each migration is a `.sql` file, and its filename is its ID. Migrations run in the order of their filenames, compared as plain text. Start each name with a timestamp, as `new` does, or with a zero-padded number such as `0001_create_users.sql`.

Statements end with `;`. A `;` inside a string, a comment, parentheses, a `$$` body, or the `BEGIN ... END` body of a routine doesn't count.

Each migration runs in a transaction with its history record, so a failed migration is rolled back as a whole. MySQL and MariaDB commit each DDL statement as it runs, so there, keep to one DDL statement per migration where you can.

For statements that can't run in a transaction, add `notransaction` to the directive. A failure then leaves the earlier statements applied, so make the migration safe to run again:

```sql
-- +migrate Up notransaction
DROP INDEX CONCURRENTLY IF EXISTS users_email_idx;
CREATE INDEX CONCURRENTLY users_email_idx ON users (email);

-- +migrate Down notransaction
DROP INDEX CONCURRENTLY IF EXISTS users_email_idx;
```

The package documentation has the [full rules for files](https://pkg.go.dev/github.com/novabyte/migrasql#hdr-Migration_Files), and notes for [PostgreSQL](https://pkg.go.dev/github.com/novabyte/migrasql#hdr-PostgreSQL), [MySQL and MariaDB](https://pkg.go.dev/github.com/novabyte/migrasql#hdr-MySQL_and_MariaDB), and [SQLite](https://pkg.go.dev/github.com/novabyte/migrasql#hdr-SQLite).

### Command Line

```sh
go tool migrasql up -dry-run                # print the SQL that would run
go tool migrasql up -n 1                    # apply the next pending migration
go tool migrasql down                       # roll back the last applied migration
go tool migrasql down -to 0003_orders.sql   # roll back the ones applied after it
go tool migrasql redo                       # roll back the last one and apply it again
go tool migrasql reset -yes                 # roll back everything and apply it again
go tool migrasql status -json               # print the status as JSON
go tool migrasql validate                   # check every file, without a database
```

`mark` and `unmark` change the history without running any migration. The database URL comes from `DATABASE_URL`, or from the variable named by `-url-env`. Its scheme picks the driver and the lock: an advisory lock for `postgres://`, `GET_LOCK` for `mysql://`, and none for `sqlite:`. Run `go tool migrasql help <command>` for a command's flags, and see [package cli](https://pkg.go.dev/github.com/novabyte/migrasql/cli) for the full reference.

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
| `Exec` | Applies (`Up`) or rolls back (`Down`) migrations. `Down` rolls back only the most recent one, unless `ExecOptions` sets `Max`, `Target`, or `All`. |
| `Status` | Lists each migration as pending, applied, or missing, with when it was applied, how long it took, and whether it was edited since. |
| `Plan` | Returns the migrations that `Exec` would run, without running them. |
| `Mark` | Records migrations as applied, or removes their records, without running them. |

**Refusals.** When `Plan`, `Exec`, or `Mark` refuse to run, the error wraps `ErrChanged`, `ErrMissing`, `ErrOutOfOrder`, or `ErrNoDown`, so a deploy can act on the reason. In this example, an operator can approve a migration from a merged branch that sorts before applied ones:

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

The error names the migrations, and the `Migrator` field that allows them:

```
migrasql: pending migration "20261218085000_add_phone.sql" is out of order, it sorts before applied migration "20261218091500_index_users.sql"; set AllowOutOfOrder to apply it
```

### Testing Migrations

`pgcheck.Check` finds statements that PostgreSQL won't run inside a transaction, in migrations not marked `notransaction`. It needs no database, so a test catches them early:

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
20261218093000_email_index.sql up statement 1 on line 2: CREATE INDEX CONCURRENTLY cannot run inside a transaction block on PostgreSQL, add notransaction to the "+migrate Up" directive
```

`go tool migrasql validate` runs the same check.

### Formatting Migrations

`migrasqlfmt` formats migration files, much as gofmt formats Go. It is a separate command, versioned on its own, which needs nothing but the standard library and migrasql's parser:

```sh
go get -tool github.com/novabyte/migrasql/cmd/migrasqlfmt@latest
go tool migrasqlfmt -l migrations   # list the files whose formatting differs; exits 1 if there are any
go tool migrasqlfmt -w migrations   # rewrite them
```

A statement which fits in 80 columns stays on one line. A longer one gets a line for each clause, with its items indented below it, and a table's columns are aligned, as gofmt aligns the fields of a struct:

```sql
-- +migrate Up
CREATE TABLE accounts (
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    email      text        NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX accounts_created_at_idx ON accounts (created_at);

-- +migrate Down
DROP TABLE accounts;
```

It reads files with migrasql's own parser, upper-cases keywords, and changes nothing else but whitespace. Comments, strings, and function bodies are kept as written, and it refuses to print anything that wouldn't parse into the same statements. `-d` shows a diff, `-width` and `-indent` adjust the layout, and `-river` lines up each query's keywords in a river:

```sql
  SELECT a.id,
         a.email,
         count(*) AS sessions
    FROM accounts a
         JOIN sessions s ON s.account_id = a.id
   WHERE a.created_at > now() - interval '7 days'
GROUP BY a.id,
         a.email
ORDER BY sessions DESC;
```

### Adopting an Existing Database

A database whose schema already exists needs its history recorded, not its migrations run. Write migrations that recreate the current schema, then mark them as applied:

```sh
go tool migrasql mark -to 0005_base.sql
```

```
marking applied 0001_users.sql ... done (1ms)
...
marking applied 0005_base.sql ... done (1ms)
```

From Go, call `migrator.Mark(ctx, migrasql.Up, migrasql.ExecOptions{Target: "0005_base.sql"})`. Later migrations stay pending, and `up` applies them as usual.

### In Your Application

An application can run its own migrations as a subcommand, such as `app migrate up`, so the program you deploy needs no separate tool. Pass package `cli` the `Migrator` it already uses:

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
        cli.Main(cli.Options{Name: "app migrate", Args: os.Args[2:], Migrator: migrator, Dir: "cmd/app/migrations"})
    }

    // Start the application.
}
```

The commands use the application's database and lock, and never close the database. Flags that would choose another database, or change a table, schema, or lock the `Migrator` sets, are left out. `Dir` is where `app migrate new` adds files, so set it to the directory you embed. If the application connects eagerly or reads its database from its own configuration, set `OpenDB` instead of the Migrator's `DB`, and `Flags` for options such as `-config`: only the commands that need a database open it.

### Other Databases

The `migrasql` command includes only the pgx driver. For MySQL, MariaDB, SQLite, or another PostgreSQL driver, build the same tool with the driver you need:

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

* **CI logs** - `-log-format json` writes JSON lines to stderr, including the error of a failed command. `-v` adds each statement, with its SQL:

  ```
  {"time":"2026-12-18T09:15:23.554672Z","level":"INFO","msg":"migration started","migration":"20261218091500_index_users.sql","direction":"up","marked":false}
  {"time":"2026-12-18T09:15:23.557685Z","level":"INFO","msg":"migration completed","migration":"20261218091500_index_users.sql","direction":"up","marked":false,"duration":2778333}
  ```

* **Edited migrations** - With `-reject-changed`, `up`, `down`, `redo`, `reset`, and `-dry-run` fail before running anything, and `status` exits with status 1 after its output. To keep an intended edit, record its new checksum as [Changed Migrations](https://pkg.go.dev/github.com/novabyte/migrasql#hdr-Changed_Migrations) explains.
* **Locks** - A lock needs one database session for the whole command, so don't connect through a pooler in transaction mode. `-timeout` limits a command, including its wait for the lock. CockroachDB has no session lock, so use `-lock none` and one migrator at a time, and add `autocommit_before_ddl=off&create_table_with_schema_locked=off` to its URL so that a failed migration rolls back as a whole and later migrations can alter its tables.
* **Exit status** - 0 on success, 1 on failure, 2 for an invalid command line, and 130 or 143 when Ctrl-C or SIGTERM stopped a command. A stopped command still releases the lock. A second Ctrl-C ends the program at once.
* **Secrets** - Errors never include the database URL. Prefer an environment variable to `-url`, which shows up in process listings and shell history. Progress output shows SQL, which can hold secrets, only with `-v`.
* **Read replicas** - `status` and `-dry-run` only read the history table, so they work on a read replica.

## Versioning

migrasql starts at v0.9.0. It can run in production, but its API is frozen only at v1.0.0. Until then, a minor release may change the API, as Go allows for v0 modules. [CHANGELOG.md](CHANGELOG.md) lists each breaking change.

## Contribute

Bug reports and pull requests are welcome on GitHub. If you'd like to add a feature, please open an issue first to discuss it.

The codebase requires Go 1.26 or later, and has four Go modules: the library at the root, the command in `cmd/migrasql`, the formatter in `cmd/migrasqlfmt`, and the tests in `tests`. Run these commands from the repository root:

```sh
task                                    # check formatting, vet, lint, and test every module, as CI does
go test -race ./...                     # test the library, cli, pgcheck, and the SQL parser
(cd tests && go test -race ./...)       # run the mocked tests, and the real-database tests on SQLite
(cd cmd/migrasqlfmt && go test ./...)   # test the formatter
(cd cmd/migrasql && go build ./...)     # build the command line tool
task vulncheck                          # check every module for known vulnerabilities
task fuzz FUZZTIME=30s                  # fuzz the SQL parser, then the formatter
```

The tests in `tests` also run against PostgreSQL and MySQL or MariaDB when these are set:

```sh
export MIGRASQL_TEST_POSTGRES_URL='postgres://postgres@127.0.0.1:5432/postgres?sslmode=disable'
export MIGRASQL_TEST_MYSQL_DSN='root:secret@tcp(127.0.0.1:3306)/'
```

## License

This project is licensed under the [Apache License 2.0](LICENSE).
