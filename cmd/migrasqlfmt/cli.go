// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/novabyte/migrasql/cmd/migrasqlfmt/internal/diff"
	"github.com/novabyte/migrasql/cmd/migrasqlfmt/internal/format"
	"github.com/novabyte/migrasql/internal/parse"
)

type config struct {
	list   bool
	write  bool
	diff   bool
	tokens bool
	opts   format.Options
	stdout io.Writer
	stderr io.Writer
	// status is the exit status so far.
	status int
}

const usage = `usage: migrasqlfmt [flags] [path ...]

Without a path, migrasqlfmt formats standard input to standard output. A path
may be a file or a directory, whose .sql files are formatted recursively.

Flags:
`

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	c := &config{stdout: stdout, stderr: stderr}
	flags := flag.NewFlagSet("migrasqlfmt", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprint(stderr, usage)
		flags.PrintDefaults()
	}
	flags.BoolVar(&c.list, "l", false, "list the files whose formatting differs")
	flags.BoolVar(&c.write, "w", false, "write the formatted SQL back to the files")
	flags.BoolVar(&c.diff, "d", false, "print a diff of the changes instead of the formatted SQL")
	flags.BoolVar(&c.tokens, "tokens", false, "print the tokens the parser reads instead of formatting")
	flags.IntVar(&c.opts.Width, "width", 80, "fit statements in lines of `n` columns")
	flags.IntVar(&c.opts.Indent, "indent", 4, "indent by `n` spaces")
	flags.BoolVar(&c.opts.Tabs, "tabs", false, "indent with tabs instead of spaces")
	flags.BoolVar(&c.opts.River, "river", false, "right-align the clause keywords of each query in a river")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	usageErr := func(msg string) int {
		fmt.Fprintf(stderr, "migrasqlfmt: %s\n", msg)
		flags.Usage()
		return 2
	}
	switch {
	case c.opts.Width < 1:
		return usageErr("-width must be at least 1")
	case c.opts.Indent < 1:
		return usageErr("-indent must be at least 1")
	case c.tokens && (c.list || c.write || c.diff):
		return usageErr("-tokens can't be combined with -l, -w or -d")
	case flags.NArg() == 0 && c.write:
		return usageErr("-w needs a path to write to")
	}
	if flags.NArg() == 0 {
		src, err := io.ReadAll(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "migrasqlfmt: %v\n", err)
			return 1
		}
		c.file("<standard input>", src, nil)
		return c.status
	}
	for _, path := range flags.Args() {
		info, err := os.Stat(path)
		if err != nil {
			c.fail(err)
			continue
		}
		if !info.IsDir() {
			c.path(path, info)
			continue
		}
		err = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				c.fail(err)
				return nil
			}
			if d.IsDir() || !strings.EqualFold(filepath.Ext(p), ".sql") {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				c.fail(err)
				return nil
			}
			c.path(p, info)
			return nil
		})
		if err != nil {
			c.fail(err)
		}
	}
	return c.status
}

func (c *config) fail(err error) {
	fmt.Fprintf(c.stderr, "migrasqlfmt: %v\n", err)
	c.status = 1
}

func (c *config) path(path string, info fs.FileInfo) {
	src, err := os.ReadFile(path)
	if err != nil {
		c.fail(err)
		return
	}
	c.file(path, src, info)
}

// file formats the contents of one file, or prints its tokens.
func (c *config) file(name string, src []byte, info fs.FileInfo) {
	if c.tokens {
		if err := printTokens(c.stdout, name, src); err != nil {
			fmt.Fprintf(c.stderr, "%s: %v\n", name, err)
			c.status = 1
		}
		return
	}
	out, err := format.Format(src, c.opts)
	if err != nil {
		fmt.Fprintf(c.stderr, "%s: %v\n", name, err)
		c.status = 1
		return
	}
	changed := !bytes.Equal(src, out)
	if c.list && changed {
		fmt.Fprintln(c.stdout, name)
	}
	if c.diff && changed {
		c.stdout.Write(diff.Unified(name+".orig", name, src, out))
	}
	if (c.list || c.diff) && changed {
		c.status = 1
	}
	if c.write && changed {
		if err := writeFile(name, out, info.Mode().Perm()); err != nil {
			c.fail(err)
		}
	}
	if !c.list && !c.write && !c.diff {
		c.stdout.Write(out)
	}
}

// writeFile replaces the file at path with data, through a temporary file
// in the same directory, so that a failure doesn't leave it half written.
func writeFile(path string, data []byte, perm fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// printTokens prints each token the lexer reads from src, one per line: its
// position, type, the whitespace before it, and its text.
func printTokens(w io.Writer, name string, src []byte) error {
	l := parse.NewLexer(string(src))
	for {
		t := l.NextToken()
		switch t.Type {
		case parse.EOF:
			return nil
		case parse.Error:
			return fmt.Errorf("line %d: %s", t.Line, t.Val)
		}
		fmt.Fprintf(w, "%s:%d:\t%s\t%s\t%d-%d\t%q\n", name, t.Line, t.Type, gapName(t.Gap), t.Start, t.End, src[t.Start:t.End])
	}
}

func gapName(g parse.Gap) string {
	switch g {
	case parse.GapNone:
		return "none"
	case parse.GapSpace:
		return "space"
	case parse.GapNewline:
		return "newline"
	}
	return fmt.Sprintf("Gap(%d)", int(g))
}
