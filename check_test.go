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
	"slices"
	"testing"
)

func TestPostgresNoTransactionCommand(t *testing.T) {
	cases := []struct {
		name      string
		statement string
		want      string
	}{
		{name: "create index concurrently", statement: "CREATE INDEX CONCURRENTLY i ON t (a)", want: "CREATE INDEX CONCURRENTLY"},
		{name: "create unique index concurrently lowercase", statement: "create unique index concurrently if not exists i on t (a)", want: "CREATE INDEX CONCURRENTLY"},
		{name: "create index", statement: "CREATE INDEX i ON t (a)"},
		{name: "create index named concurrently", statement: `CREATE INDEX "concurrently" ON t (a)`},
		{name: "drop index concurrently", statement: "DROP INDEX CONCURRENTLY IF EXISTS i", want: "DROP INDEX CONCURRENTLY"},
		{name: "drop index", statement: "DROP INDEX i"},
		{name: "create database", statement: "CREATE DATABASE app", want: "CREATE DATABASE"},
		{name: "drop database", statement: "DROP DATABASE IF EXISTS app", want: "DROP DATABASE"},
		{name: "create tablespace", statement: "CREATE TABLESPACE fast LOCATION '/ssd'", want: "CREATE TABLESPACE"},
		{name: "drop tablespace", statement: "DROP TABLESPACE fast", want: "DROP TABLESPACE"},
		{name: "create subscription", statement: "CREATE SUBSCRIPTION s CONNECTION 'host=a' PUBLICATION p", want: "CREATE SUBSCRIPTION"},
		{name: "create subscription with a slot", statement: "CREATE SUBSCRIPTION s CONNECTION 'host=a' PUBLICATION p WITH (create_slot = true)", want: "CREATE SUBSCRIPTION"},
		{name: "create subscription without a slot", statement: "CREATE SUBSCRIPTION s CONNECTION 'host=a' PUBLICATION p WITH (create_slot = false, enabled = false)"},
		{name: "create subscription without connecting", statement: "CREATE SUBSCRIPTION s CONNECTION 'host=a' PUBLICATION p WITH (connect = 'off')"},
		{name: "drop subscription", statement: "DROP SUBSCRIPTION s", want: "DROP SUBSCRIPTION"},
		{name: "alter system", statement: "ALTER SYSTEM SET work_mem = '64MB'", want: "ALTER SYSTEM"},
		{name: "alter database set tablespace", statement: "ALTER DATABASE app SET TABLESPACE fast", want: "ALTER DATABASE ... SET TABLESPACE"},
		{name: "alter quoted database set tablespace", statement: `ALTER DATABASE "my app" SET TABLESPACE fast`, want: "ALTER DATABASE ... SET TABLESPACE"},
		{name: "alter database set parameter", statement: "ALTER DATABASE app SET search_path TO app"},
		{name: "alter database set default tablespace", statement: "ALTER DATABASE app SET default_tablespace = fast"},
		{name: "detach partition concurrently", statement: "ALTER TABLE measurements DETACH PARTITION measurements_2020 CONCURRENTLY", want: "ALTER TABLE ... DETACH PARTITION ... CONCURRENTLY"},
		{name: "detach qualified partition concurrently", statement: "ALTER TABLE IF EXISTS app.m DETACH PARTITION app.m_2020 CONCURRENTLY", want: "ALTER TABLE ... DETACH PARTITION ... CONCURRENTLY"},
		{name: "detach partition", statement: "ALTER TABLE m DETACH PARTITION m_2020"},
		{name: "detach partition finalize", statement: "ALTER TABLE m DETACH PARTITION m_2020 FINALIZE"},
		{name: "detach partition named concurrently", statement: "ALTER TABLE m DETACH PARTITION concurrently"},
		{name: "detach at the end", statement: "ALTER TABLE m DETACH PARTITION"},
		{name: "alter table", statement: "ALTER TABLE t ADD COLUMN concurrently int"},
		{name: "reindex concurrently", statement: "REINDEX TABLE CONCURRENTLY t", want: "REINDEX CONCURRENTLY"},
		{name: "reindex concurrently option", statement: "REINDEX (CONCURRENTLY, VERBOSE) INDEX i", want: "REINDEX CONCURRENTLY"},
		{name: "reindex concurrently option off", statement: "REINDEX (CONCURRENTLY false) INDEX i"},
		{name: "reindex schema", statement: "REINDEX SCHEMA app", want: "REINDEX SCHEMA"},
		{name: "reindex database", statement: "REINDEX (VERBOSE) DATABASE app", want: "REINDEX DATABASE"},
		{name: "reindex system", statement: "reindex system", want: "REINDEX SYSTEM"},
		{name: "reindex table", statement: "REINDEX TABLE t"},
		{name: "vacuum", statement: "VACUUM", want: "VACUUM"},
		{name: "vacuum with options", statement: "VACUUM (ANALYZE, VERBOSE) t", want: "VACUUM"},
		{name: "analyze", statement: "ANALYZE t"},
		{name: "cluster", statement: "CLUSTER", want: "CLUSTER without a table name"},
		{name: "cluster verbose", statement: "CLUSTER VERBOSE", want: "CLUSTER without a table name"},
		{name: "cluster verbose option", statement: "CLUSTER (VERBOSE)", want: "CLUSTER without a table name"},
		{name: "cluster table", statement: "CLUSTER t USING i"},
		{name: "cluster verbose table", statement: "CLUSTER (VERBOSE) t"},
		{name: "alter type add value", statement: "ALTER TYPE mood ADD VALUE 'meh'"},
		{name: "comment and hint before the statement", statement: "/* x */ /*+ hint */ VACUUM", want: "VACUUM"},
		{name: "function body", statement: "CREATE FUNCTION f() RETURNS void LANGUAGE sql BEGIN ATOMIC SELECT 1; END"},
		{name: "do block", statement: "DO $$ BEGIN EXECUTE 'VACUUM'; END $$"},
		{name: "string mentioning it", statement: "SELECT 'VACUUM'"},
		{name: "empty", statement: ""},
		{name: "unclosed string after the command", statement: "VACUUM 'x", want: "VACUUM"},
		{name: "unclosed string before the command", statement: "'x VACUUM"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if got := postgresNoTransactionCommand(tt.statement); got != tt.want {
				t.Errorf("postgresNoTransactionCommand(%q) = %q, want %q", tt.statement, got, tt.want)
			}
		})
	}
}

func TestCheckPostgres(t *testing.T) {
	fromFile, err := parseMigration("001_index.sql", "-- +migrate Up\nCREATE TABLE t (a int);\n\nCREATE INDEX CONCURRENTLY i ON t (a);\n-- +migrate Down\nDROP INDEX CONCURRENTLY i;\nDROP TABLE t;\n")
	if err != nil {
		t.Fatal(err)
	}
	notransaction, err := parseMigration("002_index.sql", "-- +migrate Up notransaction\nCREATE INDEX CONCURRENTLY j ON t (a);\n-- +migrate Down\nDROP INDEX CONCURRENTLY j;\n")
	if err != nil {
		t.Fatal(err)
	}
	migrations := []*Migration{
		fromFile,
		notransaction,
		nil,
		{ID: "003_vacuum.sql", UpStatements: []string{"SELECT 1", "vacuum analyze t"}},
		{ID: "004_clean.sql", UpStatements: []string{"CREATE TABLE u (a int)"}, DownStatements: []string{"DROP TABLE u"}},
	}

	want := []Warning{
		{ID: "001_index.sql", Direction: Up, Statement: 2, Line: 4, SQL: "CREATE INDEX CONCURRENTLY i ON t (a)", Message: `CREATE INDEX CONCURRENTLY cannot run inside a transaction block on PostgreSQL, add notransaction to the "+migrate Up" directive`},
		{ID: "001_index.sql", Direction: Down, Statement: 1, Line: 6, SQL: "DROP INDEX CONCURRENTLY i", Message: `DROP INDEX CONCURRENTLY cannot run inside a transaction block on PostgreSQL, add notransaction to the "+migrate Down" directive`},
		{ID: "002_index.sql", Direction: Down, Statement: 1, Line: 4, SQL: "DROP INDEX CONCURRENTLY j", Message: `DROP INDEX CONCURRENTLY cannot run inside a transaction block on PostgreSQL, add notransaction to the "+migrate Down" directive`},
		{ID: "003_vacuum.sql", Direction: Up, Statement: 2, SQL: "vacuum analyze t", Message: `VACUUM cannot run inside a transaction block on PostgreSQL, add notransaction to the "+migrate Up" directive`},
	}
	got := CheckPostgres(migrations)
	if !slices.Equal(got, want) {
		t.Errorf("CheckPostgres() =\n%q\nwant\n%q", got, want)
	}

	if CheckPostgres(nil) != nil {
		t.Error("CheckPostgres(nil) is not nil")
	}
}

func TestWarningString(t *testing.T) {
	cases := []struct {
		warning Warning
		want    string
	}{
		{
			warning: Warning{ID: "001_a.sql", Direction: Down, Statement: 2, Line: 7, Message: "bad"},
			want:    "001_a.sql down statement 2 on line 7: bad",
		}, {
			warning: Warning{ID: "001_a.sql", Direction: Up, Statement: 1, Message: "bad"},
			want:    "001_a.sql up statement 1: bad",
		},
	}
	for _, tt := range cases {
		if got := tt.warning.String(); got != tt.want {
			t.Errorf("String() = %q, want %q", got, tt.want)
		}
	}
}
