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
	"cmp"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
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
	// GetMigrations returns all available migrations in ascending order by
	// ID, compared as plain text. An ID may only use ASCII letters, digits,
	// '.', '_' and '-', can be at most 191 characters, and must be unique
	// ignoring case, so it can be stored in the history table on every
	// database. A timestamp or zero-padded number prefix such as
	// "20260312120000_" or "0002_" is recommended to make the order clear.
	// Numbered IDs whose text order contradicts their numbers, such as
	// "10_a.sql" before "2_b.sql", are an error.
	GetMigrations() ([]*Migration, error)
}

var _ MigrationSource = (*FSMigrationSource)(nil)

// FSMigrationSource reads migrations from the ".sql" files in a directory of
// a filesystem, such as an embed.FS or the result of os.DirFS. Each file is
// one migration and its filename is the migration ID. Subdirectories and
// files without the ".sql" suffix are ignored.
type FSMigrationSource struct {
	// FileSystem is the filesystem containing migration files.
	FileSystem fs.FS
	// RootDir is the directory inside FileSystem where migrations live. An
	// empty RootDir means the root of FileSystem.
	RootDir string
}

// GetMigrations reads and parses the SQL files in RootDir and returns them as
// migrations sorted by ID.
func (m *FSMigrationSource) GetMigrations() ([]*Migration, error) {
	if m.FileSystem == nil {
		return nil, fmt.Errorf("migrasql: FSMigrationSource has no FileSystem")
	}
	root := path.Clean(m.RootDir)
	entries, err := fs.ReadDir(m.FileSystem, root)
	if err != nil {
		return nil, fmt.Errorf("migrasql: %w", err)
	}

	migrations := make([]*Migration, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}

		data, err := fs.ReadFile(m.FileSystem, path.Join(root, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("migrasql: %w", err)
		}

		migration, err := parseMigration(entry.Name(), string(data))
		if err != nil {
			return nil, err
		}
		migrations = append(migrations, migration)
	}

	if err := sortMigrations(migrations); err != nil {
		return nil, err
	}
	return migrations, nil
}

var _ MigrationSource = (*DirMigrationSource)(nil)

// DirMigrationSource reads migrations from the ".sql" files in a directory on
// the local filesystem. It follows the same rules as FSMigrationSource.
type DirMigrationSource struct {
	// Dir is the path of the directory where migrations live.
	Dir string
}

// GetMigrations reads and parses the SQL files in Dir and returns them as
// migrations sorted by ID.
func (m *DirMigrationSource) GetMigrations() ([]*Migration, error) {
	if m.Dir == "" {
		return nil, fmt.Errorf("migrasql: DirMigrationSource has no Dir")
	}
	source := &FSMigrationSource{FileSystem: os.DirFS(m.Dir)}
	return source.GetMigrations()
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

// GetMigrations returns a copy of the stored migrations sorted by ID. The
// order of Migrations is left unchanged.
func (m *MemoryMigrationSource) GetMigrations() ([]*Migration, error) {
	migrations := slices.Clone(m.Migrations)
	if err := sortMigrations(migrations); err != nil {
		return nil, err
	}
	return migrations, nil
}

// maxIDLength is the longest migration ID. It is the size of the id column in
// the history table, which keeps the key within the 767 byte index limit of
// older MySQL servers with four bytes a character.
const maxIDLength = 191

// sortMigrations sorts migrations by ID as plain text. It returns an error for
// a nil migration, an invalid ID, IDs which are the same ignoring case, or two
// IDs which start with digits where the text order puts the larger number
// first.
func sortMigrations(migrations []*Migration) error {
	for i, migration := range migrations {
		switch {
		case migration == nil:
			return fmt.Errorf("migrasql: migration at index %d is nil", i)
		case migration.ID == "":
			return fmt.Errorf("migrasql: migration at index %d has an empty ID", i)
		}
		if err := checkID(migration.ID); err != nil {
			return err
		}
	}

	slices.SortFunc(migrations, func(a, b *Migration) int {
		return strings.Compare(a.ID, b.ID)
	})

	var previous *Migration
	seen := make(map[string]string, len(migrations))
	for _, migration := range migrations {
		folded := strings.ToLower(migration.ID)
		if other, ok := seen[folded]; ok {
			if other == migration.ID {
				return fmt.Errorf("migrasql: duplicate migration ID %q", migration.ID)
			}
			return fmt.Errorf("migrasql: migration IDs %q and %q differ only in case", other, migration.ID)
		}
		seen[folded] = migration.ID
		digits := leadingDigits(migration.ID)
		if digits == "" {
			continue
		}
		if previous != nil && compareNumbers(leadingDigits(previous.ID), digits) > 0 {
			return fmt.Errorf("migrasql: migration %q sorts before %q as text but has a larger number, pad numeric prefixes with zeros to the same width", previous.ID, migration.ID)
		}
		previous = migration
	}
	return nil
}

// compareNumbers compares two strings of decimal digits by the numbers they
// form. They are compared as text after leading zeros are trimmed, so they can
// be any length.
func compareNumbers(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	if c := cmp.Compare(len(a), len(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

func leadingDigits(s string) string {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return s[:i]
}

// checkID reports an ID which cannot be written into SQL as a plain string
// literal on every database, or which is too long for the history table.
func checkID(id string) error {
	for _, r := range id {
		if r != '.' && r != '_' && r != '-' && !('a' <= r && r <= 'z') && !('A' <= r && r <= 'Z') && !('0' <= r && r <= '9') {
			return fmt.Errorf("migrasql: migration ID %q contains %q, IDs may only use ASCII letters, digits, '.', '_' and '-'", id, r)
		}
	}
	if len(id) > maxIDLength {
		return fmt.Errorf("migrasql: migration ID %q is %d characters, the limit is %d", id, len(id), maxIDLength)
	}
	return nil
}
