// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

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

// TestLex checks the type and value of each token. The final EOF token is not
// listed, and an input which fails to lex ends with its Error token.
func TestLex(t *testing.T) {
	const psqlError = " is not supported, migrations are sent to the database as SQL"
	cases := []struct {
		name  string
		input string
		want  []Token
	}{
		{
			name:  "standard strings",
			input: `'it''s' 'C:\temp' '\'`,
			want:  []Token{{Type: String, Val: `'it''s'`}, {Type: String, Val: `'C:\temp'`}, {Type: String, Val: `'\'`}},
		}, {
			name:  "escape strings",
			input: `E'it\'s' e'a''b;c'`,
			want:  []Token{{Type: String, Val: `E'it\'s'`}, {Type: String, Val: `e'a''b;c'`}},
		}, {
			name:  "double-quoted identifiers",
			input: `"a;b" "c--d" "e""f"`,
			want:  []Token{{Type: Ident, Val: `"a;b"`}, {Type: Ident, Val: `"c--d"`}, {Type: Ident, Val: `"e""f"`}},
		}, {
			name:  "backtick identifiers",
			input: "`a;b` `c--d` `e``f` `it's` `/*x` `my  table`",
			want: []Token{
				{Type: Ident, Val: "`a;b`"}, {Type: Ident, Val: "`c--d`"}, {Type: Ident, Val: "`e``f`"},
				{Type: Ident, Val: "`it's`"}, {Type: Ident, Val: "`/*x`"}, {Type: Ident, Val: "`my  table`"},
			},
		}, {
			name:  "backtick identifier between words",
			input: "a`b`c",
			want:  []Token{{Type: Ident, Val: "a"}, {Type: Ident, Val: "`b`"}, {Type: Ident, Val: "c"}},
		}, {
			name:  "dollar quotes",
			input: "$$a;b$$ $f$x;'y';z$f$ $tag$a$b$tag$ $a$b$a$ $$ multi\nline $$",
			want: []Token{
				{Type: String, Val: "$$a;b$$"}, {Type: String, Val: "$f$x;'y';z$f$"}, {Type: String, Val: "$tag$a$b$tag$"},
				{Type: String, Val: "$a$b$a$"}, {Type: String, Val: "$$ multi\nline $$"},
			},
		}, {
			name:  "non-ascii dollar quote tag",
			input: "$é$ ; $é$;",
			want:  []Token{{Type: String, Val: "$é$ ; $é$"}, {Type: Semicolon, Val: ";"}},
		}, {
			name:  "dollar inside identifiers",
			input: "a$b$ x$1 a$",
			want:  []Token{{Type: Ident, Val: "a$b$"}, {Type: Ident, Val: "x$1"}, {Type: Ident, Val: "a$"}},
		}, {
			name:  "positional parameters",
			input: "x=$1 $2",
			want: []Token{
				{Type: Ident, Val: "x"}, {Type: OtherChar, Val: "="}, {Type: OtherChar, Val: "$"}, {Type: OtherChar, Val: "1"},
				{Type: OtherChar, Val: "$"}, {Type: OtherChar, Val: "2"},
			},
		}, {
			name:  "line comments end at any line ending",
			input: "-- a\r\n-- b\r-- c\nx -- d",
			want: []Token{
				{Type: Comment, Val: " a"}, {Type: Comment, Val: " b"}, {Type: Comment, Val: " c"}, {Type: Ident, Val: "x"},
				{Type: Comment, Val: " d"},
			},
		}, {
			name:  "hash comments at the start of a line",
			input: "# note\r\n#\n  \t# it's; indented\n#\r# after a carriage return\rx",
			want: []Token{
				{Type: Comment, Val: " note"}, {Type: Comment, Val: ""}, {Type: Comment, Val: " it's; indented"},
				{Type: Comment, Val: ""}, {Type: Comment, Val: " after a carriage return"}, {Type: Ident, Val: "x"},
			},
		}, {
			name:  "hash operators",
			input: "SELECT 5 # 3, d\n#>> '{a}'\n#tmp",
			want: []Token{
				{Type: Ident, Val: "SELECT"}, {Type: OtherChar, Val: "5"}, {Type: OtherChar, Val: "#"}, {Type: OtherChar, Val: "3"},
				{Type: OtherChar, Val: ","}, {Type: Ident, Val: "d"}, {Type: OtherChar, Val: "#"}, {Type: OtherChar, Val: ">"},
				{Type: OtherChar, Val: ">"}, {Type: String, Val: "'{a}'"}, {Type: OtherChar, Val: "#"}, {Type: Ident, Val: "tmp"},
			},
		}, {
			name:  "nested block comment",
			input: "/* a /* b */ c */x",
			want:  []Token{{Type: Comment, Val: "/* a /* b */ c */"}, {Type: Ident, Val: "x"}},
		}, {
			name:  "hints",
			input: "/*!40101 SET */ /*+ INDEX(t idx) */ /*M!100301 PAGE_COMPRESSED=1 */ /* ! no */ /* + no */ /*m! no */ /**/",
			want: []Token{
				{Type: Hint, Val: "/*!40101 SET */"}, {Type: Hint, Val: "/*+ INDEX(t idx) */"}, {Type: Hint, Val: "/*M!100301 PAGE_COMPRESSED=1 */"},
				{Type: Comment, Val: "/* ! no */"}, {Type: Comment, Val: "/* + no */"}, {Type: Comment, Val: "/*m! no */"}, {Type: Comment, Val: "/**/"},
			},
		}, {
			name:  "directive block comment is not a hint",
			input: "/*+migrate Down*/ /*+migrate Up notransaction */ /*+ migrate */",
			want: []Token{
				{Type: Comment, Val: "/*+migrate Down*/"}, {Type: Comment, Val: "/*+migrate Up notransaction */"},
				{Type: Hint, Val: "/*+ migrate */"},
			},
		}, {
			name:  "directive block comment in any case is not a hint",
			input: "/*+Migrate Down*/ /*+MIGRATE up*/ /*+Migrat */",
			want: []Token{
				{Type: Comment, Val: "/*+Migrate Down*/"}, {Type: Comment, Val: "/*+MIGRATE up*/"},
				{Type: Hint, Val: "/*+Migrat */"},
			},
		}, {
			name:  "words",
			input: "foo_bar café 日本語_1 éend",
			want:  []Token{{Type: Ident, Val: "foo_bar"}, {Type: Ident, Val: "café"}, {Type: Ident, Val: "日本語_1"}, {Type: Ident, Val: "éend"}},
		}, {
			name:  "invalid utf-8 is kept",
			input: "a\xffb ,\xff, x \xe2\x82",
			want: []Token{
				{Type: Ident, Val: "a\xffb"}, {Type: OtherChar, Val: ","}, {Type: Ident, Val: "\xff"}, {Type: OtherChar, Val: ","},
				{Type: Ident, Val: "x"}, {Type: Ident, Val: "\xe2\x82"},
			},
		}, {
			name:  "backslashes which are not psql meta-commands",
			input: "SELECT 1 \\set\n\\N\n\\. '\n\\set' /*\n\\set */",
			want: []Token{
				{Type: Ident, Val: "SELECT"}, {Type: OtherChar, Val: "1"}, {Type: OtherChar, Val: "\\"}, {Type: Ident, Val: "set"},
				{Type: OtherChar, Val: "\\"}, {Type: Ident, Val: "N"}, {Type: OtherChar, Val: "\\"}, {Type: OtherChar, Val: "."},
				{Type: String, Val: "'\n\\set'"}, {Type: Comment, Val: "/*\n\\set */"},
			},
		}, {
			name:  "psql meta-command",
			input: "SELECT 1;\n  \\connect db",
			want: []Token{
				{Type: Ident, Val: "SELECT"}, {Type: OtherChar, Val: "1"}, {Type: Semicolon, Val: ";"},
				{Type: Error, Val: "psql meta-command \\connect on line 2" + psqlError},
			},
		}, {
			name:  "psql meta-command after a comment",
			input: "-- x\n\\c db",
			want:  []Token{{Type: Comment, Val: " x"}, {Type: Error, Val: "psql meta-command \\c on line 2" + psqlError}},
		}, {
			name:  "unclosed string",
			input: "SELECT\n'abc\n\n",
			want:  []Token{{Type: Ident, Val: "SELECT"}, {Type: Error, Val: "unclosed string starting on line 2"}},
		}, {
			name:  "unclosed escape string",
			input: "SELECT\n\nE'abc\\'\n",
			want:  []Token{{Type: Ident, Val: "SELECT"}, {Type: Error, Val: "unclosed string starting on line 3"}},
		}, {
			name:  "unclosed quoted identifier",
			input: "SELECT \"abc\n",
			want:  []Token{{Type: Ident, Val: "SELECT"}, {Type: Error, Val: "unclosed quoted identifier starting on line 1"}},
		}, {
			name:  "unclosed backtick identifier",
			input: "SELECT\n`a``",
			want:  []Token{{Type: Ident, Val: "SELECT"}, {Type: Error, Val: "unclosed quoted identifier starting on line 2"}},
		}, {
			name:  "unclosed dollar quote",
			input: "SELECT 1;\n$tag$ x\n y\n",
			want: []Token{
				{Type: Ident, Val: "SELECT"}, {Type: OtherChar, Val: "1"}, {Type: Semicolon, Val: ";"},
				{Type: Error, Val: "unclosed dollar-quoted string starting on line 2"},
			},
		}, {
			name:  "unclosed nested block comment",
			input: "SELECT 1;\n\n/* a /* b */\n",
			want: []Token{
				{Type: Ident, Val: "SELECT"}, {Type: OtherChar, Val: "1"}, {Type: Semicolon, Val: ";"},
				{Type: Error, Val: "unclosed block comment starting on line 3"},
			},
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			tokens := lex(tt.input)
			if last := tokens[len(tokens)-1]; last.Type == EOF {
				tokens = tokens[:len(tokens)-1]
			}
			if len(tokens) != len(tt.want) {
				t.Fatalf("lex(%q): got %d tokens %v, want %d %v", tt.input, len(tokens), tokens, len(tt.want), tt.want)
			}
			for i, want := range tt.want {
				if tokens[i].Type != want.Type || tokens[i].Val != want.Val {
					t.Errorf("token %d: got %s %q, want %s %q", i, tokens[i].Type, tokens[i].Val, want.Type, want.Val)
				}
			}
		})
	}
}

// TestGap checks every field of each token, including its offsets and the
// final EOF.
func TestGap(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  []Token
	}{
		{
			name:  "whitespace and comments",
			input: "a b\n\tc/* x */d -- y\ne;f",
			want: []Token{
				{Line: 1, Type: Ident, Val: "a", Start: 0, End: 1},
				{Line: 1, Type: Ident, Val: "b", Gap: GapSpace, Start: 2, End: 3},
				{Line: 2, Type: Ident, Val: "c", Gap: GapNewline, Start: 5, End: 6},
				{Line: 2, Type: Comment, Val: "/* x */", Start: 6, End: 13},
				{Line: 2, Type: Ident, Val: "d", Gap: GapSpace, Start: 13, End: 14},
				{Line: 2, Type: Comment, Val: " y", Gap: GapSpace, Start: 15, End: 19},
				{Line: 3, Type: Ident, Val: "e", Gap: GapNewline, Start: 20, End: 21},
				{Line: 3, Type: Semicolon, Val: ";", Start: 21, End: 22},
				{Line: 3, Type: Ident, Val: "f", Start: 22, End: 23},
				{Line: 3, Type: EOF, Start: 23, End: 23},
			},
		}, {
			name:  "whitespace characters",
			input: "a b\tc\fd\ve\nf\r\ng\rh",
			want: []Token{
				{Line: 1, Type: Ident, Val: "a", Start: 0, End: 1},
				{Line: 1, Type: Ident, Val: "b", Gap: GapSpace, Start: 2, End: 3},
				{Line: 1, Type: Ident, Val: "c", Gap: GapSpace, Start: 4, End: 5},
				{Line: 1, Type: Ident, Val: "d", Gap: GapSpace, Start: 6, End: 7},
				{Line: 1, Type: Ident, Val: "e", Gap: GapSpace, Start: 8, End: 9},
				{Line: 2, Type: Ident, Val: "f", Gap: GapNewline, Start: 10, End: 11},
				{Line: 3, Type: Ident, Val: "g", Gap: GapNewline, Start: 13, End: 14},
				{Line: 3, Type: Ident, Val: "h", Gap: GapNewline, Start: 15, End: 16},
				{Line: 3, Type: EOF, Start: 16, End: 16},
			},
		}, {
			name:  "byte order mark is skipped only at the start",
			input: "\ufeff-- +migrate Up\nSELECT \ufeff",
			want: []Token{
				{Line: 1, Type: Comment, Val: " +migrate Up", Start: 3, End: 17},
				{Line: 2, Type: Ident, Val: "SELECT", Gap: GapNewline, Start: 18, End: 24},
				{Line: 2, Type: Ident, Val: "\ufeff", Gap: GapSpace, Start: 25, End: 28},
				{Line: 2, Type: EOF, Start: 28, End: 28},
			},
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			tokens := lex(tt.input)
			if len(tokens) != len(tt.want) {
				t.Fatalf("lex(%q): got %v, want %v", tt.input, tokens, tt.want)
			}
			for i, want := range tt.want {
				if tokens[i] != want {
					t.Errorf("token %d: got %s gap %d, want %s gap %d", i, tokens[i], tokens[i].Gap, want, want.Gap)
				}
			}
		})
	}
}

func TestNextTokenAfterEnd(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{name: "after EOF", input: "SELECT 1"},
		{name: "after an error", input: "SELECT 'abc"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			l := NewLexer(tt.input)
			for typ := l.NextToken().Type; typ != EOF && typ != Error; typ = l.NextToken().Type {
			}
			for range 3 {
				if token := l.NextToken(); token.Type != EOF || token.Start != len(tt.input) || token.End != len(tt.input) {
					t.Fatalf("got %s at %d-%d, want EOF at %d", token, token.Start, token.End, len(tt.input))
				}
			}
		})
	}
}
