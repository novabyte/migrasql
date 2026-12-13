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

package parse

import "testing"

func lex(input string) []Token {
	l := NewLexer(input)
	var tokens []Token
	for {
		token := l.NextToken()
		tokens = append(tokens, token)
		if token.Type == EOF || token.Type == Error {
			break
		}
	}
	return tokens
}

func TestBlockComment(t *testing.T) {
	tokens := lex("/* block */SELECT")
	if len(tokens) < 1 {
		t.Errorf("got %d tokens, want 1", len(tokens))
	}
	if tokens[0].Type != Comment || tokens[0].Val != "/* block */" {
		t.Errorf("got %s, want Comment with val ' block '", tokens[0])
	}
	if tokens[1].Type != Select {
		t.Errorf("got %s, want SELECT", tokens[1])
	}
}

func TestDollarQuote(t *testing.T) {
	inputs := map[string]string{
		`$$a;b$$`:             `$$a;b$$`,
		`$func$x;'y';z$func$`: `$func$x;'y';z$func$`,
		"$$ multi\nline $$":   "$$ multi\nline $$",
	}
	for input, want := range inputs {
		tokens := lex(input)
		if tokens[0].Type != String || tokens[0].Val != want {
			t.Errorf("got %s, want one String %q", tokens[0], want)
		}
		if tokens[len(tokens)-1].Type != EOF {
			t.Errorf("did not close cleanly, last token %s", tokens[len(tokens)-1])
		}
	}

	tokens := lex("$1")
	if tokens[0].Type != OtherChar || tokens[0].Val != "$" {
		t.Errorf("got %s, want OtherChar %s", tokens[0], "$")
	}
}

func TestEscapeString(t *testing.T) {
	inputs := map[string]string{
		`E'hello world\'s'`: `E'hello world\'s'`,
		`e'lower'`:          `e'lower'`,
		`E'semi;colon'`:     `E'semi;colon'`,
		`E'a''b'`:           `E'a''b'`,
	}
	for input, want := range inputs {
		tokens := lex(input)
		if tokens[0].Type != String || tokens[0].Val != want {
			t.Errorf("got %s, want one String %q", tokens[0], want)
		}
		if tokens[len(tokens)-1].Type != EOF {
			t.Errorf("did not close cleanly, last token %s", tokens[len(tokens)-1])
		}
	}
}

func TestIdent(t *testing.T) {
	tokens := lex("foo_bar")
	if len(tokens) < 1 {
		t.Errorf("got %d tokens, want 1", len(tokens))
	}
	if tokens[0].Type != Ident || tokens[0].Val != "foo_bar" {
		t.Errorf("got %s, want Ident with val 'foo_bar'", tokens[0])
	}
}

func TestKeywords(t *testing.T) {
	inputs := map[string]TokenType{
		"ALTER":    Alter,
		"CREATE":   Create,
		"DELETE":   Delete,
		"DO":       Do,
		"DROP":     Drop,
		"GRANT":    Grant,
		"INSERT":   Insert,
		"SELECT":   Select,
		"TRUNCATE": Truncate,
		"UPDATE":   Update,
		"WITH":     With,

		"alter":    Alter,
		"create":   Create,
		"delete":   Delete,
		"do":       Do,
		"drop":     Drop,
		"grant":    Grant,
		"insert":   Insert,
		"select":   Select,
		"truncate": Truncate,
		"update":   Update,
		"with":     With,
	}
	for input, want := range inputs {
		tokens := lex(input)
		if len(tokens) < 1 {
			t.Errorf("got %d tokens, want 1", len(tokens))
		}
		if tokens[0].Type != want {
			t.Errorf("got %s, want %s", tokens[0], want)
		}
	}
}

func TestLineComment(t *testing.T) {
	tokens := lex("-- this is a comment\nSELECT")
	if len(tokens) < 2 {
		t.Errorf("got %d tokens, want 2", len(tokens))
	}
	if tokens[0].Type != Comment {
		t.Errorf("got %s, want Comment", tokens[0].Type)
	}
	if tokens[0].Val != " this is a comment" {
		t.Errorf("got %s, want val ' this is a comment'", tokens[0].Val)
	}
	if tokens[1].Type != Select {
		t.Errorf("got %s, want SELECT", tokens[1].Type)
	}
}

func TestNestedBlockComment(t *testing.T) {
	tokens := lex("/* a /* b */ c */SELECT")
	if tokens[0].Type != Comment || tokens[0].Val != "/* a /* b */ c */" {
		t.Errorf("got %s, want one Comment", tokens[0])
	}
	if tokens[1].Type != Select {
		t.Errorf("got %s, want Select", tokens[1])
	}
}

func TestOtherChar(t *testing.T) {
	tokens := lex(",")
	if len(tokens) < 1 {
		t.Errorf("got %d tokens, want 1", len(tokens))
	}
	if tokens[0].Type != OtherChar {
		t.Errorf("got %s, want OtherChar", tokens[0])
	}
}

func TestQuotedIdent(t *testing.T) {
	inputs := map[string]string{
		`"col"`:        `"col"`,
		`"weird;name"`: `"weird;name"`,
		`"a--b"`:       `"a--b"`,
		`"a""b"`:       `"a""b"`,
	}
	for input, want := range inputs {
		tokens := lex(input)
		if tokens[0].Type != Ident || tokens[0].Val != want {
			t.Errorf("got %s, want one Ident %q", tokens[0], want)
		}
		if tokens[len(tokens)-1].Type != EOF {
			t.Errorf("did not close cleanly, last token %s", tokens[len(tokens)-1])
		}
	}
}

func TestSemicolon(t *testing.T) {
	tokens := lex(";")
	if len(tokens) < 1 {
		t.Errorf("got %d tokens, want 1", len(tokens))
	}
	if tokens[0].Type != Semicolon {
		t.Errorf("got %s, want Semicolon", tokens[0])
	}
}

func TestStatement(t *testing.T) {
	sql := `
CREATE TABLE IF NOT EXISTS users (
	id UUID NOT NULL,

	PRIMARY KEY (id)
);
`
	tokens := lex(sql)
	wants := []TokenType{
		Create, Ident, Ident, Ident, Ident, Ident, OtherChar,
		Ident, Ident, Ident, Ident, OtherChar,
		Ident, Ident, OtherChar, Ident, OtherChar,
		OtherChar, Semicolon,
	}
	for i, want := range wants {
		if tokens[i].Type != want {
			t.Errorf("got %s, want %s", tokens[i], want)
		}
	}
}

func TestString(t *testing.T) {
	tokens := lex("'hello world'")
	if len(tokens) < 1 {
		t.Errorf("got %d tokens, want 1", len(tokens))
	}
	if tokens[0].Type != String || tokens[0].Val != "'hello world'" {
		t.Errorf("got %s, want String with val 'hello world'", tokens[0])
	}
}

func TestStringEscaped(t *testing.T) {
	tokens := lex("'hello world''s'")
	if len(tokens) < 1 {
		t.Errorf("got %d tokens, want 1", len(tokens))
	}
	if tokens[0].Type != String || tokens[0].Val != "'hello world''s'" {
		t.Errorf("got %s, want a single STRING token", tokens[0])
	}
	if tokens[1].Type != EOF {
		t.Errorf("got %s, want EOF after the string", tokens[1])
	}
}

func TestStringLiteralBackslash(t *testing.T) {
	inputs := map[string]string{
		`'C:\temp'`: `'C:\temp'`,
		`'\'`:       `'\'`,
		`'a\b\c'`:   `'a\b\c'`,
	}
	for input, want := range inputs {
		tokens := lex(input)
		if tokens[0].Type != String || tokens[0].Val != want {
			t.Errorf("got %s, want one String %q", tokens[0], want)
		}
		if tokens[len(tokens)-1].Type != EOF {
			t.Errorf("did not close cleanly, last token %s", tokens[len(tokens)-1])
		}
	}
}

func TestUnclosed(t *testing.T) {
	inputs := []string{
		`'abc`,
		`E'abc`,
		`"abc`,
		`$$abc`,
		`$a$b`,
		`SELECT $tag$x`,
		`/* abc`,
		`/* a /* b */`,
	}
	for _, input := range inputs {
		tokens := lex(input)
		if last := tokens[len(tokens)-1]; last.Type != Error {
			t.Errorf("last token %s, want Error", last)
		}
	}
}

func TestGap(t *testing.T) {
	tokens := lex("a b\n\tc/* x */d -- y\ne;f")
	wants := []struct {
		val string
		gap Gap
	}{
		{"a", GapNone},
		{"b", GapSpace},
		{"c", GapNewline},
		{"/* x */", GapNone},
		{"d", GapSpace},
		{" y", GapSpace},
		{"e", GapNewline},
		{";", GapNone},
		{"f", GapNone},
		{"", GapNone},
	}
	if len(tokens) != len(wants) {
		t.Fatalf("got %d tokens, want %d: %v", len(tokens), len(wants), tokens)
	}
	for i, want := range wants {
		if tokens[i].Val != want.val || tokens[i].Gap != want.gap {
			t.Errorf("token %d: got %s with gap %d, want %q with gap %d", i, tokens[i], tokens[i].Gap, want.val, want.gap)
		}
	}
}

func TestHashComment(t *testing.T) {
	comments := map[string]string{
		"# note\nSELECT":    " note",
		"#\nSELECT":         "",
		"#":                 "",
		"  \t# indented":    " indented",
		"SELECT\n# x\n1":    " x",
		"# don't; split it": " don't; split it",
	}
	for input, want := range comments {
		var found bool
		for _, token := range lex(input) {
			if token.Type == Error {
				t.Errorf("lex(%q): %s", input, token)
			}
			if token.Type == Comment {
				found = true
				if token.Val != want {
					t.Errorf("lex(%q): got comment %q, want %q", input, token.Val, want)
				}
			}
		}
		if !found {
			t.Errorf("lex(%q): got no Comment, want %q", input, want)
		}
	}

	notComments := []string{
		"SELECT 5 # 3",
		"SELECT data #>> '{a}'",
		"SELECT data\n#>> '{a}'",
		"SELECT data\n#- '{a}'",
		"#tmp",
		"INSERT INTO\n#tmp VALUES (1)",
	}
	for _, input := range notComments {
		for _, token := range lex(input) {
			if token.Type == Comment {
				t.Errorf("lex(%q): got %s, want no Comment", input, token)
			}
		}
	}
}

func TestHintComment(t *testing.T) {
	inputs := map[string]TokenType{
		"/*!40101 SET NAMES utf8mb4 */": Hint,
		"/*! STRAIGHT_JOIN */":          Hint,
		"/*+ INDEX(t idx) */":           Hint,
		"/* ! not a hint */":            Comment,
		"/* + not a hint */":            Comment,
		"/**/":                          Comment,
	}
	for input, want := range inputs {
		tokens := lex(input)
		if tokens[0].Type != want || tokens[0].Val != input {
			t.Errorf("got %s, want %s with val %q", tokens[0], want, input)
		}
	}
}

func TestIdentDollar(t *testing.T) {
	type tok struct {
		typ TokenType
		val string
	}
	cases := []struct {
		name  string
		input string
		want  []tok
	}{
		{
			name:  "dollar inside identifier",
			input: "a$b$",
			want:  []tok{{Ident, "a$b$"}},
		}, {
			name:  "dollar ends identifier",
			input: "SELECT a$ FROM t",
			want:  []tok{{Select, "SELECT"}, {Ident, "a$"}, {Ident, "FROM"}, {Ident, "t"}},
		}, {
			name:  "dollar and digit inside identifier",
			input: "x$1",
			want:  []tok{{Ident, "x$1"}},
		}, {
			name:  "keyword followed by dollar is an identifier",
			input: "select$x",
			want:  []tok{{Ident, "select$x"}},
		}, {
			name:  "positional parameter",
			input: "x = $1",
			want:  []tok{{Ident, "x"}, {OtherChar, "="}, {OtherChar, "$"}, {OtherChar, "1"}},
		}, {
			name:  "parameter directly after operator",
			input: "x=$1",
			want:  []tok{{Ident, "x"}, {OtherChar, "="}, {OtherChar, "$"}, {OtherChar, "1"}},
		}, {
			name:  "empty dollar tag",
			input: "SELECT $$a$$",
			want:  []tok{{Select, "SELECT"}, {String, "$$a$$"}},
		}, {
			name:  "named dollar tag",
			input: "$tag$a$b$tag$",
			want:  []tok{{String, "$tag$a$b$tag$"}},
		}, {
			name:  "dollar tag stops at the next dollar",
			input: "$a$b$a$",
			want:  []tok{{String, "$a$b$a$"}},
		}, {
			name:  "dollar quote after space",
			input: "AS $f$ x $f$",
			want:  []tok{{Ident, "AS"}, {String, "$f$ x $f$"}},
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			tokens := lex(tt.input)
			if last := tokens[len(tokens)-1]; last.Type != EOF {
				t.Fatalf("lex(%q): last token %s, want EOF", tt.input, last)
			}
			tokens = tokens[:len(tokens)-1]
			if len(tokens) != len(tt.want) {
				t.Fatalf("lex(%q): got %d tokens %v, want %d", tt.input, len(tokens), tokens, len(tt.want))
			}
			for i, want := range tt.want {
				if tokens[i].Type != want.typ || tokens[i].Val != want.val {
					t.Errorf("token %d: got %s, want %s %q", i, tokens[i], want.typ, want.val)
				}
			}
		})
	}
}

func TestInvalidUTF8(t *testing.T) {
	cases := []struct {
		input string
		want  []Token
	}{
		{"a\xffb", []Token{{Type: Ident, Val: "a\xffb"}}},
		{",\xff,", []Token{{Type: OtherChar, Val: ","}, {Type: Ident, Val: "\xff"}, {Type: OtherChar, Val: ","}}},
		{"x \xe2\x82", []Token{{Type: Ident, Val: "x"}, {Type: Ident, Val: "\xe2\x82"}}},
	}
	for _, tt := range cases {
		tokens := lex(tt.input)
		if last := tokens[len(tokens)-1]; last.Type != EOF {
			t.Fatalf("lex(%q): last token %s, want EOF", tt.input, last)
		}
		tokens = tokens[:len(tokens)-1]
		if len(tokens) != len(tt.want) {
			t.Fatalf("lex(%q): got %v, want %v", tt.input, tokens, tt.want)
		}
		for i, want := range tt.want {
			if tokens[i].Type != want.Type || tokens[i].Val != want.Val {
				t.Errorf("lex(%q) token %d: got %s, want %s %q unchanged", tt.input, i, tokens[i], want.Type, want.Val)
			}
		}
	}
}

func TestNonASCIIIdent(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  []Token
	}{
		{
			name:  "accented name",
			input: "SET éend = 1",
			want:  []Token{{Type: Ident, Val: "SET"}, {Type: Ident, Val: "éend"}, {Type: OtherChar, Val: "="}, {Type: OtherChar, Val: "1"}},
		}, {
			name:  "name of other scripts",
			input: "日本語_1 x",
			want:  []Token{{Type: Ident, Val: "日本語_1"}, {Type: Ident, Val: "x"}},
		}, {
			name:  "non-ascii after ascii",
			input: "café",
			want:  []Token{{Type: Ident, Val: "café"}},
		}, {
			name:  "non-ascii dollar quote tag",
			input: "$é$ ; $é$",
			want:  []Token{{Type: String, Val: "$é$ ; $é$"}},
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			tokens := lex(tt.input)
			if last := tokens[len(tokens)-1]; last.Type != EOF {
				t.Fatalf("lex(%q): last token %s, want EOF", tt.input, last)
			}
			tokens = tokens[:len(tokens)-1]
			if len(tokens) != len(tt.want) {
				t.Fatalf("lex(%q): got %v, want %v", tt.input, tokens, tt.want)
			}
			for i, want := range tt.want {
				if tokens[i].Type != want.Type || tokens[i].Val != want.Val {
					t.Errorf("token %d: got %s, want %s %q", i, tokens[i], want.Type, want.Val)
				}
			}
		})
	}
}

func TestByteOrderMark(t *testing.T) {
	tokens := lex("\ufeff-- +migrate Up\nSELECT \ufeff")
	want := []Token{
		{Line: 1, Type: Comment, Val: " +migrate Up"},
		{Line: 2, Type: Select, Val: "SELECT", Gap: GapNewline},
		{Line: 2, Type: Ident, Val: "\ufeff", Gap: GapSpace},
		{Line: 2, Type: EOF},
	}
	if len(tokens) != len(want) {
		t.Fatalf("got %v, want %v", tokens, want)
	}
	for i := range want {
		if tokens[i] != want[i] {
			t.Errorf("token %d: got %s gap %d, want %s gap %d", i, tokens[i], tokens[i].Gap, want[i], want[i].Gap)
		}
	}
}

func TestWhitespace(t *testing.T) {
	cases := []struct {
		input string
		gap   Gap
	}{
		{"a b", GapSpace},
		{"a\tb", GapSpace},
		{"a\fb", GapSpace},
		{"a\vb", GapSpace},
		{"a\nb", GapNewline},
		{"a\r\nb", GapNewline},
		{"a\rb", GapNewline},
	}
	for _, tt := range cases {
		tokens := lex(tt.input)
		if len(tokens) != 3 || tokens[0].Val != "a" || tokens[1].Val != "b" || tokens[2].Type != EOF {
			t.Errorf("lex(%q): got %v, want a, b and EOF", tt.input, tokens)
			continue
		}
		if tokens[1].Gap != tt.gap {
			t.Errorf("lex(%q): got gap %d, want %d", tt.input, tokens[1].Gap, tt.gap)
		}
	}
}

func TestLineCommentEnds(t *testing.T) {
	cases := map[string]string{
		"-- c\nSELECT":   " c",
		"-- c\r\nSELECT": " c",
		"-- c\rSELECT":   " c",
		"# c\rSELECT":    " c",
	}
	for input, want := range cases {
		tokens := lex(input)
		if len(tokens) != 3 || tokens[0].Type != Comment || tokens[0].Val != want || tokens[1].Type != Select {
			t.Errorf("lex(%q): got %v, want comment %q then SELECT", input, tokens, want)
		}
	}
}

func TestPsqlCommand(t *testing.T) {
	errors := map[string]string{
		"\\set ON_ERROR_STOP on\nSELECT 1;": "psql meta-command \\set on line 1 is not supported, migrations are sent to the database as SQL",
		"SELECT 1;\n  \\connect db":         "psql meta-command \\connect on line 2 is not supported, migrations are sent to the database as SQL",
		"SELECT 1;\n\\c db":                 "psql meta-command \\c on line 2 is not supported, migrations are sent to the database as SQL",
		"-- x\n\\gexec":                     "psql meta-command \\gexec on line 2 is not supported, migrations are sent to the database as SQL",
	}
	for input, want := range errors {
		tokens := lex(input)
		last := tokens[len(tokens)-1]
		if last.Type != Error || last.Val != want {
			t.Errorf("lex(%q): last token %s, want Error %q", input, last, want)
		}
	}

	notCommands := []string{
		"SELECT 1 \\set",
		"INSERT INTO t VALUES (1,\n\\N)",
		"\\. done",
		"\\\\",
		"SELECT '\n\\set'",
		"/*\n\\set */",
	}
	for _, input := range notCommands {
		for _, token := range lex(input) {
			if token.Type == Error {
				t.Errorf("lex(%q): got %s, want no error", input, token)
			}
		}
	}
}

func TestUnclosedLine(t *testing.T) {
	cases := map[string]string{
		"SELECT\n'abc\n\n":         "unclosed string starting on line 2",
		"SELECT\n\nE'abc\n":        "unclosed string starting on line 3",
		"SELECT \"abc\n":           "unclosed quoted identifier starting on line 1",
		"SELECT 1;\n$tag$ x\n y\n": "unclosed dollar-quoted string starting on line 2",
		"SELECT 1;\n\n/* a\n":      "unclosed block comment starting on line 3",
	}
	for input, want := range cases {
		tokens := lex(input)
		last := tokens[len(tokens)-1]
		if last.Type != Error || last.Val != want {
			t.Errorf("lex(%q): last token %s, want Error %q", input, last, want)
		}
	}
}
