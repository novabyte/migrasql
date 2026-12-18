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

package cli

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/novabyte/migrasql"
)

func TestValidate(t *testing.T) {
	files := fstest.MapFS{
		"001_reindex.sql": {Data: []byte("-- +migrate Up\nREINDEX TABLE t;\nREINDEX SCHEMA app;\n")},
		"002_detach.sql":  {Data: []byte("-- +migrate Up notransaction\nALTER TABLE m DETACH PARTITION m_2020 CONCURRENTLY;\n-- +migrate Down\nALTER TABLE m DETACH PARTITION m_2021 CONCURRENTLY;\n")},
		"003_clean.sql":   {Data: []byte("-- +migrate Up\nCREATE TABLE t (a int);\n")},
	}
	source := &migrasql.FSMigrationSource{FileSystem: files}
	const postgresWarnings = `warning: 001_reindex.sql up statement 2 on line 3: REINDEX SCHEMA cannot run inside a transaction block on PostgreSQL, add notransaction to the "+migrate Up" directive: REINDEX SCHEMA app
warning: 002_detach.sql down statement 1 on line 4: ALTER TABLE ... DETACH PARTITION ... CONCURRENTLY cannot run inside a transaction block on PostgreSQL, add notransaction to the "+migrate Down" directive: ALTER TABLE m DETACH PARTITION m_2021 CONCURRENTLY
`

	cases := []struct {
		name     string
		env      map[string]string
		args     []string
		warnings bool
	}{
		{name: "no database url checks postgres", warnings: true},
		{name: "postgres url", env: map[string]string{"DATABASE_URL": "postgres://h/db"}, warnings: true},
		{name: "mysql url skips postgres checks", env: map[string]string{"DATABASE_URL": "mysql://h/db"}},
		{name: "sqlite driver skips postgres checks", args: []string{"-driver", "sqlite"}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			wantStdout, wantStderr := "3 migrations are valid\n", ""
			if tt.warnings {
				wantStdout, wantStderr = "3 migrations are valid, with 2 warnings\n", postgresWarnings
			}
			got := run(t, Options{Migrator: &migrasql.Migrator{Source: source}}, tt.env, append(tt.args, "validate")...)
			if got.code != ExitOK || got.stdout != wantStdout || got.stderr != wantStderr {
				t.Errorf("validate = %d, stdout %q, stderr\n%s\nwant stdout %q, stderr\n%s", got.code, got.stdout, got.stderr, wantStdout, wantStderr)
			}
		})
	}

	broken := &migrasql.FSMigrationSource{FileSystem: fstest.MapFS{"001_x.sql": {Data: []byte("CREATE TABLE t (id int);")}}}
	got := run(t, Options{Migrator: &migrasql.Migrator{Source: broken}}, nil, "validate")
	if got.code != ExitError || !strings.Contains(got.stderr, "001_x.sql") {
		t.Errorf("validate of an invalid migration = %d %q, want an error naming it", got.code, got.stderr)
	}

	// One warning, counted in the singular, whose SQL is cut before the
	// two-byte character which spans the 60-byte limit.
	single := &migrasql.FSMigrationSource{FileSystem: fstest.MapFS{"001_x.sql": {Data: []byte("-- +migrate Up\nCREATE INDEX CONCURRENTLY i ON t (a) WHERE b = 'xééééééééé';\n")}}}
	got = run(t, Options{Migrator: &migrasql.Migrator{Source: single}}, nil, "validate")
	wantStderr := `warning: 001_x.sql up statement 1 on line 2: CREATE INDEX CONCURRENTLY cannot run inside a transaction block on PostgreSQL, add notransaction to the "+migrate Up" directive: CREATE INDEX CONCURRENTLY i ON t (a) WHERE b = 'xééééé...` + "\n"
	if got.code != ExitOK || got.stdout != "1 migration is valid, with 1 warning\n" || got.stderr != wantStderr {
		t.Errorf("validate = %d, stdout %q, stderr %q, want stdout %q, stderr %q", got.code, got.stdout, got.stderr, "1 migration is valid, with 1 warning\n", wantStderr)
	}
}
