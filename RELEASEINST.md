# Releasing migrasql

The library and the `migrasql` command are released together, with the same version: the library as `vX.Y.Z` and the command as `cmd/migrasql/vX.Y.Z`. The command requires the released library, and `migrasql version` prints that library's version.

Set the new and previous versions in your shell first:

```sh
V=0.10.0
PREV=0.9.0
```

## 1. Check main

Make sure CI passed on the last commit of `main`. Run `task` locally, and run the tests against PostgreSQL and MySQL if you can (see the README's Contribute section).

## 2. Update the CHANGELOG

In `CHANGELOG.md`:

- Move the entries under `## [Unreleased]` into a new `## [$V] - YYYY-MM-DD` section, dated the day you tag. Open it with a short paragraph, and leave `## [Unreleased]` empty.
- Update the links at the bottom of the file:

  ```
  [Unreleased]: https://github.com/novabyte/migrasql/compare/v$V...HEAD
  [$V]: https://github.com/novabyte/migrasql/compare/v$PREV...v$V
  ```

Commit, push, and wait for CI:

```sh
git commit -am "migrasql $V release."
git push origin main
```

## 3. Tag the library

```sh
git tag -a "v$V" -m "v$V"
git push origin "v$V"
```

## 4. Create the GitHub release

The notes are the version's CHANGELOG section, followed by a link to the full CHANGELOG:

```sh
{ awk -v h="## [$V]" 'index($0, h) == 1 {f=1; next} /^(## |\[)/ {f=0} f' CHANGELOG.md | sed '/./,$!d'
  echo "**Full changelog:** [CHANGELOG.md](https://github.com/novabyte/migrasql/blob/v$V/CHANGELOG.md)"; } > /tmp/migrasql-notes.md
gh release create "v$V" --verify-tag --title "v$V" --notes-file /tmp/migrasql-notes.md
```

## 5. Point the command at the new library

```sh
cd cmd/migrasql
GOWORK=off go get "github.com/novabyte/migrasql@v$V"
GOWORK=off go mod tidy
GOWORK=off go build ./... && GOWORK=off go vet ./...
cd ../..
```

If the Go module proxy doesn't have the tag yet, wait a minute and try again. If `go get` raised pgx or a `golang.org/x` module, update `tests/go.mod` to the same versions.

```sh
git commit -am "Pin the migrasql command with the $V release."
git push origin main
```

Wait for CI. The `drift` job checks that `go.mod` is tidy.

## 6. Tag the command

```sh
git tag -a "cmd/migrasql/v$V" -m "cmd/migrasql/v$V"
git push origin "cmd/migrasql/v$V"
```

The Release Check workflow then fails if `cmd/migrasql/go.mod` has a `replace` directive, or requires a library version which isn't a tag. Watch it with `gh run list --workflow release-check.yml --limit 1`.

## 7. Verify

```sh
cd "$(mktemp -d)" && go mod init example.com/try
go get -tool "github.com/novabyte/migrasql/cmd/migrasql@v$V"
go tool migrasql version   # migrasql v$V
```

Check that https://pkg.go.dev/github.com/novabyte/migrasql shows the new version, and request it there if it doesn't.

# Releasing migrasqlfmt

The `migrasqlfmt` command has a version of its own, tagged as `cmd/migrasqlfmt/vX.Y.Z`, and a CHANGELOG of its own in `cmd/migrasqlfmt/CHANGELOG.md`. It requires a released library, because `go install` ignores `replace` directives, and it imports the library's `internal/parse` package, so a library release which changes that package can need a formatter release too.

```sh
V=0.2.0
PREV=0.1.0
```

1. Make sure CI passed on the last commit of `main`, and run `task`.
2. If the formatter needs a newer library, release the library first, then point the formatter at it:

   ```sh
   cd cmd/migrasqlfmt
   GOWORK=off go get "github.com/novabyte/migrasql@vX.Y.Z"
   GOWORK=off go mod tidy
   GOWORK=off go test ./...
   cd ../..
   ```

3. In `cmd/migrasqlfmt/CHANGELOG.md`, move the entries under `## [Unreleased]` into a new `## [$V] - YYYY-MM-DD` section, and update the links at the bottom of the file:

   ```
   [Unreleased]: https://github.com/novabyte/migrasql/compare/cmd/migrasqlfmt/v$V...HEAD
   [$V]: https://github.com/novabyte/migrasql/compare/cmd/migrasqlfmt/v$PREV...cmd/migrasqlfmt/v$V
   ```

   For the first release, link `[$V]` to `https://github.com/novabyte/migrasql/releases/tag/cmd/migrasqlfmt/v$V` instead.

4. Commit, push, wait for CI, then tag and push the tag:

   ```sh
   git commit -am "migrasqlfmt $V release."
   git push origin main
   git tag -a "cmd/migrasqlfmt/v$V" -m "cmd/migrasqlfmt/v$V"
   git push origin "cmd/migrasqlfmt/v$V"
   ```

   The Release Check workflow fails if `cmd/migrasqlfmt/go.mod` has a `replace` directive, or requires a library version which isn't a tag.

5. Create the GitHub release from the version's CHANGELOG section, as for the library, with the tag `cmd/migrasqlfmt/v$V`.
6. Verify:

   ```sh
   cd "$(mktemp -d)" && go mod init example.com/try
   go get -tool "github.com/novabyte/migrasql/cmd/migrasqlfmt@v$V"
   echo 'select 1' | go tool migrasqlfmt   # SELECT 1;
   ```
