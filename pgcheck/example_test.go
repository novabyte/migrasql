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

package pgcheck_test

import (
	"context"
	"fmt"
	"log"
	"testing/fstest"

	"github.com/novabyte/migrasql"
	"github.com/novabyte/migrasql/pgcheck"
)

// Check finds statements which PostgreSQL won't run in a transaction, so a
// test can report them before a migration reaches a database.
func ExampleCheck() {
	files := fstest.MapFS{
		"001_users.sql":       {Data: []byte("-- +migrate Up\nCREATE TABLE users (id bigint PRIMARY KEY, email text);\n")},
		"002_users_email.sql": {Data: []byte("-- +migrate Up\nCREATE INDEX CONCURRENTLY users_email ON users (email);\n\n-- +migrate Down notransaction\nDROP INDEX CONCURRENTLY users_email;\n")},
	}
	source := &migrasql.FSMigrationSource{FileSystem: files}
	migrations, err := source.Load(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	for _, warning := range pgcheck.Check(migrations) {
		fmt.Println(warning)
	}
	// Output:
	// 002_users_email.sql up statement 1 on line 2: CREATE INDEX CONCURRENTLY cannot run inside a transaction block on PostgreSQL, add notransaction to the "+migrate Up" directive
}
