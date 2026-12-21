// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

// Command migrasqlfmt formats SQL migration files.
//
// It lays out each statement on one line if it fits, and otherwise puts each
// clause on its own line with its items indented below it, one per line, in
// the style of pgFormatter. A table which doesn't fit on one line has its
// columns aligned, as gofmt aligns the fields of a struct: their names,
// their data types, and their constraints. A data type so long that it would
// push the constraints of the other columns off their lines isn't aligned
// with. An index which doesn't fit has each of its clauses, from ON to
// WHERE, on a line of its own. Keywords are printed in upper case; names,
// functions and data types keep their case, and so do the comments, strings
// and dollar-quoted function bodies, which are never changed. Statements are
// separated by one empty line, and migration directives such as
// "-- +migrate Down" stay where they are.
//
// The formatter reads files with the same parser as migrasql, so it accepts
// exactly the files migrasql can run, in any of the SQL dialects migrasql
// supports, and it changes nothing but the whitespace between tokens and the
// case of keywords. It checks this on every run: if the formatted text
// wouldn't parse into the same statements and tokens, it reports an error
// and leaves the file alone.
//
// Usage:
//
//	migrasqlfmt [flags] [path ...]
//
// Without a path it formats standard input to standard output. A path may be
// a file or a directory, whose .sql files are formatted recursively. The
// flags are:
//
//	-d
//		print a diff of the changes instead of the formatted SQL
//	-indent n
//		indent by n spaces (default 4)
//	-l
//		list the files whose formatting differs
//	-river
//		right-align the clause keywords of each query in a river
//	-tabs
//		indent with tabs instead of spaces
//	-tokens
//		print the tokens the parser reads instead of formatting
//	-w
//		write the formatted SQL back to the files
//	-width n
//		fit statements in lines of n columns (default 80)
//
// The exit status is 0 on success, 1 if a file couldn't be read, parsed or
// written, or if -l or -d found a file whose formatting differs, and 2 for
// an invalid command line.
//
// Install it with:
//
//	go install github.com/novabyte/migrasql/cmd/migrasqlfmt@latest
//
// or add it to a module as a tool, and run it with the go command:
//
//	go get -tool github.com/novabyte/migrasql/cmd/migrasqlfmt@latest
//	go tool migrasqlfmt -l migrations
package main

import (
	"os"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
