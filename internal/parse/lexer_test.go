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
