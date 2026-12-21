// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"bytes"
	"errors"
	"flag"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/novabyte/migrasql/internal/parse"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// TestGolden formats each testdata/*.sql file and compares the result with
// its .golden file, and with its .river.golden file when formatted with
// River. Run "go test -update" to rewrite them after an intended change.
func TestGolden(t *testing.T) {
	inputs, err := filepath.Glob(filepath.Join("testdata", "*.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) == 0 {
		t.Fatal("no testdata/*.sql files")
	}
	modes := []struct {
		suffix string
		opts   Options
	}{
		{".golden", Options{}},
		{".river.golden", Options{River: true}},
	}
	for _, input := range inputs {
		src, err := os.ReadFile(input)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range modes {
			golden := strings.TrimSuffix(input, ".sql") + m.suffix
			t.Run(filepath.Base(golden), func(t *testing.T) {
				got, err := Format(src, m.opts)
				if err != nil {
					t.Fatalf("Format() error = %v", err)
				}
				if *update {
					if err := os.WriteFile(golden, got, 0o644); err != nil {
						t.Fatal(err)
					}
				}
				want, err := os.ReadFile(golden)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, want) {
					t.Errorf("Format() differs from %s:\n%s", golden, got)
				}
				again, err := Format(got, m.opts)
				if err != nil {
					t.Fatalf("Format() of its own output error = %v", err)
				}
				if !bytes.Equal(again, got) {
					t.Errorf("Format() is not idempotent, the second pass gives:\n%s", again)
				}
			})
		}
	}
}

// TestRepositoryMigrations formats the migration files of the library's
// tests, which must format without error, and stay the same when formatted
// again.
func TestRepositoryMigrations(t *testing.T) {
	var files []string
	for _, dir := range []string{"../../../../testdata", "../../../../tests/testdata"} {
		err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(path, ".sql") {
				files = append(files, path)
			}
			return err
		})
		if err != nil {
			t.Skipf("the repository's migrations aren't available: %v", err)
		}
	}
	for _, path := range files {
		t.Run(path, func(t *testing.T) {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, opts := range []Options{{}, {River: true}, {Width: 20, Tabs: true}} {
				got, err := Format(src, opts)
				if err != nil {
					t.Fatalf("Format(%+v) error = %v", opts, err)
				}
				again, err := Format(got, opts)
				if err != nil || !bytes.Equal(again, got) {
					t.Errorf("Format(%+v) is not idempotent: error = %v, second pass:\n%s\nfirst pass:\n%s", opts, err, again, got)
				}
			}
		})
	}
}

func TestFormat(t *testing.T) {
	cases := []struct {
		name string
		in   string
		opts Options
		want string
	}{
		{
			name: "empty",
			in:   "",
			want: "",
		},
		{
			name: "only whitespace",
			in:   " \n\t\n",
			want: "",
		},
		{
			name: "fits on one line",
			in:   "select 1",
			want: "SELECT 1;\n",
		},
		{
			name: "keywords upper case, names kept",
			in:   "select Name, \"Select\", `from` from Users where Type = 1",
			want: "SELECT Name, \"Select\", `from` FROM Users WHERE Type = 1;\n",
		},
		{
			name: "operators spaced where safe",
			in:   "select a=b, a<>b, a||b, x->>'k', a::int, -1, a=-1, 1e-5, 2.5E+3, $1+$2, count(*), t.*",
			opts: Options{Width: 200},
			want: "SELECT a = b, a <> b, a || b, x ->> 'k', a::int, -1, a=-1, 1e-5, 2.5E+3, $1 + $2, count(*), t.*;\n",
		},
		{
			name: "commas spaced",
			in:   "select a,b from t where c in (1,2)",
			want: "SELECT a, b FROM t WHERE c IN (1, 2);\n",
		},
		{
			name: "function call keeps its parenthesis",
			in:   "select count (*), lower(x) from t",
			want: "SELECT count (*), lower(x) FROM t;\n",
		},
		{
			name: "trailing whitespace and CRLF",
			in:   "select 1;   \r\n-- note   \r\nselect 2;\r\n",
			want: "SELECT 1;\n\n-- note\nSELECT 2;\n",
		},
		{
			name: "missing final semicolon",
			in:   "select 1",
			want: "SELECT 1;\n",
		},
		{
			name: "blank lines collapse to one",
			in:   "select 1;\n\n\n\nselect 2;",
			want: "SELECT 1;\n\nSELECT 2;\n",
		},
		{
			name: "string continuation keeps its newline",
			in:   "select 'a'\n'b'",
			want: "SELECT\n    'a'\n    'b';\n",
		},
		{
			name: "narrow width breaks clauses",
			in:   "select a, b from t where x = 1 and y = 2",
			opts: Options{Width: 20},
			want: "SELECT\n    a,\n    b\nFROM\n    t\nWHERE\n    x = 1\n    AND y = 2;\n",
		},
		{
			name: "tabs",
			in:   "select a, b from t",
			opts: Options{Width: 10, Tabs: true},
			want: "SELECT\n\ta,\n\tb\nFROM\n\tt;\n",
		},
		{
			name: "indent",
			in:   "select a, b from t",
			opts: Options{Width: 10, Indent: 2},
			want: "SELECT\n  a,\n  b\nFROM\n  t;\n",
		},
		{
			name: "river",
			in:   "select a, b from t where x = 1 and y = 2 order by a",
			opts: Options{Width: 20, River: true},
			want: "  SELECT a,\n         b\n    FROM t\n   WHERE x = 1\n     AND y = 2\nORDER BY a;\n",
		},
		{
			name: "dollar-quoted body unchanged",
			in:   "create function f() returns int as $$ select  1 ;$$ language sql",
			want: "CREATE FUNCTION f() RETURNS int AS $$ select  1 ;$$ LANGUAGE sql;\n",
		},
		{
			name: "between keeps its and",
			in:   "select a from t where a between 1 and 2 and b = 3",
			opts: Options{Width: 30},
			want: "SELECT\n    a\nFROM\n    t\nWHERE\n    a BETWEEN 1 AND 2\n    AND b = 3;\n",
		},
		{
			name: "is distinct from is not a clause",
			in:   "select a is distinct from b from t",
			opts: Options{Width: 30},
			want: "SELECT\n    a IS DISTINCT FROM b\nFROM\n    t;\n",
		},
		{
			name: "qualified names are not keywords",
			in:   "select user.order, new.end from t",
			want: "SELECT user.order, new.end FROM t;\n",
		},
		{
			name: "soft keywords",
			in:   "alter table t alter column type type text, add primary key (key)",
			want: "ALTER TABLE t ALTER COLUMN type TYPE text, ADD PRIMARY KEY (key);\n",
		},
		{
			name: "aliases keep their case",
			in:   "select 1 as value, 2 as user, 3 as select",
			want: "SELECT 1 AS value, 2 AS user, 3 AS SELECT;\n",
		},
		{
			name: "time zone types keep their case",
			in:   "create table t (a timestamp with time zone, b time without time zone)",
			want: "CREATE TABLE t (a timestamp with time zone, b time without time zone);\n",
		},
		{
			name: "table columns aligned",
			in:   "create table t (a int not null, b double precision, cc text primary key)",
			opts: Options{Width: 30},
			want: "CREATE TABLE t (\n    a  int  NOT NULL,\n    b  double precision,\n    cc text PRIMARY KEY\n);\n",
		},
		{
			name: "table columns aligned with tabs",
			in:   "create table t (a int, bbb text)",
			opts: Options{Width: 20, Tabs: true},
			want: "CREATE TABLE t (\n\ta   int,\n\tbbb text\n);\n",
		},
		{
			name: "long data type left out of the alignment",
			in:   "create table t (id int not null, state enum('new', 'paid', 'shipped', 'lost') not null, n int default 0 not null)",
			opts: Options{Width: 50},
			want: "CREATE TABLE t (\n    id    int NOT NULL,\n    state enum('new', 'paid', 'shipped', 'lost')\n        NOT NULL,\n    n     int DEFAULT 0 NOT NULL\n);\n",
		},
		{
			name: "table constraints, indexes and columns without a type",
			in:   "create table t (id integer primary key, body, n not null, key idx (body), index int not null, key varchar(10) not null, unique (n))",
			opts: Options{Width: 40},
			want: "CREATE TABLE t (\n    id    integer     PRIMARY KEY,\n    body,\n    n                 NOT NULL,\n    key idx (body),\n    INDEX int         NOT NULL,\n    key   varchar(10) NOT NULL,\n    UNIQUE (n)\n);\n",
		},
		{
			name: "comment inside a column's definition",
			in:   "create table t (a int not null, bb text -- c\n not null, -- d\n ccc int)",
			want: "CREATE TABLE t (\n    a   int NOT NULL,\n    bb text -- c\n    NOT NULL, -- d\n    ccc int\n);\n",
		},
		{
			name: "index clauses",
			in:   "create index concurrently if not exists t_a_idx on t using btree (a, b) include (c) where a > 0 and b is not null",
			opts: Options{Width: 50},
			want: "CREATE INDEX CONCURRENTLY IF NOT EXISTS t_a_idx\n    ON t\n    USING btree (a, b)\n    INCLUDE (c)\n    WHERE a > 0 AND b IS NOT NULL;\n",
		},
		{
			name: "index condition on lines of its own",
			in:   "create index on t (a) where a > 0 and b is not null",
			opts: Options{Width: 30},
			want: "CREATE INDEX\n    ON t (a)\n    WHERE\n        a > 0\n        AND b IS NOT NULL;\n",
		},
		{
			name: "index which fits on one line",
			in:   "create unique index t_a_idx on t (a) where a > 0",
			want: "CREATE UNIQUE INDEX t_a_idx ON t (a) WHERE a > 0;\n",
		},
		{
			name: "case without its end inside parentheses",
			in:   "select case (case) end",
			want: "SELECT CASE (CASE) END;\n",
		},
		{
			name: "hash and backslash never start a line",
			in:   "select a, # b, \\c from t",
			opts: Options{Width: 1},
			want: "SELECT\n    a, #\n        b, \\c\nFROM\n    t;\n",
		},
		{
			name: "statement starting with a hash after a line comment",
			in:   "select 1 -- c\n;# 0",
			want: "SELECT\n    1 -- c\n; # 0;\n",
		},
		{
			name: "line comment which looks like a block comment",
			in:   "--/*\n#0",
			want: "--/*\n#0;\n",
		},
		{
			name: "only ASCII letters match keywords",
			in:   "select ıf, if",
			want: "SELECT ıf, IF;\n",
		},
		{
			name: "prefix operators and placeholders stay glued",
			in:   "select @a, @@sql_mode, :name, a[1:2], ?, a::int, @a:=1",
			want: "SELECT @a, @@sql_mode, :name, a[1:2], ?, a::int, @a := 1;\n",
		},
		{
			name: "aligned subquery",
			in:   "create view v as (select a, b from t where x = 1)",
			opts: Options{Width: 30, River: true},
			want: "CREATE VIEW v AS\n(SELECT a,\n        b\n   FROM t\n  WHERE x = 1);\n",
		},
		{
			name: "common table expression in a river",
			in:   "with r as (select a, b from t where x = 1) select * from r",
			opts: Options{Width: 30, River: true},
			want: "WITH r AS (\n    SELECT a,\n           b\n      FROM t\n     WHERE x = 1\n)\nSELECT *\n  FROM r;\n",
		},
		{
			name: "semicolon in parentheses after a routine body's end",
			in:   "create trigger t before insert on a for each row begin set x = 1; end (y;)",
			want: "CREATE TRIGGER t BEFORE INSERT ON a FOR EACH ROW\nBEGIN\n    SET x = 1;\nEND (y;);\n",
		},
		{
			name: "definer host stays together",
			in:   "create definer``@,procedure begin",
			want: "CREATE DEFINER``@,procedure BEGIN;\n",
		},
		{
			name: "space after a definer host is kept",
			in:   "create definer=a@b ,procedure p",
			want: "CREATE DEFINER=a@b , PROCEDURE p;\n",
		},
		{
			name: "object type after a definer",
			in:   "create definer=`a`@`%` event status on schedule every 1 hour do delete from status",
			want: "CREATE DEFINER=`a`@`%` EVENT status ON SCHEDULE EVERY 1 hour\nDO DELETE FROM status;\n",
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Format([]byte(tt.in), tt.opts)
			if err != nil {
				t.Fatalf("Format() error = %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("Format() =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func TestFormatErrors(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"unclosed string", "select 'a", "unclosed string"},
		{"unclosed parenthesis", "select (1", "unclosed parenthesis"},
		{"psql meta-command", "\\set x 1", "psql meta-command"},
		{"copy from stdin", "copy t from stdin;", "COPY ... FROM STDIN"},
		{"bad directive", "-- +migrate Sideways\nselect 1;", "unknown direction"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Format([]byte(tt.in), Options{})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Format() error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestVerify(t *testing.T) {
	cases := []struct {
		name   string
		input  string
		output string
		ok     bool
	}{
		{"same", "select a from t", "SELECT a FROM t;", true},
		{"spaced operator", "select a=b", "select a = b", true},
		{"line break in parentheses", "select f(a,b)", "select f(\n    a,\n    b\n)", true},
		{"spaces inside parentheses removed", "select ( a , b )", "select (a, b)", true},
		{"space before parenthesis removed", "select f (a)", "select f(a)", false},
		{"space in operator removed", "select a < = b", "select a <= b", false},
		{"changed name", "select a from t", "select b from t", false},
		{"changed quoted name case", `select "a"`, `select "A"`, false},
		{"joined tokens", "select a - -1", "select a --1", false},
		{"split number", "select 1.5", "select 1 .5", false},
		{"split exponent", "select 1e-5", "select 1e - 5", false},
		{"split operator", "select a <= b", "select a < = b", false},
		{"split before parenthesis", "select f(a)", "select f (a)", false},
		{"string continuation lost", "select 'a'\n'b'", "select 'a' 'b'", false},
		{"string continuation added", "select 'a' 'b'", "select 'a'\n'b'", false},
		{"lost comment", "select 1; -- c", "select 1;", false},
		{"changed comment", "select 1; -- c", "select 1; -- d", false},
		{"moved statement boundary", "select 1; select 2", "select 1 select 2", false},
		{"moved directive", "-- +migrate Up\nselect 1;\n-- +migrate Down\nselect 2;", "-- +migrate Up\nselect 1;\nselect 2;\n-- +migrate Down", false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			stmts, err := parse.Parse(tt.input)
			if err != nil {
				t.Fatal(err)
			}
			err = verify(tt.input, stmts, tt.output)
			if tt.ok && err != nil {
				t.Errorf("verify() error = %v", err)
			}
			if !tt.ok && !errors.Is(err, errChanged) {
				t.Errorf("verify() error = %v, want %v", err, errChanged)
			}
		})
	}
}

// TestSpacedOperators pins the operators the formatter puts spaces around.
// verify allows spaces around the same operators, so it can't catch a wrong
// entry. Before adding one, check that no database reads it differently with
// spaces around it, as MySQL does @ in @var, psql : in :var, and PostgreSQL
// :: in a cast, or with a space between it and a sign, as in a=-1.
func TestSpacedOperators(t *testing.T) {
	want := []string{
		"!=", "!~", "!~*", "#>", "#>>", "%", "&&", "*", "+", "-", "->", "->>", "/", ":=",
		"<", "<=", "<=>", "<>", "<@", "=", "=>", ">", ">=", "@>", "^", "||", "~", "~*",
	}
	if got := slices.Sorted(maps.Keys(spacedOperators)); !slices.Equal(got, want) {
		t.Errorf("spacedOperators = %q, want %q", got, want)
	}
}

func TestPrinter(t *testing.T) {
	cases := []struct {
		name  string
		d     doc
		width int
		want  string
	}{
		{"group fits", group{concat{text("a"), spaceLine, text("b")}}, 10, "a b"},
		{"group breaks", group{concat{text("aaaa"), spaceLine, text("bbbb")}}, 5, "aaaa\nbbbb"},
		{"nest", group{concat{text("a"), nest{concat{spaceLine, text("b")}}}}, 1, "a\n    b"},
		{"soft line", group{concat{text("("), softLine, text("x"), softLine, text(")")}}, 10, "(x)"},
		{"align", concat{text("ab"), space, align{group{concat{text("c"), spaceLine, text("d")}}}}, 3, "ab c\n   d"},
		{"pad only when broken", group{concat{pad(2), text("a"), spaceLine, text("b")}}, 10, "a b"},
		{"line comment breaks its group", group{concat{text("a"), space, lineComment("-- c"), spaceLine, text("b")}}, 80, "a -- c\nb"},
		{"text after a line comment starts a line", concat{lineComment("-- c"), space, text(",")}, 80, "-- c\n,"},
		{"no trailing spaces", concat{text("a"), space, hardLine{}, nest{concat{hardLine{}, text("b")}}}, 10, "a\n\n    b"},
		{"fill hugs a parenthesis", concat{text("create"), fillGroup{nest{spaceLine}, group{concat{text("("), nest{concat{softLine, text("xxxxxxxx")}}, softLine, text(")")}}}}, 10, "create (\n    xxxxxxxx\n)"},
		{"fill wraps", concat{text("aaaa"), fillGroup{nest{spaceLine}, text("bbbb")}, fillGroup{nest{spaceLine}, text("cccc")}}, 9, "aaaa bbbb\n    cccc"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			p := &printer{width: tt.width, step: 4}
			if got := p.print(tt.d); got != tt.want {
				t.Errorf("print() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFlat(t *testing.T) {
	cases := []struct {
		name string
		d    doc
		want string
		ok   bool
	}{
		{"lines become spaces", concat{text("a"), nest{concat{spaceLine, text("b")}}, softLine, text("c")}, "a bc", true},
		{"pad left out", concat{text("a"), pad(3), space, text("b")}, "a b", true},
		{"hard line", concat{text("a"), hardLine{}, text("b")}, "a\nb", false},
		{"line comment", concat{text("a"), space, lineComment("-- c")}, "a -- c", false},
		{"text of several lines", verbatim("'a\nb'"), "'a\nb'", false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if got, ok := flat(tt.d); got != tt.want || ok != tt.ok {
				t.Errorf("flat() = %q, %v; want %q, %v", got, ok, tt.want, tt.ok)
			}
		})
	}
}
