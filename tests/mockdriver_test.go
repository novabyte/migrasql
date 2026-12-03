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

package tests

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/pashagolub/pgxmock/v4"
)

// mockConnector serves a single pgxmock connection to database/sql, so the
// Migrator can be tested through a *sql.DB. It hands out the connection once,
// which makes a test fail if the Migrator opens a second connection, for
// example after a discarded one.
type mockConnector struct {
	mock pgxmock.PgxConnIface
	once sync.Once
}

var (
	_ driver.Connector = (*mockConnector)(nil)

	_ driver.Conn              = (*mockConn)(nil)
	_ driver.ConnBeginTx       = (*mockConn)(nil)
	_ driver.ExecerContext     = (*mockConn)(nil)
	_ driver.QueryerContext    = (*mockConn)(nil)
	_ driver.NamedValueChecker = (*mockConn)(nil)
	_ driver.Tx                = mockTx{}
	_ driver.Rows              = (*mockRows)(nil)
)

func (c *mockConnector) Connect(context.Context) (driver.Conn, error) {
	var conn driver.Conn
	c.once.Do(func() { conn = &mockConn{mock: c.mock} })
	if conn == nil {
		return nil, errors.New("mockdriver: only one connection is available")
	}
	return conn, nil
}

func (c *mockConnector) Driver() driver.Driver {
	return mockDriver{}
}

type mockDriver struct{}

func (mockDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("mockdriver: open with sql.OpenDB")
}

// mockConn passes database/sql calls on to pgxmock in the same way as the pgx
// stdlib driver passes them on to a *pgx.Conn.
type mockConn struct {
	mock pgxmock.PgxConnIface
}

func (c *mockConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("mockdriver: prepared statements are not supported")
}

func (c *mockConn) Close() error {
	return c.mock.Close(context.Background())
}

func (c *mockConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *mockConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	var pgxOpts pgx.TxOptions
	switch sql.IsolationLevel(opts.Isolation) {
	case sql.LevelDefault:
	case sql.LevelReadUncommitted:
		pgxOpts.IsoLevel = pgx.ReadUncommitted
	case sql.LevelReadCommitted:
		pgxOpts.IsoLevel = pgx.ReadCommitted
	case sql.LevelRepeatableRead, sql.LevelSnapshot:
		pgxOpts.IsoLevel = pgx.RepeatableRead
	case sql.LevelSerializable:
		pgxOpts.IsoLevel = pgx.Serializable
	default:
		return nil, fmt.Errorf("mockdriver: unsupported isolation: %v", opts.Isolation)
	}
	if opts.ReadOnly {
		pgxOpts.AccessMode = pgx.ReadOnly
	}

	tx, err := c.mock.BeginTx(ctx, pgxOpts)
	if err != nil {
		return nil, err
	}
	return mockTx{ctx: ctx, tx: tx}, nil
}

// CheckNamedValue accepts every argument unchanged, as the pgx stdlib driver
// does, so expectations see the same Go values the Migrator passed.
func (c *mockConn) CheckNamedValue(*driver.NamedValue) error {
	return nil
}

func (c *mockConn) ExecContext(ctx context.Context, query string, named []driver.NamedValue) (driver.Result, error) {
	tag, err := c.mock.Exec(ctx, query, args(named)...)
	if err != nil {
		return nil, err
	}
	return driver.RowsAffected(tag.RowsAffected()), nil
}

func (c *mockConn) QueryContext(ctx context.Context, query string, named []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.mock.Query(ctx, query, args(named)...)
	if err != nil {
		return nil, err
	}
	return &mockRows{rows: rows}, nil
}

func args(named []driver.NamedValue) []any {
	out := make([]any, len(named))
	for i, value := range named {
		out[i] = value.Value
	}
	return out
}

type mockTx struct {
	ctx context.Context
	tx  pgx.Tx
}

func (t mockTx) Commit() error   { return t.tx.Commit(t.ctx) }
func (t mockTx) Rollback() error { return t.tx.Rollback(t.ctx) }

type mockRows struct {
	rows pgx.Rows
}

func (r *mockRows) Columns() []string {
	fields := r.rows.FieldDescriptions()
	names := make([]string, len(fields))
	for i, field := range fields {
		names[i] = field.Name
	}
	return names
}

func (r *mockRows) Close() error {
	r.rows.Close()
	return r.rows.Err()
}

func (r *mockRows) Next(dest []driver.Value) error {
	if !r.rows.Next() {
		if err := r.rows.Err(); err != nil {
			return err
		}
		return io.EOF
	}
	values, err := r.rows.Values()
	if err != nil {
		return err
	}
	if len(values) != len(dest) {
		return fmt.Errorf("mockdriver: row has %d values, want %d", len(values), len(dest))
	}
	for i, value := range values {
		dest[i] = value
	}
	return nil
}
