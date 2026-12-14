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
	"testing"
	"testing/fstest"

	"github.com/novabyte/migrasql"
)

func TestValidateWarnings(t *testing.T) {
	files := fstest.MapFS{
		"001_reindex.sql": {Data: []byte("-- +migrate Up\nREINDEX TABLE t;\nREINDEX SCHEMA app;\n")},
		"002_detach.sql":  {Data: []byte("-- +migrate Up notransaction\nALTER TABLE m DETACH PARTITION m_2020 CONCURRENTLY;\n-- +migrate Down\nALTER TABLE m DETACH PARTITION m_2021 CONCURRENTLY;\n")},
		"003_clean.sql":   {Data: []byte("-- +migrate Up\nCREATE TABLE t (a int);\n")},
	}
	got := run(t, Options{Source: &migrasql.FSMigrationSource{FileSystem: files}}, nil, "validate")
	if got.code != ExitOK {
		t.Fatalf("validate = %d, stderr %q", got.code, got.stderr)
	}
	wantStderr := `warning: 001_reindex.sql up statement 2 on line 3: REINDEX SCHEMA cannot run inside a transaction block on PostgreSQL, add notransaction to the "+migrate Up" directive: REINDEX SCHEMA app
warning: 002_detach.sql down statement 1 on line 4: ALTER TABLE ... DETACH PARTITION ... CONCURRENTLY cannot run inside a transaction block on PostgreSQL, add notransaction to the "+migrate Down" directive: ALTER TABLE m DETACH PARTITION m_2021 CONCURRENTLY
`
	if got.stderr != wantStderr {
		t.Errorf("stderr =\n%s\nwant\n%s", got.stderr, wantStderr)
	}
	if want := "3 migrations are valid, with 2 warnings\n"; got.stdout != want {
		t.Errorf("stdout = %q, want %q", got.stdout, want)
	}
}
