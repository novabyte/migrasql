// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package migrasql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
)

// LockFunc waits until it holds the lock for a history table, then returns a
// function which releases it. The lock keeps other Migrators which use the
// same table from running at the same time. It should belong to the session
// of conn, so that closing the connection releases it. A lock held on another
// connection, as in the CockroachDB example, is released only by unlock or by
// closing that connection. A LockFunc may also prepare conn for the call, such
// as by changing a session setting which unlock restores. schema is empty
// when Migrator.Schema is empty. unlock must not be nil when err is nil.
//
// The Migrator calls unlock when the call ends, with a context which is not
// canceled with the call's but times out after 30 seconds. If locking or
// unlocking fails, the Migrator closes the connection.
type LockFunc func(ctx context.Context, conn *sql.Conn, schema, table string) (unlock func(context.Context) error, err error)

var (
	_ LockFunc = PostgresLock
	_ LockFunc = MySQLLock
	_ LockFunc = AutoLock
)

// PostgresLock is a LockFunc for PostgreSQL and compatible databases. It
// takes a session-level advisory lock, keyed by the schema and table, which
// covers one database. With no schema it uses current_schema(), where the
// history table is created, so a Migrator which leaves Schema empty and one
// which names that schema wait for each other. It waits for the lock as long
// as ctx allows.
//
// The lock needs one server session for the whole call, so don't connect
// through a pooler in transaction mode, such as PgBouncer with
// pool_mode=transaction. CockroachDB has no pg_advisory_lock, so PostgresLock
// fails there.
func PostgresLock(ctx context.Context, conn *sql.Conn, schema, table string) (func(context.Context) error, error) {
	if schema == "" {
		// NULL when no schema in the search_path exists.
		var current sql.NullString
		if err := conn.QueryRowContext(ctx, "SELECT current_schema()").Scan(&current); err != nil {
			return nil, err
		}
		schema = current.String
	}
	id := lockID(schema + "." + table)
	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", id); err != nil {
		return nil, err
	}
	return func(ctx context.Context) error {
		var released bool
		if err := conn.QueryRowContext(ctx, "SELECT pg_advisory_unlock($1)", id).Scan(&released); err != nil {
			return err
		}
		if !released {
			return fmt.Errorf("advisory lock %d was not held", id)
		}
		return nil
	}, nil
}

// mysqlLockTimeout is the longest GET_LOCK waits, in seconds. MySQL treats a
// negative timeout as no limit but MariaDB rejects it, so use one year, which
// is also the largest lock_wait_timeout. The context still ends the wait.
const mysqlLockTimeout = 365 * 24 * 60 * 60

// MySQLLock is a LockFunc for MySQL and MariaDB. It locks with GET_LOCK,
// using a name made from the database and table, because lock names are
// shared by the whole server. With no schema it uses the current database.
// It waits for the lock as long as ctx allows.
func MySQLLock(ctx context.Context, conn *sql.Conn, schema, table string) (func(context.Context) error, error) {
	if schema == "" {
		var database sql.NullString
		if err := conn.QueryRowContext(ctx, "SELECT DATABASE()").Scan(&database); err != nil {
			return nil, err
		}
		schema = database.String
	}
	name := lockName(schema + "." + table)
	var result sql.NullInt64
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, ?)", name, mysqlLockTimeout).Scan(&result); err != nil {
		return nil, err
	}
	if !result.Valid || result.Int64 != 1 {
		return nil, fmt.Errorf("GET_LOCK(%q) did not acquire the lock", name)
	}
	return func(ctx context.Context) error {
		var result sql.NullInt64
		if err := conn.QueryRowContext(ctx, "SELECT RELEASE_LOCK(?)", name).Scan(&result); err != nil {
			return err
		}
		if !result.Valid || result.Int64 != 1 {
			return fmt.Errorf("RELEASE_LOCK(%q) did not release the lock", name)
		}
		return nil
	}, nil
}

// AutoLock is a LockFunc which asks the database what it is, then locks like
// PostgresLock when version() reports PostgreSQL, like MySQLLock on MySQL and
// MariaDB, and not at all on SQLite, which has no lock that outlasts a
// transaction. It suits a program which takes its database from its
// configuration, and so can't know which one it has. Any other database is an
// error, so choose a lock yourself for it. That includes CockroachDB, which
// has no lock that lasts for a session. Asking costs one more query on each
// call, or two on SQLite.
func AutoLock(ctx context.Context, conn *sql.Conn, schema, table string) (func(context.Context) error, error) {
	lock, err := detectLock(ctx, conn)
	if err != nil {
		return nil, err
	}
	return lock(ctx, conn, schema, table)
}

// detectLock chooses the LockFunc for the database of conn. PostgreSQL and
// MySQL both have version(), and SQLite has sqlite_version() instead. A failed
// query outside a transaction leaves the connection usable on all of them.
func detectLock(ctx context.Context, conn *sql.Conn) (LockFunc, error) {
	var version string
	err := conn.QueryRowContext(ctx, "SELECT version()").Scan(&version)
	if err == nil {
		if lock := lockForVersion(version); lock != nil {
			return lock, nil
		}
		if strings.HasPrefix(version, "CockroachDB ") {
			return nil, errors.New("cannot lock CockroachDB, it has no lock which lasts for a session; use no lock and one migrator at a time, or a LockFunc of your own")
		}
		return nil, fmt.Errorf("cannot choose a lock for this database, version() is %q; use PostgresLock or MySQLLock, or no lock and one migrator at a time", version)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if sqliteErr := conn.QueryRowContext(ctx, "SELECT sqlite_version()").Scan(&version); sqliteErr != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("cannot tell which database this is to choose a lock; use PostgresLock or MySQLLock, or no lock and one migrator at a time: %w", errors.Join(err, sqliteErr))
	}
	return noLock, nil
}

// lockForVersion returns the LockFunc for a database whose version() is
// version, or nil if it is not known. PostgreSQL and its derivatives, such as
// YugabyteDB, start with "PostgreSQL". MySQL and its derivatives, such as
// MariaDB and Percona, start with the version number. CockroachDB starts with
// "CockroachDB" and is not known, because it has no lock which lasts for a
// session.
func lockForVersion(version string) LockFunc {
	switch {
	case strings.HasPrefix(version, "PostgreSQL "):
		return PostgresLock
	case version != "" && '0' <= version[0] && version[0] <= '9':
		return MySQLLock
	default:
		return nil
	}
}

// noLock is the LockFunc for a database without a lock which lasts longer
// than a transaction.
func noLock(context.Context, *sql.Conn, string, string) (func(context.Context) error, error) {
	return func(context.Context) error { return nil }, nil
}

// lockID turns a lock key into a number for Postgres advisory locks.
func lockID(key string) int64 {
	h := fnv.New64a()
	h.Write([]byte("migrasql:" + key))
	return int64(h.Sum64())
}

// lockName turns a lock key into a name which fits the 64-character limit of
// MySQL lock names.
func lockName(key string) string {
	return fmt.Sprintf("migrasql_%016x", uint64(lockID(key)))
}
