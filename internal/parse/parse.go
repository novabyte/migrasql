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
	"unicode"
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

// Body returns the statement as compacted SQL text for execution. Comments are
// dropped, except Hint comments which the database reads, and any whitespace
// or comments between two tokens collapse to a single space. A newline is kept
// between two string constants because Postgres concatenates string constants
// which are separated by a newline. Tokens which are adjacent in the source
// stay adjacent.
func (s *Statement) Body() string {
	var (
		buf  strings.Builder
		prev *Token
	)
	for i := range s.Tokens {
		t := &s.Tokens[i]
		if t.Type == Comment {
			continue
		}
		if prev != nil {
			switch {
			case t.Gap == GapNewline && prev.Type == String && t.Type == String:
				buf.WriteByte('\n')
			case t.Gap != GapNone:
				buf.WriteByte(' ')
			}
		}
		buf.WriteString(t.Val)
		prev = t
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
// any comment lines which immediately precede them in source order. Comments
// which precede a statement are validated as migration directives.
func Parse(input string) ([]Statement, error) {
	lexer := NewLexer(input)
	defer func() {
		for lexer.NextToken().Type != EOF {
		}
	}()

	statements := make([]Statement, 0)
	var (
		comments []Token // only comments before the first token; later comments are carried in tokens
		tokens   []Token
	)
	flush := func() {
		kind := KindUnknown
		for _, t := range tokens {
			if t.Type != Hint {
				kind = kindOf(t.Val)
				break
			}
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
				if _, _, _, _, err := ParseDirective(t.Val); err != nil {
					return statements, fmt.Errorf("%w on line %d", err, t.Line)
				}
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

const (
	directiveMarker        = "+migrate"
	directiveUp            = "Up"
	directiveDown          = "Down"
	directiveNoTransaction = "notransaction"
)

// ParseDirective reads a comment and parses it as a migration directive of the
// form "+migrate Up|Down [notransaction] [text...]". The comment may be a line
// comment with or without its leading "--" or "#" (the lexer strips it), or a
// block comment including its "/*" and "*/" delimiters.
//
// The directive is returned as "Up" or "Down", and remainder holds any text
// after it. If the comment is not a directive, skipped is true and remainder
// holds the trimmed comment text. A comment which starts with "+migrate" but
// is malformed returns an error.
func ParseDirective(comment string) (directive, remainder string, notransaction, skipped bool, err error) {
	input := comment
	switch {
	case strings.HasPrefix(input, "/*"):
		input = strings.TrimSuffix(input[len("/*"):], "*/")
	case strings.HasPrefix(input, "--"):
		input = input[len("--"):]
	case strings.HasPrefix(input, "#"):
		input = input[len("#"):]
	}
	input = strings.TrimSpace(input)

	marker, rest := nextField(input)
	if marker != directiveMarker {
		return "", input, false, true, nil
	}

	direction, rest := nextField(rest)
	switch {
	case direction == "":
		return "", "", false, false, fmt.Errorf("parse: missing direction after %q", directiveMarker)
	case strings.EqualFold(direction, directiveUp):
		directive = directiveUp
	case strings.EqualFold(direction, directiveDown):
		directive = directiveDown
	default:
		return "", "", false, false, fmt.Errorf("parse: unknown direction %q after %q, want %q or %q", direction, directiveMarker, directiveUp, directiveDown)
	}

	if option, optionRest := nextField(rest); strings.EqualFold(option, directiveNoTransaction) {
		notransaction = true
		rest = optionRest
	}
	return directive, strings.TrimSpace(rest), notransaction, false, nil
}

func nextField(s string) (field, rest string) {
	s = strings.TrimLeftFunc(s, unicode.IsSpace)
	if i := strings.IndexFunc(s, unicode.IsSpace); i >= 0 {
		return s[:i], s[i:]
	}
	return s, ""
}
