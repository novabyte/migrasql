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
	"strings"
	"testing"
)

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
