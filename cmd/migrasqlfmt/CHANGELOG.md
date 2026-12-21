# Changelog

All notable changes to the `migrasqlfmt` command will be documented in this file. The command is versioned separately from the migrasql library, with tags such as `cmd/migrasqlfmt/v0.1.0`; the library's changes are in the [CHANGELOG](../../CHANGELOG.md) at the root of the repository.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html). Until v1.0.0, a minor release may change the layout or the flags; each such change is listed under Changed or Removed and starts with **Breaking:**.

## [Unreleased]

### Added

- Command `migrasqlfmt`: formats SQL migration files. A statement which fits in the line width stays on one line; otherwise each clause goes on its own line, with its items indented below it one per line, in the style of pgFormatter. Keywords are printed in upper case; names, functions, data types, comments, strings, and dollar-quoted function bodies keep their text. Statements are separated by one empty line, and migration directives stay where they are.
- Tables and indexes: a `CREATE TABLE` which doesn't fit on one line has its columns aligned, as gofmt aligns the fields of a struct: their names, their data types, and their constraints. Table constraints are laid out as before, and a data type so long that it would push the constraints of the other columns off their lines isn't aligned with. A `CREATE INDEX` which doesn't fit has each clause, from `ON` to `WHERE`, on a line of its own.
- Safety: the command reads files with migrasql's parser, so it accepts exactly the files migrasql can run, and it changes only the whitespace between tokens and the case of keywords. It checks its own output before printing or writing it: if the formatted file wouldn't parse into the same statements and tokens, it reports an error and leaves the file alone.
- Files: without a path it formats standard input. A directory's `.sql` files are formatted recursively. `-w` rewrites files in place, `-l` lists the files whose formatting differs, and `-d` prints a diff; `-l` and `-d` exit with status 1 when a file needs formatting, so they work as a CI check.
- Layout flags: `-width` sets the line width (default 80), `-indent` the indentation (default 4 spaces), `-tabs` indents with tabs, and `-river` right-aligns each query's clause keywords in a river.
- `-tokens` prints the tokens the parser reads, with their lines, types, offsets, and the whitespace before them.

[Unreleased]: https://github.com/novabyte/migrasql/commits/main/cmd/migrasqlfmt
