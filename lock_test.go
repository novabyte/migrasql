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
	"reflect"
	"strings"
	"testing"
)

func TestLockForVersion(t *testing.T) {
	cases := []struct {
		version string
		want    LockFunc
	}{
		{"PostgreSQL 17.2 on x86_64-pc-linux-gnu, compiled by gcc (GCC) 12.2.0, 64-bit", PostgresLock},
		{"PostgreSQL 11.2-YB-2.20.1.0-b0 on x86_64-pc-linux-gnu", PostgresLock},
		{"8.4.3", MySQLLock},
		{"5.7.44-log", MySQLLock},
		{"11.4.2-MariaDB-ubu2404", MySQLLock},
		{"8.0.11-TiDB-v7.5.1", MySQLLock},
		{"CockroachDB CCL v24.1.0 (x86_64-pc-linux-gnu, built 2024/05/15 21:28:29, go1.22.2)", nil},
		{"Microsoft SQL Server 2022", nil},
		{"PostgreSQLish", nil},
		{"", nil},
	}
	for _, tt := range cases {
		got := lockForVersion(tt.version)
		if reflect.ValueOf(got).Pointer() != reflect.ValueOf(tt.want).Pointer() {
			t.Errorf("lockForVersion(%q) = %p, want %p", tt.version, got, tt.want)
		}
	}
}

func TestLockKeys(t *testing.T) {
	if lockID("migrasql_migrations") == lockID("app.migrasql_migrations") {
		t.Error("lockID() is the same for different keys")
	}
	if got, want := lockName("app.migrasql_migrations"), "migrasql_"; !strings.HasPrefix(got, want) || len(got) != len(want)+16 {
		t.Errorf("lockName() = %q, want %q and 16 hex digits", got, want)
	}
	name := lockName("a.very.long.schema.and.table.name.which.goes.past.sixty.four.characters")
	if len(name) > 64 {
		t.Errorf("lockName() = %q is %d characters, want at most 64", name, len(name))
	}
}
