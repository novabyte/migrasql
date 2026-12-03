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
	"embed"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/novabyte/migrasql/internal/parse"
)

// MigrationDirection indicates the direction of a migration.
type MigrationDirection int

const (
	// Up means apply the migration to move the schema forwards.
	Up MigrationDirection = iota
	// Down means rollback the migration to move the schema backwards.
	Down
)

// String returns the MigrationDirection as readable text.
func (d MigrationDirection) String() string {
	switch d {
	case Up:
		return "up"
	case Down:
		return "down"
	default:
		panic("unreachable")
	}
}

// Migration represents a database migration.
type Migration struct {
	// ID is the migration identifier like a timestamp or filename.
	ID string
	// UpStatements are SQL statements to apply the migration.
	UpStatements []string
	// DownStatements are SQL statements to roll back the migration.
	DownStatements []string
	// NoTransactionDown, if true, runs DownStatements outside a DB transaction.
	NoTransactionDown bool
	// NoTransactionUp, if true, runs UpStatements outside a DB transaction.
	NoTransactionUp bool
}

// MigrationSource provides migrations.
type MigrationSource interface {
	// GetMigrations returns all available migrations in sorted order.
	GetMigrations() ([]*Migration, error)
}

var _ MigrationSource = (*EmbedMigrationSource)(nil)

// EmbedMigrationSource reads migrations embedded in an embed.FS.
type EmbedMigrationSource struct {
	// FileSystem is the embedded filesystem containing migration files.
	FileSystem embed.FS
	// RootDir is the directory inside FileSystem where migrations live.
	RootDir string
}

// GetMigrations reads SQL files from the embedded filesystem RootDir and
// returns them as a sorted slice of migrations in ASC by filename.
func (m *EmbedMigrationSource) GetMigrations() ([]*Migration, error) {
	migrations := make([]*Migration, 0)
	dir, err := m.FileSystem.ReadDir(m.RootDir)
	if err != nil {
		return nil, err
	}
	for _, file := range dir {
		if !strings.HasSuffix(file.Name(), ".sql") {
			continue
		}

		readFile, err := m.FileSystem.ReadFile(path.Join(m.RootDir, file.Name()))
		if err != nil {
			return nil, err
		}

		migration, err := parseMigration(file.Name(), string(readFile))
		if err != nil {
			return nil, err
		}
		migrations = append(migrations, migration)
	}

	sort.Slice(migrations, func(i, j int) bool {
		return migrations[i].ID < migrations[j].ID
	})
	return migrations, nil
}

// parseMigration builds a migration from SQL source text. Statements are
// grouped by the "+migrate Up" and "+migrate Down" directives which precede
// them, in either order. The Up directive is required, the Down directive is
// optional, and each may appear at most once. A section may be empty. SQL
// before the first directive is an error, as is a directive inside a statement,
// which happens when the previous statement is missing its ';'.
func parseMigration(id, input string) (*Migration, error) {
	statements, err := parse.Parse(input)
	if err != nil {
		return nil, fmt.Errorf("migrasql: %s: %w", id, err)
	}

	migration := &Migration{ID: id}
	var current *[]string
	directiveLines := make(map[string]int, 2)
	for _, statement := range statements {
		for _, comment := range statement.Comments {
			directive, _, notransaction, skipped, err := parse.ParseDirective(comment.Val)
			if err != nil {
				return nil, fmt.Errorf("migrasql: %s: %w on line %d", id, err, comment.Line)
			}
			if skipped {
				continue
			}
			if line, ok := directiveLines[directive]; ok {
				return nil, fmt.Errorf("migrasql: %s: duplicate %q directive on line %d, first seen on line %d", id, directive, comment.Line, line)
			}
			directiveLines[directive] = comment.Line
			switch directive {
			case "Up":
				migration.NoTransactionUp = notransaction
				current = &migration.UpStatements
			case "Down":
				migration.NoTransactionDown = notransaction
				current = &migration.DownStatements
			}
		}

		if len(statement.Tokens) == 0 {
			continue
		}
		for _, token := range statement.Tokens {
			if token.Type != parse.Comment {
				continue
			}
			if _, _, _, skipped, _ := parse.ParseDirective(token.Val); !skipped {
				return nil, fmt.Errorf("migrasql: %s: directive inside a statement on line %d, is the previous statement missing a ';'?", id, token.Line)
			}
		}
		if current == nil {
			return nil, fmt.Errorf("migrasql: %s: statement on line %d is before any \"+migrate Up\" or \"+migrate Down\" directive", id, statement.Tokens[0].Line)
		}
		*current = append(*current, statement.Body())
	}

	if _, ok := directiveLines["Up"]; !ok {
		return nil, fmt.Errorf("migrasql: %s: missing \"+migrate Up\" directive", id)
	}
	return migration, nil
}

var _ MigrationSource = (*MemoryMigrationSource)(nil)

// MemoryMigrationSource holds migrations in memory.
type MemoryMigrationSource struct {
	// Migrations is the set of migrations provided by this source.
	Migrations []*Migration
}

// GetMigrations returns a sorted copy of the stored migrations in ASC by ID.
func (m *MemoryMigrationSource) GetMigrations() ([]*Migration, error) {
	migrations := make([]*Migration, len(m.Migrations))
	copy(migrations, m.Migrations)

	sort.Slice(migrations, func(i, j int) bool {
		return migrations[i].ID < migrations[j].ID
	})
	return migrations, nil
}
