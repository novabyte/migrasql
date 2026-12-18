migrasql
===

> A minimal SQL schema migration tool and library in Go.

- **Zero dependencies.** The library uses only the Go standard library and works with any `database/sql` driver.
- **PostgreSQL first.** It also supports PostgreSQL-compatible databases, MySQL, MariaDB and SQLite on a best-effort basis, using one history table definition for all of them.
- **Plain SQL files.** Statements are split for you, including `$$` bodies, triggers and stored procedures. Files written for [sql-migrate](https://github.com/rubenv/sql-migrate) work as they are.
- **A command line tool.** Run it as a Go tool dependency of your module, so migrations can be run outside your application, or build it into your application as a `migrate` subcommand with its migrations embedded.

## Contents

- [Install](#install)
- [Migration files](#migration-files)
- [Command line](#command-line)
- [Library](#library)
- [In your application](#in-your-application)
- [How it works](#how-it-works)
- [Database notes](#database-notes)
- [Development](#development)

## Install

**The command line tool**, with the pgx driver for PostgreSQL, as a tool of your module (Go 1.26 or later):

```sh
go get -tool github.com/novabyte/migrasql/cmd/migrasql@latest
go tool migrasql help
```

To keep pgx out of your module's `go.mod`, track the tool in a separate modfile:

```sh
cp go.mod tools.mod && cp go.sum tools.sum
go get -tool -modfile=tools.mod github.com/novabyte/migrasql/cmd/migrasql@latest
go tool -modfile=tools.mod migrasql up
```

You can also install it as a standalone program with `go install github.com/novabyte/migrasql/cmd/migrasql@latest`.

**The library** (Go 1.26 or later):

```sh
go get github.com/novabyte/migrasql
```

**Other databases or built-in migrations.** For MySQL, SQLite, another PostgreSQL driver, or migrations embedded in your program, write a small `main` package with the driver you want. Package `cli` has no dependencies:

```go
// cmd/migrate/main.go
package main

import (
    "embed"

    _ "modernc.org/sqlite"

    "github.com/novabyte/migrasql"
    "github.com/novabyte/migrasql/cli"
)

//go:embed migrations/*.sql
var migrations embed.FS

func main() {
    cli.Main(cli.Options{
        Migrator: &migrasql.Migrator{
            Source: &migrasql.FSMigrationSource{FileSystem: migrations, RootDir: "migrations"},
        },
    })
}
```

Declare it as a tool and run it:

```sh
go get -tool ./cmd/migrate
go tool migrate up
```

**Inside your application.** To run migrations as a subcommand of your own server, such as `app migrate up`, with its database and settings, see [In your application](#in-your-application).

## Migration files

Each migration is a `.sql` file, and its filename is its ID.

- A `-- +migrate Up` comment starts the statements which apply the migration.
- An optional `-- +migrate Down` comment starts the statements which roll it back.
- Directives aren't case-sensitive, and may also be written as `/* +migrate Up */`.

```sql
-- +migrate Up
CREATE TABLE users (
  id bigint PRIMARY KEY,
  name text NOT NULL
);

-- +migrate Down
DROP TABLE users;
```

**Naming and order:**
- Migrations are applied in the order of their filenames, compared as plain text.
- Start names with a timestamp (`go tool migrasql new add_users` creates `20260312120000_add_users.sql`) or a zero-padded number (`0001_add_users.sql`).
- Numbered names whose text order contradicts their numbers, such as `10_b.sql` and `2_a.sql`, are an error.
- Names may only use ASCII letters, digits, `.`, `_` and `-`.
- Only files directly in the directory are read. A symbolic link may point to another file inside the directory, but one that points outside it is an error.

**Statements** end at a `;`. A `;` inside any of these does not end the statement, so they need no special markup:
- a string or a quoted identifier
- a comment
- parentheses, such as the actions of a PostgreSQL `CREATE RULE ... DO INSTEAD (...; ...)`
- a PostgreSQL `$$` body
- the `BEGIN ... END` body of a trigger, procedure, function or event, including PostgreSQL `BEGIN ATOMIC`, and a MariaDB `BEGIN NOT ATOMIC ... END` block

```sql
-- +migrate Up
CREATE FUNCTION touch() RETURNS trigger AS $$
BEGIN
  NEW.updated_at := now();
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
```

**Plain SQL only.** Files are sent to the database, not run by a command-line client, so psql meta-commands such as `\set` or `\connect`, `COPY ... FROM STDIN` and the mysql client's `DELIMITER` are an error. Files may use LF, CRLF or CR line endings and may start with a UTF-8 byte order mark.

**Transactions.** Each migration runs in a transaction together with its change to the history table.
- Add `notransaction` to a directive for statements which cannot run in a transaction, such as `-- +migrate Up notransaction`.
- `migrasql validate` warns about PostgreSQL statements which need it. In Go, `pgcheck.Check(migrations)` from package `github.com/novabyte/migrasql/pgcheck` returns the same warnings, so a test can fail on them.

**sql-migrate compatibility.** Its `-- +migrate StatementBegin` and `-- +migrate StatementEnd` comments are accepted and ignored. Every statement still needs its closing `;`.

## Command line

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

**Database URL.** It is read from `DATABASE_URL`. Use `-url` to give it directly, or `-url-env NAME` to read it from another variable. The URL scheme picks the driver and the lock:

| URL | Driver tried | Lock |
|---|---|---|
| `postgres://user:pass@host:5432/db?sslmode=disable` | `pgx` or `pgx/v5`, then `postgres` (lib/pq) | PostgreSQL advisory lock |
| `mysql://user:pass@host:3306/db` | `mysql` (go-sql-driver), with the URL converted to its DSN format | `GET_LOCK` |
| `sqlite:path/app.db` or `file:app.db?...` | `sqlite` (modernc), then `sqlite3` (mattn) | none |

Use `-driver` to choose the driver yourself. A `postgres://`, `mysql://` or `sqlite:` URL is still converted for it, and any other URL or data source name is passed to it unchanged. The path in a `sqlite:` URL is percent-decoded, so `sqlite:my%20app.db` opens `my app.db`. In a `mysql://` URL, percent-encode special characters such as `/ ? # %` in the credentials. The scheme may be in any case, and a `postgres` or `mysql` URL needs the `//` after its scheme.

Prefer the environment variable to `-url`, which leaves credentials visible in process listings and shell history. Error messages never include the URL.

Other flags may come before or after the command:

| Flag | Meaning |
|---|---|
| `-dir` | Directory of migration files. Defaults to `migrations`. |
| `-table`, `-schema` | Name and schema of the history table. |
| `-lock auto\|postgres\|mysql\|none` | Lock to hold while migrating. |
| `-timeout 5m` | Give up after this long, including the wait for the lock. |
| `-allow-out-of-order` | Apply pending migrations that sort before applied ones, for example after merging two branches. |
| `-allow-missing` | Allow applied migrations whose files are gone. |
| `-allow-no-down` | Let `down` remove migrations without a Down section from the history. Otherwise rolling one back is an error. |
| `-reject-changed` | Fail instead of warning when an applied migration was edited, see [Changed migrations](#how-it-works). |
| `-v` | Also show each statement as it completes, and each wait for the lock. |
| `-log-format text\|json` | `json` writes progress as JSON lines on stderr instead of text, for CI. A failed command ends with an `ERROR` record. With `-v`, statements and lock waits are included as `DEBUG` records. Durations are in nanoseconds. |

Examples:

```sh
go tool migrasql new add_users           # create migrations/<timestamp>_add_users.sql
go tool migrasql validate                # parse every file, no database needed
go tool migrasql up -dry-run             # print the SQL which would run
go tool migrasql up                      # apply everything pending
go tool migrasql up -v                   # also show each statement and lock wait
go tool migrasql -log-format json up     # JSON lines on stderr, for CI
go tool migrasql up -to 0003_orders.sql  # apply up to and including one migration
go tool migrasql status                  # or: status -json
go tool migrasql down                    # roll back the last migration (-n 3, -to ID, -all)
go tool migrasql reset -yes              # roll back everything and apply it all again, for development
go tool migrasql mark -to 0005_base.sql  # adopt an existing database without running 0001-0005
```

Flags may also follow a command's arguments, as in `new add_users -dir db`. `-n` must be 1 or more, and `reset` asks for `-yes` because it rolls back every migration.

Ctrl-C or SIGTERM stops the command and still releases the lock, which can take up to 30 seconds if the database stops responding. A second Ctrl-C ends the program at once, and the database then releases the lock when the connection closes. The exit status is 0 on success, 1 on failure, 2 for an invalid command line, and 130 or 143 when Ctrl-C or SIGTERM stopped a command.

## Library

```go
import (
    "context"
    "database/sql"
    "embed"
    "log/slog"

    _ "github.com/jackc/pgx/v5/stdlib"
    "github.com/novabyte/migrasql"
)

//go:embed migrations/*.sql
var migrations embed.FS

func migrate(ctx context.Context, db *sql.DB, logger *slog.Logger) error {
    m := &migrasql.Migrator{
        DB:      db,
        Source:  &migrasql.FSMigrationSource{FileSystem: migrations, RootDir: "migrations"},
        Lock:    migrasql.PostgresLock,
        OnEvent: migrasql.LogEvents(logger),
    }
    _, err := m.Exec(ctx, migrasql.Up, migrasql.ExecOptions{})
    return err
}
```

`Migrator` methods:

| Method | Purpose |
|---|---|
| `Status` | Lists each migration as pending, applied or missing, and flags applied migrations that were changed. It doesn't change the database. |
| `Plan` | Returns what `Exec` would run, without running it. |
| `Exec` | Applies (`Up`) or rolls back (`Down`) migrations, limited by `ExecOptions.Max` and `Target`. **Down with no `Max` or `Target` rolls back everything.** |
| `Mark` | Changes only the history table, for adopting an existing database or repairing the history. |

**Progress.** Set `OnEvent` to follow a run: lock waits, each migration starting, completing or failing, and each statement. `migrasql.LogEvents(logger)` logs them with `log/slog`: migrations at `INFO`, changed migrations at `WARN`, failures at `ERROR`, and statements and lock waits at `DEBUG`. Only the `DEBUG` statement records include SQL text, which can contain secrets such as passwords.

**Errors.** When `Plan`, `Exec` or `Mark` refuse to run, the error wraps `migrasql.ErrChanged`, `ErrMissing`, `ErrOutOfOrder` or `ErrNoDown`, so a program can tell the reasons apart with `errors.Is`. The message names the migrations and the `Migrator` field which allows them.

**Checking migrations in a test.** `pgcheck.Check`, from package `github.com/novabyte/migrasql/pgcheck`, reports statements which PostgreSQL won't run inside a transaction, in migrations not marked `notransaction`. It needs no database:

```go
func TestMigrations(t *testing.T) {
    source := &migrasql.FSMigrationSource{FileSystem: migrations, RootDir: "migrations"}
    all, err := source.Load(t.Context()) // also fails on files which don't parse
    if err != nil {
        t.Fatal(err)
    }
    for _, warning := range pgcheck.Check(all) {
        t.Error(warning)
    }
}
```

## In your application

An application server can run its own migrations as a `migrate` subcommand, so the binary you deploy carries its migrations and needs no separate tool. Pass package `cli` the `Migrator` the application already uses, as in the `cli` package's subcommand example.

```go
// cmd/app/main.go
package main

import (
    "context"
    "database/sql"
    "embed"
    "log"
    "os"
    "os/signal"
    "syscall"

    _ "github.com/jackc/pgx/v5/stdlib"
    "github.com/novabyte/migrasql"
    "github.com/novabyte/migrasql/cli"
)

//go:embed migrations/*.sql
var migrations embed.FS

func main() {
    db, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))
    if err != nil {
        log.Fatal(err)
    }
    migrator := &migrasql.Migrator{
        DB:     db,
        Source: &migrasql.FSMigrationSource{FileSystem: migrations, RootDir: "migrations"},
        Lock:   migrasql.PostgresLock,
        Table:  "app_migrations",
    }

    if len(os.Args) > 1 && os.Args[1] == "migrate" {
        ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
        context.AfterFunc(ctx, stop) // a second Ctrl-C ends the program at once
        code := cli.Run(ctx, os.Args[2:], cli.Options{
            Name:     "app migrate",
            Migrator: migrator,
            Dir:      "cmd/app/migrations", // where "migrate new" adds files
        })
        stop()
        db.Close()
        os.Exit(code)
    }

    // ... serve
}
```

```sh
app migrate status
app migrate up -v
go run ./cmd/app migrate new add_orders   # during development, from the module root
```

- **Database.** Commands use the application's database and never close it. `-url`, `-url-env` or `-driver` connect to another database instead when given.
- **Settings.** The `Migrator`'s `Table`, `Schema`, `Lock`, `Allow` and `RejectChanged` settings are the defaults, so `app migrate up` can't use the wrong history table. Flags change them only when given.
- **Migrations.** The embedded migrations are used. `-dir` is only for `new`, which writes to `Options.Dir`, so new files are embedded on the next build.
- **Lock.** If the `Migrator` has no `Lock`, commands use `migrasql.AutoLock`. It asks the database whether it is PostgreSQL, MySQL or MariaDB, or SQLite, and locks accordingly. Any other database is an error, so set `Lock` yourself, or run with `-lock none`.
- **Progress.** The `Migrator`'s `OnEvent`, such as `LogEvents`, is called as well as the command's own output.

## How it works

**History table.** Applied migrations are recorded in `migrasql_migrations`:

```sql
CREATE TABLE IF NOT EXISTS migrasql_migrations (
  id VARCHAR(191) NOT NULL PRIMARY KEY,
  applied_at VARCHAR(32) NOT NULL,  -- UTC, e.g. 2026-03-12T12:00:00.000000Z
  checksum VARCHAR(64)              -- SHA-256 of the Up statements
)
```

- The same SQL works on PostgreSQL, MySQL, MariaDB and SQLite, so migrasql needs no per-database settings.
- `applied_at` is text in a fixed format, because no timestamp type behaves the same on all of them.
- Only `Exec` and `Mark` create the table. `Status` and `Plan` only read it, so they also work on read replicas.

**Changed migrations.** The checksum is calculated from the Up statements after comments and extra whitespace are removed, so reformatting a file doesn't change it. If an applied migration's Up statements change later:
- `status` reports it as `applied (changed)`.
- `up` and `down` print a warning but still run.

To make a changed migration an error instead, pass `-reject-changed` (`Migrator.RejectChanged`). Then `up`, `down`, `redo`, `reset` and `-dry-run` fail before running anything, and `status` exits with status 1 after printing, so CI can catch the edit. `mark` and `unmark` still work, so if the edit was intended you can record the new checksum: `unmark -to` the migration applied just before the edited one (or `unmark -all` if there is none), then `mark -to` the last migration which was applied. Give `-to` both times, so no pending migration is marked as applied by mistake.

**Locking.** Every command holds the lock while it reads the history and runs migrations, all on one connection.
- PostgreSQL uses a session-level advisory lock, and MySQL uses `GET_LOCK`.
- SQLite has no lock that lasts across transactions, so don't run two migrators against one SQLite database at the same time.
- In Go, set `Migrator.Lock` to `PostgresLock` or `MySQLLock`, or to `AutoLock` if the program can't know its database in advance. `AutoLock` runs `SELECT version()` first to choose, which costs one query per call.
- The lock belongs to the history table, so migrators with a different `-table` or `-schema` don't wait for each other. Without `-schema`, it uses the current schema on PostgreSQL and the current database on MySQL.

**Failures.** A failed migration is rolled back with its history change, and `Exec` stops there.
- Migrations which ran before it stay applied.
- For a `notransaction` migration, earlier statements are not rolled back. The connection is closed rather than returned to the pool, so session state such as an open transaction or a changed setting isn't reused.

**Session state.** Statements in a `notransaction` migration can change settings for the rest of the session. If a run includes one, migrasql closes the connection at the end of the run instead of returning it to the pool, so those settings don't reach your application's later queries.
- Within the run, the settings still apply to the migrations after it, so reset them at the end of the migration.
- For an in-memory SQLite database, set `Migrator.ReuseConnection`, because closing the connection deletes the database.

## Database notes

### PostgreSQL

**Statements which need `notransaction`.** PostgreSQL refuses to run these inside a transaction block, and `migrasql validate` and `pgcheck.Check` warn about them:
- `CREATE INDEX CONCURRENTLY`, `DROP INDEX CONCURRENTLY`, `REINDEX ... CONCURRENTLY`
- `REINDEX SCHEMA`, `REINDEX DATABASE`, `REINDEX SYSTEM`
- `ALTER TABLE ... DETACH PARTITION ... CONCURRENTLY`
- `VACUUM`, and `CLUSTER` without a table name
- `CREATE DATABASE`, `DROP DATABASE`, `ALTER DATABASE ... SET TABLESPACE`
- `CREATE TABLESPACE`, `DROP TABLESPACE`
- `CREATE SUBSCRIPTION` (unless `create_slot = false` or `connect = false`), `DROP SUBSCRIPTION`
- `ALTER SYSTEM`

The check reads each statement's keywords, so it can't see statements run by a `DO` block or a function, or ones refused only for some tables, such as `REINDEX TABLE` of a partitioned table.

Put each one in its own migration marked `notransaction`. If `CREATE INDEX CONCURRENTLY` fails, it leaves an invalid index behind, so make the migration safe to run again:

```sql
-- +migrate Up notransaction
DROP INDEX CONCURRENTLY IF EXISTS users_email_idx;
CREATE INDEX CONCURRENTLY users_email_idx ON users (email);

-- +migrate Down notransaction
DROP INDEX CONCURRENTLY IF EXISTS users_email_idx;
```

**Lock timeouts.** A migration that waits for a busy table can block every query queued behind it. Set a limit inside the migration's transaction:

```sql
-- +migrate Up
SET LOCAL lock_timeout = '5s';
ALTER TABLE users ADD COLUMN email text;
```

Use `SET LOCAL`, not `SET`. A plain `SET` lasts for the rest of the session, which includes later migrations in the same run and, for an application, the connection after it returns to the pool. The same goes for `search_path` and `role`.

A `notransaction` migration has no transaction for `SET LOCAL`, so use `SET` and `RESET` the setting at the end:

```sql
-- +migrate Up notransaction
SET statement_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS users_email_idx;
CREATE INDEX CONCURRENTLY users_email_idx ON users (email);
RESET statement_timeout;
```

**Schemas.** Without `-schema`, the history table goes in the first schema of the `search_path`. If migrations change `search_path`, set `-schema` (`Migrator.Schema`) so the history table always stays in the same place.

**Connection poolers.** The advisory lock needs one server session for the whole run. Connect directly or through a session-mode pool, not a transaction-mode pool:
- PgBouncer with `pool_mode=transaction`
- Supabase's port 6543
- Neon's `-pooler` host

**Prepared statements.** The pgx driver, which the `migrasql` command uses, prepares statements on the server by default, including migrasql's lock and history queries. If you connect through a pooler which doesn't support prepared statements, add `default_query_exec_mode=simple_protocol` to the URL.

**Compatible databases** (best effort, not tested in CI):
- **Amazon RDS and Aurora, Cloud SQL, AlloyDB, Neon, Supabase, TimescaleDB, Citus:** these behave like PostgreSQL. Follow the pooler note above.
- **CockroachDB:** `pg_advisory_lock` is accepted but locks nothing, so don't run two migrators at once. Schema changes run as background jobs, and transactions may need to be retried when they fail with SQLSTATE 40001.
- **YugabyteDB:** advisory locks need a recent version with the feature enabled. Otherwise use `-lock none` and run one migrator at a time.
- **Amazon Redshift and Aurora DSQL:** not supported. They have no advisory locks, and DSQL doesn't allow DDL and DML in one transaction.

### MySQL and MariaDB

**DDL is not transactional.** MySQL and MariaDB commit each DDL statement as it runs. A migration which fails part way through can leave earlier statements applied, even without `notransaction`. Keep each migration to one DDL statement where you can.

> [!NOTE]
> **MySQL users:** write comments in migration files with `--` (followed by a space, as MySQL requires) rather than `#`. A `#` comment is only recognised when it starts its own line and the `#` is followed by a space or the end of the line. Any other `#`, such as `#note` or `id int, # the key` after SQL on the same line, is passed through as SQL and can comment out the rest of the statement, or cause a parse error if the comment contains an apostrophe.
>
> ```sql
> CREATE TABLE users (
>   id int, -- the primary key
>   name text
> );
> ```

**Quotes inside strings:** write a single quote inside a string as two single quotes (`''`), not with a backslash (`\'`). migrasql reads strings the standard SQL way, which Postgres and SQLite also use, so `'user\'s'` is read as the string `'user\'` followed by `s'`. That causes a parse error or splits the statement in the wrong place. MySQL accepts `''` in every SQL mode.

```sql
ALTER TABLE users MODIFY email varchar(255) COMMENT 'the user''s login email';
```

**Names in backticks** are read as quoted names, so they may contain `;`, `--` or quotes. This applies on every database, so a PostgreSQL operator whose name contains a backtick isn't supported.

**Executable comments** are kept and sent to the database: MySQL's `/*! ... */`, MariaDB's `/*M! ... */` and optimizer hints `/*+ ... */`. Other comments are removed.

**Stored programs:** write procedures, functions, triggers and events with ordinary `;` separators. The `DELIMITER` command belongs to the `mysql` command-line client and isn't SQL, so it is an error in a migration file. If the body is a single `IF`, `WHILE`, `LOOP`, `REPEAT` or `FOR` statement, wrap it in `BEGIN ... END`, otherwise its first `;` ends the statement:

```sql
CREATE TRIGGER users_default_name BEFORE INSERT ON users FOR EACH ROW
BEGIN
  IF NEW.name IS NULL THEN SET NEW.name = 'unknown'; END IF;
END;
```

### SQLite

**Quoted names:** quote names with double quotes, such as `"end date"`, not SQLite's square brackets. Brackets are read as punctuation, so the name inside them is read as SQL: repeated spaces in it are collapsed into one, and a word such as `end`, or a `;` or `--`, can split the statement in the wrong place.

**Rebuilding a table:** SQLite's `ALTER TABLE` can only rename a table, and rename, add or drop a column. Other changes, such as changing a column's type, `NOT NULL` or constraints, need the table rebuilt: create a new table, copy the rows into it, drop the old table and rename the new one, as described under "Making Other Kinds Of Table Schema Changes" in the SQLite `ALTER TABLE` documentation.

Turn foreign keys off for the rebuild. Otherwise dropping the old table deletes its rows first, which runs any `ON DELETE CASCADE` actions in other tables. `PRAGMA foreign_keys` has no effect inside a transaction, so mark the migration `notransaction` and start and commit the transaction yourself:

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

- Dropping the old table also drops its indexes and triggers, so create them again after the rename, and check any views which use the table.
- `PRAGMA foreign_key_check` reports problems as rows, which migrasql does not read. Run it yourself after the migration, for example in the `sqlite3` shell or a test.
- migrasql records the migration in its history table after your `COMMIT`, outside your transaction. If the process stops between the two, the rebuild is applied but not recorded.
- If a statement fails, migrasql closes the connection the migration ran on rather than returning it to the `*sql.DB` pool, so your open transaction is rolled back and the `PRAGMA` setting doesn't carry over to later queries. It also closes the connection at the end of a run which succeeded. For an in-memory database, closing the connection also discards the database, so set `Migrator.ReuseConnection` to keep it after a successful run.

## Development

The repository has three Go modules:

| Module | Contents |
|---|---|
| `.` | The library and packages `cli` and `pgcheck`. No dependencies. |
| `cmd/migrasql` | The ready-made tool, with pgx. |
| `tests` | Mocked and real-database tests, with their test-only dependencies. |

```sh
go test ./...                    # library, parser, cli and pgcheck
(cd tests && go test ./...)      # mocked tests, plus SQLite and CLI tests against real databases

# Real PostgreSQL and MySQL tests run when these are set:
export MIGRASQL_TEST_POSTGRES_URL='postgres://postgres@127.0.0.1:5432/postgres?sslmode=disable'
export MIGRASQL_TEST_MYSQL_DSN='root:secret@tcp(127.0.0.1:3306)/'
```

With [Task](https://taskfile.dev) installed:
- `task` checks formatting, vets and tests every module.
- `task fuzz` fuzzes the SQL parser.

## License

Apache 2.0, see [LICENSE](LICENSE).
