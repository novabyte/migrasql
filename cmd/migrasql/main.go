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

// Command migrasql applies SQL schema migrations to a PostgreSQL database.
//
// Add it to a module as a tool and run it with the go command:
//
//	go get -tool github.com/novabyte/migrasql/cmd/migrasql@latest
//	DATABASE_URL=postgres://user:pass@localhost/app go tool migrasql up
//
// Run "go tool migrasql help" for the commands and flags. It includes the
// pgx driver only; for other databases see package
// github.com/novabyte/migrasql/cli.
package main

import (
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/novabyte/migrasql/cli"
)

func main() {
	cli.Main(cli.Options{})
}
