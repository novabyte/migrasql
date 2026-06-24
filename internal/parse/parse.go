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

import (
	"fmt"
	"strings"
)

// Kind is the type of SQL statement which has been parsed.
type Kind int

const (
	KindUnknown Kind = iota
	KindAlter
	KindComment
	KindCreate
	KindDelete
	KindDo
	KindDrop
	KindGrant
	KindInsert
	KindSelect
	KindTruncate
	KindUpdate
	KindWith
)

func (k Kind) String() string {
	switch k {
	case KindAlter:
		return "ALTER"
	case KindComment:
		return "COMMENT"
	case KindCreate:
		return "CREATE"
	case KindDelete:
		return "DELETE"
	case KindDrop:
		return "DROP"
	case KindDo:
		return "DO"
	case KindGrant:
		return "GRANT"
	case KindInsert:
		return "INSERT"
	case KindSelect:
		return "SELECT"
	case KindTruncate:
		return "TRUNCATE"
	case KindUpdate:
		return "UPDATE"
	case KindWith:
		return "WITH"
	case KindUnknown:
		return "UNKNOWN"
	default:
		panic("unreachable")
	}
}

func kindOf(s string) Kind {
	switch strings.ToUpper(s) {
	case "ALTER":
		return KindAlter
	case "COMMENT":
		return KindComment
	case "CREATE":
		return KindCreate
	case "DELETE":
		return KindDelete
	case "DROP":
		return KindDrop
	case "DO":
		return KindDo
	case "GRANT":
		return KindGrant
	case "INSERT":
		return KindInsert
	case "SELECT":
		return KindSelect
	case "TRUNCATE":
		return KindTruncate
	case "UPDATE":
		return KindUpdate
	case "WITH":
		return KindWith
	default:
		return KindUnknown
	}
}

func kindTokenType(t TokenType) Kind {
	switch t {
	case Alter:
		return KindAlter
	case Comment:
		return KindComment
	case Create:
		return KindCreate
	case Delete:
		return KindDelete
	case Do:
		return KindDo
	case Drop:
		return KindDrop
	case Grant:
		return KindGrant
	case Insert:
		return KindInsert
	case Select:
		return KindSelect
	case Truncate:
		return KindTruncate
	case Update:
		return KindUpdate
	case With:
		return KindWith
	default:
		return KindUnknown
	}
}

// Statement is a SQL statement with any comment lines which precede it in
// source order.
type Statement struct {
	Kind     Kind
	Comments []Token
	Tokens   []Token
}

// Body returns the statement as its SQL text content.
func (s *Statement) Body() string {
	var buf strings.Builder
	for _, t := range s.Tokens {
		buf.WriteString(t.Val)
		buf.WriteRune(' ')
	}
	return buf.String()
}

// String returns the statement as its tokenized output.
func (s *Statement) String() string {
	var buf strings.Builder
	buf.WriteString(fmt.Sprintf("Statement{Kind: %s, Comments: %s}", s.Kind, s.Comments))
	for _, t := range s.Tokens {
		buf.WriteString(t.String())
		buf.WriteRune(' ')
	}
	return buf.String()
}

// Parse reads an input and parses it as SQL source into statements which carry
// any comment lines which immediately precede them in source order.
func Parse(input string) ([]Statement, error) {
	lexer := NewLexer(input)
	defer func() {
		for t := lexer.NextToken(); t.Type != EOF; {
		}
	}()

	statements := make([]Statement, 0)
	var (
		// Buffer
		comments []Token // precede the current statement
		tokens   []Token
	)
	flush := func() {
		kind := KindUnknown
		if len(tokens) > 0 {
			kind = kindOf(tokens[0].Val)
		}
		statements = append(statements, Statement{Kind: kind, Comments: comments, Tokens: tokens})
		comments, tokens = nil, nil
	}

	for {
		t := lexer.NextToken()
		switch t.Type {
		case EOF:
			if len(tokens) > 0 {
				flush()
			} else if len(comments) > 0 {
				statements = append(statements, Statement{Comments: comments})
			}
			return statements, nil
		case Error:
			return statements, fmt.Errorf("parse: %s", t.Val)
		case Comment:
			if len(tokens) == 0 {
				comments = append(comments, t)
			} else {
				tokens = append(tokens, t)
			}
		case Semicolon:
			if len(tokens) == 0 {
				return statements, fmt.Errorf("parse: unexpected ';' on line %d", t.Line)
			}
			flush()
		default:
			tokens = append(tokens, t)
		}
	}
}
