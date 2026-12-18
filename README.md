migrasql
===

> Plain SQL schema migrations for Go, as a library and a command line tool.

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
* **Progress and logs** - Follow each migration and statement as it runs, log with `log/slog`, or write JSON lines for CI.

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
   applying 20261218090000_create_users.sql ... done (2ms)
   ```

4. Check which migrations are applied:

   ```sh
   go tool migrasql status
   ```

   ```
   ID                               STATE    APPLIED AT
   20261218090000_create_users.sql  applied  2026-12-18 09:05:12 UTC

   1 applied, 0 pending, 0 missing
   ```

To roll back the last migration, run `go tool migrasql down`.

## Usage

### Migration Files

Each migration is a `.sql` file, and its filename is its ID.

* `-- +migrate Up` starts the statements which apply the migration.
* `-- +migrate Down` starts the statements which roll it back. It's optional.
* Directives aren't case-sensitive, and can also be written as `/* +migrate Up */`.

Migrations are applied in the order of their filenames, compared as plain text. Start each name with a timestamp, as `new` does, or with a zero-padded number such as `0001_create_users.sql`. Some rules catch common mistakes:

* Names may only use ASCII letters, digits, `.`, `_`, and `-`.
* Numbered names whose text order contradicts their numbers, such as `2_a.sql` and `10_b.sql`, are an error.
* Only files directly in the directory are read. A symbolic link may point to another file in the directory, but one that points outside it is an error.

**Statements** end with a `;`. A `;` inside a string, a quoted name, a comment, parentheses, a PostgreSQL `$$` body, or the `BEGIN ... END` body of a trigger, procedure, function, or event doesn't end the statement, so none of these need special markers:

```sql
-- +migrate Up
CREATE FUNCTION touch() RETURNS trigger AS $$
BEGIN
  NEW.updated_at := now();
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
```

The same goes for PostgreSQL `BEGIN ATOMIC` bodies, MariaDB `BEGIN NOT ATOMIC` blocks, and the actions of a PostgreSQL `CREATE RULE ... DO INSTEAD (...; ...)`.

**Transactions.** Each migration runs in a transaction together with its history record. For statements which can't run in a transaction, add `notransaction` to the directive, as in `-- +migrate Up notransaction`. `migrasql validate` warns about PostgreSQL statements which need it.

**SQL only.** migrasql sends statements to the database itself, not through a client such as `psql` or `mysql`. Client commands, such as psql's `\set` and `\connect`, `COPY ... FROM STDIN`, and the mysql client's `DELIMITER`, are errors. Files may use LF, CRLF, or CR line endings, and may start with a UTF-8 byte order mark.

**sql-migrate files.** Its `-- +migrate StatementBegin` and `-- +migrate StatementEnd` comments are accepted and ignored. Every statement still needs its closing `;`.

### Command Line

```text
Usage: migrasql [flags] <command> [command flags]

Commands:
  up        Apply pending migrations
  down      Roll back the last applied migration, or more with -n, -to or -all
  redo      Roll back the last applied migration and apply it again, even if it was applied out of order
  reset     Roll back every applied migration, then apply every migration
  status    Show applied, pending and missing migrations
  mark      Record pending migrations as applied without running them
  unmark    Remove applied migrations from the history without rolling them back
  new       Create a new migration file in -dir
  validate  Check the migrations parse and follow the rules, without a database
  version   Print the version
  help      Show help for a command
```

Some examples:

```sh
go tool migrasql validate                # check every file, without a database
go tool migrasql up -dry-run             # print the SQL which would run
go tool migrasql up -to 0003_orders.sql  # apply up to and including one migration
go tool migrasql down -n 2               # roll back the last two migrations
go tool migrasql status -json            # print the status as JSON
go tool migrasql reset -yes              # roll back everything and apply it again
go tool migrasql mark -to 0005_base.sql  # record migrations up to 0005 as applied, without running them
```

**Database URL.** The URL is read from `DATABASE_URL`. You can also give it with `-url`, or read it from another variable with `-url-env NAME`. Prefer an environment variable, since a URL given with `-url` shows up in process listings and shell history. Error messages never include the URL.

The URL's scheme picks the driver and the lock:

| URL | Driver | Lock |
|-----|--------|------|
| `postgres://app@localhost:5432/app` | `pgx` or `pgx/v5`, then `postgres` (lib/pq) | Advisory lock |
| `mysql://app@localhost:3306/app` | `mysql` (go-sql-driver), with the URL converted to its format | `GET_LOCK` |
| `sqlite:app.db` or `file:app.db` | `sqlite` (modernc), then `sqlite3` (mattn) | None |

* The scheme can be in any case, and `postgres` and `mysql` URLs need the `//` after it.
* In a `mysql://` URL, percent-encode special characters such as `/ ? # %` in the user name and password.
* The path of a `sqlite:` URL is percent-decoded, so `sqlite:my%20app.db` opens `my app.db`.
* Use `-driver` to choose the driver yourself. A `postgres`, `mysql`, or `sqlite` URL is still converted for it, and any other URL or data source name is passed to it unchanged.

**Flags.** Every command accepts these, before or after its name:

| Flag | Meaning |
|------|---------|
| `-dir` | Directory of migration files. Defaults to `migrations`. |
| `-table`, `-schema` | Name and schema of the history table. The name defaults to `migrasql_migrations`. |
| `-lock` | `auto` (the default), `postgres`, `mysql`, or `none`. `auto` picks the lock from the URL. |
| `-timeout` | Give up after this long, such as `5m`, including the wait for the lock. |
| `-allow-out-of-order` | Apply pending migrations which sort before applied ones, such as after merging two branches. |
| `-allow-missing` | Allow applied migrations whose files are gone. |
| `-allow-no-down` | Let `down` roll back a migration without a Down section by only removing it from the history. |
| `-reject-changed` | Fail, instead of warning, when an applied migration was edited. See [Changed Migrations](#changed-migrations). |
| `-v` | Also show each statement, and each wait for the lock. |
| `-log-format` | `text` (the default), or `json` for JSON lines on stderr, such as for CI. |

Some commands have their own flags:

| Command | Flags |
|---------|-------|
| `up` | `-n N` to apply at most N migrations, `-to ID` to stop after one, `-dry-run` to print the SQL instead |
| `down` | `-n N` (default 1), `-to ID` to roll back the ones applied after it, `-all`, `-dry-run` |
| `mark`, `unmark` | `-n N` and `-to ID`, and `-all` for `unmark` |
| `status` | `-json` |
| `reset` | `-yes`, which it requires because it rolls back every migration |

An explicit `-n` must be 1 or more.

**Stopping.** Ctrl-C or SIGTERM stops the command and still releases the lock, which can take up to 30 seconds if the database stops responding. A second Ctrl-C ends the program at once, and the database releases the lock when the connection closes.

**Exit status.** 0 on success, 1 on failure, 2 for an invalid command line, and 130 or 143 when Ctrl-C or SIGTERM stopped a command.

**Installing.** To keep pgx out of your module's `go.mod`, track the tool in a separate modfile:

```sh
cp go.mod tools.mod && cp go.sum tools.sum
go get -tool -modfile=tools.mod github.com/novabyte/migrasql/cmd/migrasql@latest
go tool -modfile=tools.mod migrasql up
```

Or install it as a standalone program with `go install github.com/novabyte/migrasql/cmd/migrasql@latest`.

### Other Databases

The `migrasql` command includes only the pgx driver, so it doesn't add other drivers to your module. For MySQL, MariaDB, SQLite, or another PostgreSQL driver, build the same tool with the driver you need. Package `cli` is the whole command line tool, with no dependencies:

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
export DATABASE_URL='mysql://app@localhost:3306/app'
go tool migrate up
```

### Library

```sh
go get github.com/novabyte/migrasql
```

A `Migrator` applies the migrations from a source to a database:

```go
import (
    "context"
    "database/sql"
    "embed"

    "github.com/novabyte/migrasql"
)

//go:embed migrations/*.sql
var migrations embed.FS

func migrate(ctx context.Context, db *sql.DB) error {
    migrator := &migrasql.Migrator{
        DB:     db,
        Source: &migrasql.FSMigrationSource{FileSystem: migrations, RootDir: "migrations"},
        Lock:   migrasql.PostgresLock,
    }
    _, err := migrator.Exec(ctx, migrasql.Up, migrasql.ExecOptions{})
    return err
}
```

| Method | What it does |
|--------|--------------|
| `Exec` | Applies (`Up`) or rolls back (`Down`) migrations. `ExecOptions` limits how many with `Max`, or where to stop with `Target`. |
| `Status` | Lists each migration as pending, applied, or missing, and whether an applied one was edited. It doesn't change the database. |
| `Plan` | Returns the migrations which `Exec` would run, without running them. |
| `Mark` | Records migrations as applied, or removes them from the history, without running them. Use it to adopt an existing database. |

> [!WARNING]
> `Exec` with `Down` and no `Max` or `Target` rolls back **every** applied migration. To roll back only the last one, pass `migrasql.ExecOptions{Max: 1}`.

**Sources.** Migrations can come from:

* `FSMigrationSource` - A directory in any `fs.FS`, such as an `embed.FS`, so the migrations are built into your program.
* `DirMigrationSource` - A directory on disk.
* `MemoryMigrationSource` - Migrations created in Go.

**Locking.** Set `Lock` to `PostgresLock` or `MySQLLock`, or to `AutoLock` if your program can't know its database in advance. Without a lock, don't run two migrators against one database at the same time. SQLite has no suitable lock, so leave `Lock` unset for it.

**Logging.** Set `OnEvent` to follow progress. `LogEvents` logs each event with `log/slog`:

```go
migrator.OnEvent = migrasql.LogEvents(slog.Default())
```

Migrations are logged at `INFO`, edited migrations at `WARN`, failures at `ERROR`, and each statement and wait for the lock at `DEBUG`. Only the `DEBUG` records of statements include SQL, which can contain secrets such as passwords.

**Errors.** When `Plan`, `Exec`, or `Mark` refuse to run, the error wraps `ErrChanged`, `ErrMissing`, `ErrOutOfOrder`, or `ErrNoDown`, so you can check the reason with `errors.Is`. The message names the migrations, and the `Migrator` field which allows them.

**Testing.** `pgcheck.Check`, from package `github.com/novabyte/migrasql/pgcheck`, finds statements which PostgreSQL won't run inside a transaction, in migrations not marked `notransaction`. It needs no database, so it fits in a test:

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

### In Your Application

Your application can run its own migrations as a subcommand, such as `app migrate up`, so the program you deploy carries its migrations and needs no separate tool. Pass package `cli` the `Migrator` your application already uses, here with the embedded migrations from the [Library](#library) example:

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
        code := cli.Run(ctx, os.Args[2:], cli.Options{Name: "app migrate", Migrator: migrator})
        stop()
        os.Exit(code)
    }

    // Start the application.
}
```

```sh
app migrate status
app migrate up -v
```

* **Database.** Commands use the application's database, and never close it. `-url`, `-url-env`, or `-driver` connect to another database instead.
* **Settings.** The `Migrator`'s table, schema, lock, and other settings are the defaults, so a command can't use the wrong history table by mistake. A flag changes a setting only when it's given.
* **Lock.** If the `Migrator` has no `Lock`, commands use `AutoLock`, which asks the database whether it's PostgreSQL, MySQL, MariaDB, or SQLite, and locks to match. Any other database is an error, so set `Lock` yourself, or run with `-lock none`.
* **New files.** The embedded migrations are used, and `-dir` is only for `new`. Set `Options.Dir` to the directory you embed, such as `cmd/app/migrations`, so `app migrate new` adds files where the next build finds them.
* **Progress.** The `Migrator`'s `OnEvent`, such as `LogEvents`, is called as well as the command's own output.

## How It Works

### History Table

Applied migrations are recorded in the `migrasql_migrations` table:

```sql
CREATE TABLE IF NOT EXISTS migrasql_migrations (
  id VARCHAR(191) NOT NULL PRIMARY KEY,
  applied_at VARCHAR(32) NOT NULL,  -- UTC, such as 2026-03-12T12:00:00.000000Z
  checksum VARCHAR(64)              -- SHA-256 of the Up statements
)
```

* The same SQL works on PostgreSQL, MySQL, MariaDB, and SQLite, so migrasql needs no per-database settings.
* `applied_at` is text in a fixed format, because no timestamp type behaves the same way on all of them.
* Only commands which change the database create the table, as do `Exec` and `Mark` in Go. `status` and `-dry-run` only read it, so they also work on a read replica.

### Changed Migrations

The checksum is calculated from the Up statements without their comments and extra whitespace, so reformatting a file doesn't change it. When an applied migration's Up statements are edited:

* `status` reports it as `applied (changed)`.
* `up` and `down` print a warning, and carry on.

With `-reject-changed` (`Migrator.RejectChanged`), an edit is an error instead. `up`, `down`, `redo`, `reset`, and `-dry-run` then fail before running anything, and `status` exits with status 1 after its output, so CI can catch the edit.

If the edit was intended, record the new checksum: `unmark` the history back to the migration before the edited one, then `mark` the history forward to the last applied migration. Give `-to` both times, so no pending migration is recorded by mistake:

```sh
go tool migrasql unmark -to 0004_orders.sql   # the migration before the edited one, or -all if there's none
go tool migrasql mark -to 0007_invoices.sql   # the last applied migration
```

### Locking

Every command which uses the database holds the lock while it reads the history and runs migrations, all on one connection.

* PostgreSQL uses a session-level advisory lock, and MySQL and MariaDB use `GET_LOCK`.
* SQLite has no lock which lasts across transactions, so don't run two migrators against one SQLite database at the same time.
* The lock belongs to the history table, so migrators with a different table or schema don't wait for each other. Without a schema, the lock uses the current schema on PostgreSQL, and the current database on MySQL.

### Failures

A failed migration is rolled back together with its history record, and the run stops there. Migrations which ran before it stay applied.

A `notransaction` migration has no transaction to roll back, so its earlier statements stay applied. Its statements can also change settings for the rest of the session, such as with `SET`:

* Within a run, those settings carry over to the migrations after it, so `RESET` them at the end of the migration.
* After a run which included one, migrasql closes the connection instead of returning it to the pool, so the settings never reach your application's queries.
* For an in-memory SQLite database, set `Migrator.ReuseConnection`, because closing the connection deletes the database.

## Database Notes

### PostgreSQL

**Statements which need `notransaction`.** PostgreSQL refuses to run these inside a transaction, and `migrasql validate` and `pgcheck.Check` warn about them:

* `CREATE INDEX CONCURRENTLY`, `DROP INDEX CONCURRENTLY`, and `REINDEX ... CONCURRENTLY`
* `REINDEX SCHEMA`, `REINDEX DATABASE`, and `REINDEX SYSTEM`
* `ALTER TABLE ... DETACH PARTITION ... CONCURRENTLY`
* `VACUUM`, and `CLUSTER` without a table name
* `CREATE DATABASE`, `DROP DATABASE`, and `ALTER DATABASE ... SET TABLESPACE`
* `CREATE TABLESPACE` and `DROP TABLESPACE`
* `CREATE SUBSCRIPTION`, unless `create_slot = false` or `connect = false`, and `DROP SUBSCRIPTION`
* `ALTER SYSTEM`

The check reads the keywords of each statement, so it can't see statements run by a `DO` block or a function, or ones refused only for some tables, such as a `REINDEX TABLE` of a partitioned table.

Put each of these statements in its own migration marked `notransaction`. A failed `CREATE INDEX CONCURRENTLY` leaves an invalid index behind, so make the migration safe to run again:

```sql
-- +migrate Up notransaction
DROP INDEX CONCURRENTLY IF EXISTS users_email_idx;
CREATE INDEX CONCURRENTLY users_email_idx ON users (email);

-- +migrate Down notransaction
DROP INDEX CONCURRENTLY IF EXISTS users_email_idx;
```

**Lock timeouts.** A migration which waits for a busy table blocks every query queued behind it. Set a limit inside the migration's transaction with `SET LOCAL`:

```sql
-- +migrate Up
SET LOCAL lock_timeout = '5s';
ALTER TABLE users ADD COLUMN email text;
```

A plain `SET` lasts for the rest of the session, including later migrations in the same run. The same goes for `search_path` and `role`. A `notransaction` migration has no transaction for `SET LOCAL`, so use `SET`, and `RESET` the setting at the end:

```sql
-- +migrate Up notransaction
SET statement_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS users_email_idx;
CREATE INDEX CONCURRENTLY users_email_idx ON users (email);
RESET statement_timeout;
```

**Schemas.** Without `-schema`, the history table goes in the first schema of the `search_path`. If your migrations change the `search_path`, set `-schema` (`Migrator.Schema`) so the history table stays in one place.

**Connection poolers.** The advisory lock needs one server session for the whole run. Connect directly or through a session-mode pool, not a transaction-mode pool such as:

* PgBouncer with `pool_mode=transaction`
* Supabase's port 6543
* Neon's `-pooler` host

**Prepared statements.** The pgx driver, which the `migrasql` command uses, prepares statements on the server by default. If your pooler doesn't support prepared statements, add `default_query_exec_mode=simple_protocol` to the URL.

**Compatible databases.** These are supported on a best-effort basis, and aren't tested in CI:

* **Amazon RDS and Aurora, Cloud SQL, AlloyDB, Neon, Supabase, TimescaleDB, and Citus** - These behave like PostgreSQL. Follow the note on connection poolers.
* **CockroachDB** - `pg_advisory_lock` is accepted but locks nothing, so don't run two migrators at once. Schema changes run as background jobs, and transactions may need to be retried when they fail with SQLSTATE 40001.
* **YugabyteDB** - Advisory locks need a recent version with the feature turned on. Otherwise use `-lock none`, and run one migrator at a time.
* **Amazon Redshift and Aurora DSQL** - Not supported. They have no advisory locks, and DSQL doesn't allow DDL and DML in one transaction.

### MySQL and MariaDB

**DDL isn't transactional.** MySQL and MariaDB commit each DDL statement as it runs, so a migration which fails part way through can leave its earlier statements applied, even without `notransaction`. Keep each migration to one DDL statement where you can.

**Comments.** Write comments with `--`, followed by a space as MySQL requires, rather than `#`. A `#` comment is only recognized when it starts its own line, and the `#` is followed by a space or the end of the line. Any other `#`, such as `#note`, or `id int, # the key` after SQL on the same line, is read as SQL. It can then comment out the rest of the statement, or cause a parse error if the comment contains an apostrophe.

```sql
CREATE TABLE users (
  id int, -- the primary key
  name text
);
```

**Quotes inside strings.** Write a single quote inside a string as two single quotes (`''`), not with a backslash (`\'`). migrasql reads strings the standard SQL way, as PostgreSQL and SQLite do, so `'user\'s'` is read as the string `'user\'` followed by `s'`, which causes a parse error or splits the statement in the wrong place. MySQL accepts `''` in every SQL mode:

```sql
ALTER TABLE users MODIFY email varchar(255) COMMENT 'the user''s login email';
```

**Names in backticks** are read as quoted names, so they may contain `;`, `--`, or quotes. This applies on every database, so a PostgreSQL operator whose name contains a backtick isn't supported.

**Executable comments** are kept and sent to the database: MySQL's `/*! ... */`, MariaDB's `/*M! ... */`, and optimizer hints `/*+ ... */`. Other comments are removed.

**Stored programs.** Write procedures, functions, triggers, and events with ordinary `;` separators, without `DELIMITER`, which is a command of the `mysql` client rather than SQL. If the body is a single `IF`, `WHILE`, `LOOP`, `REPEAT`, or `FOR` statement, wrap it in `BEGIN ... END`, otherwise its first `;` ends the statement:

```sql
CREATE TRIGGER users_default_name BEFORE INSERT ON users FOR EACH ROW
BEGIN
  IF NEW.name IS NULL THEN SET NEW.name = 'unknown'; END IF;
END;
```

### SQLite

**Quoted names.** Quote names with double quotes, such as `"end date"`, not with square brackets. migrasql reads brackets as punctuation and the name inside them as SQL, so repeated spaces in it collapse into one, and a word such as `end`, a `;`, or `--` can split the statement in the wrong place.

**Rebuilding a table.** SQLite's `ALTER TABLE` can only rename a table, and rename, add, or drop a column. Other changes, such as a column's type, `NOT NULL`, or constraints, need the table rebuilt: create a new table, copy the rows into it, drop the old table, and rename the new one. The SQLite `ALTER TABLE` documentation describes this under "Making Other Kinds Of Table Schema Changes".

Turn foreign keys off for the rebuild, or dropping the old table deletes its rows first and runs any `ON DELETE CASCADE` actions in other tables. `PRAGMA foreign_keys` has no effect inside a transaction, so mark the migration `notransaction`, and begin and commit the transaction yourself:

```sql
-- +migrate Up notransaction
PRAGMA foreign_keys = OFF;
BEGIN;
CREATE TABLE users_new (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  email TEXT NOT NULL DEFAULT ''
);
INSERT INTO users_new (id, name, email) SELECT id, name, coalesce(email, '') FROM users;
DROP TABLE users;
ALTER TABLE users_new RENAME TO users;
CREATE INDEX users_name_idx ON users (name);
COMMIT;
PRAGMA foreign_keys = ON;
```

* Dropping the old table also drops its indexes and triggers, so create them again after the rename, and check any views which use the table.
* `PRAGMA foreign_key_check` reports problems as rows, which migrasql doesn't read. Run it yourself after the migration, such as in the `sqlite3` shell or a test.
* migrasql records the migration in its history table after your `COMMIT`. If the process stops between the two, the rebuild is applied but not recorded.
* If a statement fails, migrasql closes the connection instead of returning it to the pool, so your open transaction is rolled back and the `PRAGMA` doesn't carry over to later queries.

## Contribute

Bug reports and pull requests are welcome on GitHub. If you'd like to add a feature, please open an issue first to discuss it.

The codebase requires Go 1.26 or later, and has three Go modules:

| Module | Contents |
|--------|----------|
| `.` | The library, and packages `cli` and `pgcheck`. No dependencies. |
| `cmd/migrasql` | The ready-made command line tool, with pgx. |
| `tests` | Mocked and real-database tests, with their test-only dependencies. |

Run these commands from the repository root:

```sh
go test ./...                        # test the library, cli, pgcheck, and the SQL parser
(cd tests && go test ./...)          # run the mocked tests, and the real-database tests on SQLite
(cd cmd/migrasql && go build ./...)  # build the command line tool
go test -run '^$' -fuzz FuzzParse -fuzztime 30s ./internal/parse  # fuzz the SQL parser
```

The tests in `tests` also run against PostgreSQL and MySQL when these are set:

```sh
export MIGRASQL_TEST_POSTGRES_URL='postgres://postgres@127.0.0.1:5432/postgres?sslmode=disable'
export MIGRASQL_TEST_MYSQL_DSN='root:secret@tcp(127.0.0.1:3306)/'
```

With [Task](https://taskfile.dev) installed, `task` checks the formatting, and vets and tests every module, as CI does.

## License

This project is licensed under the [Apache License 2.0](LICENSE).
