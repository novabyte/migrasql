// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package migrasql

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	// Down means roll back the migration to move the schema backwards.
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
		return fmt.Sprintf("MigrationDirection(%d)", int(d))
	}
}

// Migration represents a database migration.
type Migration struct {
	// ID is the migration identifier, such as a timestamp or filename.
	ID string
	// UpStatements are SQL statements to apply the migration.
	UpStatements []string
	// DownStatements are SQL statements to roll back the migration.
	DownStatements []string
	// NoTransactionDown, if true, runs DownStatements outside a DB transaction.
	NoTransactionDown bool
	// NoTransactionUp, if true, runs UpStatements outside a DB transaction.
	NoTransactionUp bool

	// upLines and downLines hold the source line of each statement when the
	// migration was read from a file, so errors can point at it.
	upLines   []int
	downLines []int
	// upText is the normalized text of the Up section when the migration
	// was read from a file, which Checksum hashes instead of UpStatements.
	upText    string
	hasUpText bool
}

// Checksum returns the SHA-256 digest of the migration's Up section, as 64
// lowercase hex digits. It is stored in the history table when the migration
// is applied, so a later change to the Up section can be reported.
//
// For a migration read from a file, the digest covers the text of the Up
// section, from after its directive to the next directive or the end of the
// file. Line endings count as LF, and the spaces and tabs at the end of each
// line, and the blank lines around the section, are left out, so a checkout
// with other line endings, an editor which strips trailing spaces, or adding
// a Down section doesn't change it. Any other edit does, including to
// comments and indentation. For a migration built in Go, the digest covers
// UpStatements, each followed by a NUL byte.
func (m *Migration) Checksum() string {
	h := sha256.New()
	if m.hasUpText {
		h.Write([]byte(m.upText))
	} else {
		for _, statement := range m.UpStatements {
			h.Write([]byte(statement))
			h.Write([]byte{0})
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// sectionText normalizes the text of a section for its checksum: line endings
// become LF, and the spaces and tabs at the end of each line, and the blank
// lines around the section, are removed. It is part of the checksum format,
// so changing it would report every applied migration read from a file as
// changed.
func sectionText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

// isChecksum reports whether a recorded checksum has the format Checksum
// returns, 64 lowercase hex digits. Only such checksums are compared, so a
// checksum in another format, such as one a later release writes, is never
// reported as changed.
func isChecksum(checksum string) bool {
	if len(checksum) != hex.EncodedLen(sha256.Size) {
		return false
	}
	for i := 0; i < len(checksum); i++ {
		if c := checksum[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// StatementLine returns the line in the migration's file of the statement at
// index, counting from zero, in UpStatements or DownStatements as direction
// chooses. It returns zero when the line is not known, such as for a migration
// which was not read from a file.
func (m *Migration) StatementLine(direction MigrationDirection, index int) int {
	lines := m.upLines
	if direction == Down {
		lines = m.downLines
	}
	if index >= 0 && index < len(lines) {
		return lines[index]
	}
	return 0
}

// MigrationSource provides migrations.
type MigrationSource interface {
	// Load returns all available migrations in ascending order by ID,
	// compared as plain text. An ID may only use ASCII letters, digits,
	// '.', '_' and '-', can be at most 191 characters, and must be unique
	// ignoring case, so it can be stored in the history table on every
	// database. A timestamp or zero-padded number prefix such as
	// "20260312120000_" or "0002_" is recommended to make the order clear.
	// Numbered IDs whose text order contradicts their numbers, such as
	// "10_a.sql" before "2_b.sql", are an error. A source which does slow
	// work, such as reading from a network, should stop with an error when
	// ctx ends.
	Load(ctx context.Context) ([]*Migration, error)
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

// Load reads and parses the SQL files in RootDir and returns them as
// migrations sorted by ID. It stops with an error if ctx ends.
func (m *FSMigrationSource) Load(ctx context.Context) ([]*Migration, error) {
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
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("migrasql: %w", err)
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
// the local filesystem. It follows the same rules as FSMigrationSource. Files
// are read through an os.Root, so a symbolic link which leads outside Dir is
// an error instead of being read.
type DirMigrationSource struct {
	// Dir is the path of the directory where migrations live.
	Dir string
}

// Load reads and parses the SQL files in Dir and returns them as
// migrations sorted by ID. It stops with an error if ctx ends.
func (m *DirMigrationSource) Load(ctx context.Context) ([]*Migration, error) {
	if m.Dir == "" {
		return nil, fmt.Errorf("migrasql: DirMigrationSource has no Dir")
	}
	root, err := os.OpenRoot(m.Dir)
	if err != nil {
		return nil, fmt.Errorf("migrasql: migrations directory: %w", err)
	}
	defer root.Close()
	source := &FSMigrationSource{FileSystem: root.FS()}
	return source.Load(ctx)
}

// parseMigration builds a migration from SQL source text. Statements are
// grouped by the "+migrate Up" and "+migrate Down" directives which precede
// them, in either order. The Up directive is required, the Down directive is
// optional, and each may appear at most once. A section may be empty. SQL
// before the first directive is an error, as is a directive inside a statement,
// which happens when the previous statement is missing its ';'. The
// sql-migrate directives "StatementBegin" and "StatementEnd" are accepted and
// ignored, because statements are split without them.
func parseMigration(id, input string) (*Migration, error) {
	statements, err := parse.Parse(input)
	if err != nil {
		return nil, fmt.Errorf("migrasql: %s: %w", id, err)
	}

	migration := &Migration{ID: id}
	var (
		current      *[]string
		currentLines *[]int
		upEnd        int // the offset after the Up directive
		downStart    int // the offset of the Down directive
	)
	directiveLines := make(map[string]int, 2)
	for _, statement := range statements {
		for _, comment := range statement.Comments {
			// Parse has already rejected malformed directives here.
			directive, ok, _ := parse.ParseDirective(comment.Val)
			if !ok || directive.Name == "StatementBegin" || directive.Name == "StatementEnd" {
				continue
			}
			if line, seen := directiveLines[directive.Name]; seen {
				return nil, fmt.Errorf("migrasql: %s: duplicate %q directive on line %d, first seen on line %d", id, directive.Name, comment.Line, line)
			}
			directiveLines[directive.Name] = comment.Line
			switch directive.Name {
			case "Up":
				migration.NoTransactionUp = directive.NoTransaction
				current, currentLines = &migration.UpStatements, &migration.upLines
				upEnd = comment.End
			case "Down":
				migration.NoTransactionDown = directive.NoTransaction
				current, currentLines = &migration.DownStatements, &migration.downLines
				downStart = comment.Start
			}
		}

		if len(statement.Tokens) == 0 {
			continue
		}
		for _, token := range statement.Tokens {
			if token.Type != parse.Comment {
				continue
			}
			if _, ok, err := parse.ParseDirective(token.Val); ok || err != nil {
				return nil, fmt.Errorf("migrasql: %s: directive inside a statement on line %d, is the previous statement missing a ';'?", id, token.Line)
			}
		}
		if current == nil {
			return nil, fmt.Errorf("migrasql: %s: statement on line %d is before any \"+migrate Up\" or \"+migrate Down\" directive", id, statement.Tokens[0].Line)
		}
		*current = append(*current, statement.Body())
		*currentLines = append(*currentLines, statement.Tokens[0].Line)
	}

	if _, ok := directiveLines["Up"]; !ok {
		return nil, fmt.Errorf("migrasql: %s: missing \"+migrate Up\" directive", id)
	}
	upStop := len(input)
	if _, ok := directiveLines["Down"]; ok && downStart > upEnd {
		upStop = downStart
	}
	migration.upText, migration.hasUpText = sectionText(input[upEnd:upStop]), true
	return migration, nil
}

var _ MigrationSource = (*MemoryMigrationSource)(nil)

// MemoryMigrationSource holds migrations in memory.
type MemoryMigrationSource struct {
	// Migrations is the set of migrations provided by this source.
	Migrations []*Migration
}

// Load returns a copy of the stored migrations sorted by ID. The order of
// Migrations is left unchanged.
func (m *MemoryMigrationSource) Load(context.Context) ([]*Migration, error) {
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
