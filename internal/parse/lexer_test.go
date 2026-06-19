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
		if token.Type == EOF || token.Type == ERROR {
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
	if tokens[0].Type != COMMENT || tokens[0].Val != "/* block */" {
		t.Errorf("got %s, want COMMENT with val ' block '", tokens[0])
	}
	if tokens[1].Type != SELECT {
		t.Errorf("got %s, want SELECT", tokens[1])
	}
}

func TestIdent(t *testing.T) {
	tokens := lex("foo_bar")
	if len(tokens) < 1 {
		t.Errorf("got %d tokens, want 1", len(tokens))
	}
	if tokens[0].Type != IDENT || tokens[0].Val != "foo_bar" {
		t.Errorf("got %s, want IDENT with val 'foo_bar'", tokens[0])
	}
}

func TestKeywords(t *testing.T) {
	inputs := map[string]TokenType{
		"CREATE": CREATE,
		"DELETE": DELETE,
		"INSERT": INSERT,
		"SELECT": SELECT,
		"UPDATE": UPDATE,
		"create": CREATE,
		"delete": DELETE,
		"insert": INSERT,
		"select": SELECT,
		"update": UPDATE,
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
	if tokens[0].Type != COMMENT {
		t.Errorf("got %s, want COMMENT", tokens[0].Type)
	}
	if tokens[0].Val != " this is a comment" {
		t.Errorf("got %s, want val ' this is a comment'", tokens[0].Val)
	}
	if tokens[1].Type != SELECT {
		t.Errorf("got %s, want SELECT", tokens[1].Type)
	}
}

func TestOtherChar(t *testing.T) {
	tokens := lex(",")
	if len(tokens) < 1 {
		t.Errorf("got %d tokens, want 1", len(tokens))
	}
	if tokens[0].Type != OTHERCHAR {
		t.Errorf("got %s, want OTHERCHAR", tokens[0])
	}
}

func TestSemicolon(t *testing.T) {
	tokens := lex(";")
	if len(tokens) < 1 {
		t.Errorf("got %d tokens, want 1", len(tokens))
	}
	if tokens[0].Type != SEMICOLON {
		t.Errorf("got %s, want SEMICOLON", tokens[0])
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
		CREATE, IDENT, IDENT, IDENT, IDENT, IDENT, OTHERCHAR,
		IDENT, IDENT, IDENT, IDENT, OTHERCHAR,
		IDENT, IDENT, OTHERCHAR, IDENT, OTHERCHAR,
		OTHERCHAR, SEMICOLON,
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
	if tokens[0].Type != STRING || tokens[0].Val != "'hello world'" {
		t.Errorf("got %s, want STRING with val 'hello world'", tokens[0])
	}
}

func TestStringEscaped(t *testing.T) {
	tokens := lex("'hello world\\'s'")
	if len(tokens) < 1 {
		t.Errorf("got %d tokens, want 1", len(tokens))
	}
	if tokens[0].Type != STRING || tokens[0].Val != "'hello world\\'s'" {
		t.Errorf("got %s, want STRING", tokens[0])
	}
}
