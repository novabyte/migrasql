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

package migrasql

import (
	"context"
	"database/sql"
	"fmt"
	"hash/fnv"
)

// LockFunc waits until it holds a lock for a history table, which stops other
// Migrators using the same table from running at the same time, and returns a
// function which releases it. The lock must belong to the session of conn, so
// that it is released if the connection is closed. The schema is empty when
// Migrator.Schema is empty.
type LockFunc func(ctx context.Context, conn *sql.Conn, schema, table string) (unlock func(context.Context) error, err error)

var (
	_ LockFunc = PostgresLock
	_ LockFunc = MySQLLock
)

// PostgresLock is a LockFunc for PostgreSQL and compatible databases. It takes
// a session-level advisory lock keyed by the schema and table, which covers
// one database.
//
// A session-level lock needs one server session for the whole call, so do
// not connect through a pooler in transaction mode, such as PgBouncer with
// pool_mode=transaction. CockroachDB accepts the advisory lock functions but
// does not lock, so PostgresLock gives no protection there.
func PostgresLock(ctx context.Context, conn *sql.Conn, schema, table string) (func(context.Context) error, error) {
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

// MySQLLock is a LockFunc for MySQL and MariaDB. It locks with GET_LOCK, using
// a name made from the database and table because lock names cover the whole
// server. With no schema it uses the current database.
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
