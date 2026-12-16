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
//
// Statements are split on ';', except inside parentheses, as psql does, and
// inside the BEGIN ... END and CASE ... END blocks of a routine body (CREATE
// TRIGGER, PROCEDURE, FUNCTION or EVENT, or a MariaDB BEGIN NOT ATOMIC
// block), where the inner ';' tokens stay part of the statement. COPY ... FROM
// STDIN is an error because the data rows which follow it are not SQL, and so
// is a psql meta-command such as \set at the start of a line.
func Parse(input string) ([]Statement, error) {
	lexer := NewLexer(input)
	statements := make([]Statement, 0)
	var (
		comments []Token // only comments before the first token; later comments are carried in tokens
		tokens   []Token
		parens   []int // line of each open '(', innermost last
		blocks   blockTracker
	)
	flush := func() error {
		if line, ok := copyFromStdin(tokens); ok {
			return fmt.Errorf("parse: COPY ... FROM STDIN on line %d is not supported, its data rows are not SQL", line)
		}
		kind := KindUnknown
		for _, t := range tokens {
			if t.Type != Hint {
				kind = kindOf(t.Val)
				break
			}
		}
		statements = append(statements, Statement{Kind: kind, Comments: comments, Tokens: tokens})
		comments, tokens, parens, blocks = nil, nil, nil, blockTracker{}
		return nil
	}

	for {
		t := lexer.NextToken()
		switch t.Type {
		case EOF:
			if len(tokens) > 0 {
				if len(parens) > 0 {
					return statements, fmt.Errorf("parse: unclosed parenthesis starting on line %d", parens[len(parens)-1])
				}
				if line, open := blocks.open(tokens); open {
					return statements, fmt.Errorf("parse: unclosed BEGIN or CASE block starting on line %d", line)
				}
				if err := flush(); err != nil {
					return statements, err
				}
			} else if len(comments) > 0 {
				statements = append(statements, Statement{Comments: comments})
			}
			return statements, nil
		case Error:
			return statements, fmt.Errorf("parse: %s", t.Val)
		case Comment:
			if len(tokens) == 0 {
				if _, _, err := ParseDirective(t.Val); err != nil {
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
			if len(parens) > 0 {
				tokens = append(tokens, t)
				continue
			}
			if _, open := blocks.open(tokens); open {
				tokens = append(tokens, t)
				continue
			}
			if err := flush(); err != nil {
				return statements, err
			}
		default:
			switch {
			case isChar(t, "("):
				parens = append(parens, t.Line)
			case isChar(t, ")") && len(parens) > 0:
				parens = parens[:len(parens)-1]
			}
			tokens = append(tokens, t)
		}
	}
}

// isChar reports whether t is the single character ch outside any string,
// quoted identifier or comment.
func isChar(t Token, ch string) bool {
	return t.Type == OtherChar && t.Val == ch
}

// blockTracker follows the BEGIN ... END and CASE ... END blocks of a routine
// body, so the ';' tokens inside it don't end the statement. Whether the
// statement is a routine is decided at its first ';' (or the end of input),
// because the routine's object type always comes before its body. Words inside
// parentheses are not counted, so a parameter or column named begin is a name.
type blockTracker struct {
	decided bool
	routine bool
	scanned int   // tokens before this index have been counted
	depth   int   // parentheses open before index scanned
	opens   []int // line of each open block, innermost last
}

// open counts the blocks in tokens which have not been seen yet and reports
// whether a block is still open after them, with the line of the innermost
// open block. It must be called with the same, growing, slice of tokens.
func (b *blockTracker) open(tokens []Token) (int, bool) {
	if !b.decided {
		b.decided = true
		b.scanned, b.routine = routineBody(tokens)
	}
	if !b.routine {
		return 0, false
	}
	for b.scanned < len(tokens) {
		i := b.scanned
		b.scanned++
		switch {
		case isChar(tokens[i], "("):
			b.depth++
			continue
		case isChar(tokens[i], ")") && b.depth > 0:
			b.depth--
			continue
		case b.depth > 0:
			continue
		}
		switch keyword(tokens, i) {
		case "BEGIN", "CASE":
			b.opens = append(b.opens, tokens[i].Line)
		case "END":
			// IF, LOOP, WHILE, REPEAT and MariaDB's FOR don't open a block,
			// because MySQL also has an IF() function, so their END must not
			// close one.
			if j := nextSignificant(tokens, i+1); j >= 0 {
				switch keyword(tokens, j) {
				case "IF", "LOOP", "WHILE", "REPEAT":
					b.scanned = j + 1
					continue
				case "FOR":
					// END FOR UPDATE ends a CASE expression before a
					// locking clause.
					if !lockingClause(tokens, j+1) {
						b.scanned = j + 1
						continue
					}
				case "CASE":
					b.scanned = j + 1
				}
			}
			if len(b.opens) > 0 {
				b.opens = b.opens[:len(b.opens)-1]
			}
		}
	}
	if len(b.opens) == 0 {
		return 0, false
	}
	return b.opens[len(b.opens)-1], true
}

// lockingClause reports whether the tokens from i continue a FOR as a row
// locking clause: FOR UPDATE, FOR SHARE, FOR NO KEY UPDATE or FOR KEY SHARE.
func lockingClause(tokens []Token, i int) bool {
	i = nextSignificant(tokens, i)
	if i < 0 {
		return false
	}
	switch keyword(tokens, i) {
	case "UPDATE", "SHARE", "NO", "KEY":
		return true
	}
	return false
}

// keyword returns the upper case word of tokens[i] if it is an Ident which
// can be a keyword, or "" otherwise. A quoted identifier keeps its quotes, so
// it never equals a keyword. A word directly after "." or "@" is a name, as in
// NEW.end or the MySQL variable @end, and so is a word directly between "["
// and "]", as in the SQLite name [end].
func keyword(tokens []Token, i int) string {
	t := tokens[i]
	if t.Type != Ident {
		return ""
	}
	if t.Gap == GapNone && i > 0 {
		switch prev := tokens[i-1]; {
		case isChar(prev, "."), isChar(prev, "@"):
			return ""
		case isChar(prev, "[") && i+1 < len(tokens) && tokens[i+1].Gap == GapNone && isChar(tokens[i+1], "]"):
			return ""
		}
	}
	return strings.ToUpper(t.Val)
}

func nextSignificant(tokens []Token, i int) int {
	for ; i < len(tokens); i++ {
		if tokens[i].Type != Comment && tokens[i].Type != Hint {
			return i
		}
	}
	return -1
}

// routineBody reports whether tokens start a CREATE statement for a TRIGGER,
// PROCEDURE, FUNCTION or EVENT, or a MySQL ALTER EVENT statement, and if so
// the index of the token after that object type. ALTER EVENT can replace the
// event's body, unlike ALTER FUNCTION, PROCEDURE or TRIGGER. A MariaDB
// anonymous block, BEGIN NOT ATOMIC ... END, is a routine body too, starting
// at its BEGIN; Postgres has no NOT ATOMIC transaction mode, so its BEGIN
// statements are not mistaken for one.
func routineBody(tokens []Token) (int, bool) {
	c := cursor{tokens: tokens}
	t, ok := c.next()
	switch {
	case !ok:
		return 0, false
	case t.Type == Ident && strings.EqualFold(t.Val, "BEGIN"):
		begin := c.pos - 1
		if c.word("NOT") && c.word("ATOMIC") {
			return begin, true
		}
		return 0, false
	case t.Type == Ident && strings.EqualFold(t.Val, "ALTER"):
		if c.word("DEFINER") && !c.definer() {
			return 0, false
		}
		if c.word("EVENT") {
			return c.pos, true
		}
		return 0, false
	case t.Type != Ident || !strings.EqualFold(t.Val, "CREATE"):
		return 0, false
	}
	for {
		t, ok := c.next()
		if !ok || t.Type != Ident {
			return 0, false
		}
		switch strings.ToUpper(t.Val) {
		case "OR":
			if !c.word("REPLACE") {
				return 0, false
			}
		case "TEMP", "TEMPORARY", "CONSTRAINT", "AGGREGATE":
		case "DEFINER":
			if !c.definer() {
				return 0, false
			}
		case "TRIGGER", "PROCEDURE", "FUNCTION", "EVENT":
			return c.pos, true
		default:
			return 0, false
		}
	}
}

// cursor reads the tokens of a statement head, skipping comments and hints.
type cursor struct {
	tokens []Token
	pos    int
}

func (c *cursor) next() (Token, bool) {
	i := nextSignificant(c.tokens, c.pos)
	if i < 0 {
		c.pos = len(c.tokens)
		return Token{}, false
	}
	c.pos = i + 1
	return c.tokens[i], true
}

func (c *cursor) peek() (Token, bool) {
	i := nextSignificant(c.tokens, c.pos)
	if i < 0 {
		return Token{}, false
	}
	return c.tokens[i], true
}

func (c *cursor) word(w string) bool {
	if t, ok := c.peek(); ok && t.Type == Ident && strings.EqualFold(t.Val, w) {
		c.next()
		return true
	}
	return false
}

func (c *cursor) char(ch string) bool {
	if t, ok := c.peek(); ok && t.Type == OtherChar && t.Val == ch {
		c.next()
		return true
	}
	return false
}

// definer reads the rest of a MySQL DEFINER = user clause after its DEFINER.
func (c *cursor) definer() bool {
	c.char("=")
	return c.user()
}

// user reads a MySQL account name such as 'root'@'localhost', root@localhost,
// `root`@`%`, CURRENT_USER or CURRENT_USER().
func (c *cursor) user() bool {
	if c.word("CURRENT_USER") {
		if c.char("(") {
			return c.char(")")
		}
		return true
	}
	if !c.userPart(false) {
		return false
	}
	if c.char("@") {
		return c.userPart(true)
	}
	return true
}

func (c *cursor) userPart(host bool) bool {
	t, ok := c.next()
	switch {
	case !ok:
		return false
	case t.Type == String:
		return true
	case t.Type == Ident || (host && t.Type == OtherChar):
		// An unquoted host such as 127.0.0.1 is lexed as several adjacent tokens.
		for host && c.pos < len(c.tokens) {
			next := c.tokens[c.pos]
			if next.Gap != GapNone || (next.Type != Ident && next.Type != OtherChar) {
				break
			}
			c.pos++
		}
		return true
	default:
		return false
	}
}

// copyFromStdin reports whether tokens are a COPY ... FROM STDIN statement,
// and the line of its COPY.
func copyFromStdin(tokens []Token) (int, bool) {
	start := nextSignificant(tokens, 0)
	if start < 0 || tokens[start].Type != Ident || !strings.EqualFold(tokens[start].Val, "COPY") {
		return 0, false
	}
	var (
		depth     int
		afterFrom bool
	)
	for _, t := range tokens[start+1:] {
		if t.Type == Comment || t.Type == Hint {
			continue
		}
		word := t.Type == Ident && depth == 0
		switch {
		case t.Type == OtherChar && t.Val == "(":
			depth++
		case t.Type == OtherChar && t.Val == ")" && depth > 0:
			depth--
		case word && afterFrom && strings.EqualFold(t.Val, "STDIN"):
			return tokens[start].Line, true
		}
		afterFrom = word && strings.EqualFold(t.Val, "FROM")
	}
	return 0, false
}

const (
	directiveMarker         = "+migrate"
	directiveUp             = "Up"
	directiveDown           = "Down"
	directiveStatementBegin = "StatementBegin"
	directiveStatementEnd   = "StatementEnd"
	directiveNoTransaction  = "notransaction"
)

// Directive is a migration directive read from a comment by ParseDirective.
type Directive struct {
	// Name is "Up", "Down", "StatementBegin" or "StatementEnd".
	Name string
	// NoTransaction reports whether an Up or Down directive has the
	// notransaction option.
	NoTransaction bool
}

// ParseDirective reads a comment and parses it as a migration directive of the
// form "+migrate Up|Down [notransaction] [text...]". The comment may be a line
// comment with or without its leading "--" or "#" (the lexer strips it), or a
// block comment including its "/*" and "*/" delimiters. Any text after the
// directive is ignored.
//
// The sql-migrate directives "+migrate StatementBegin" and
// "+migrate StatementEnd" are also accepted, and never have the notransaction
// option. They are not needed, because Parse splits routine bodies itself, so
// callers may ignore them. The marker and the directions are matched without
// regard to case. The bool result is false if the comment is not a directive.
// A comment which starts with "+migrate", in any case, but is malformed
// returns an error.
func ParseDirective(comment string) (Directive, bool, error) {
	input := comment
	switch {
	case strings.HasPrefix(input, "/*"):
		input = strings.TrimSuffix(input[len("/*"):], "*/")
	case strings.HasPrefix(input, "--"):
		input = input[len("--"):]
	case strings.HasPrefix(input, "#"):
		input = input[len("#"):]
	}

	marker, rest := nextField(input)
	if !strings.EqualFold(marker, directiveMarker) {
		return Directive{}, false, nil
	}

	var directive Directive
	direction, rest := nextField(rest)
	switch {
	case direction == "":
		return Directive{}, false, fmt.Errorf("parse: missing direction after %q", directiveMarker)
	case strings.EqualFold(direction, directiveUp):
		directive.Name = directiveUp
	case strings.EqualFold(direction, directiveDown):
		directive.Name = directiveDown
	case strings.EqualFold(direction, directiveStatementBegin):
		return Directive{Name: directiveStatementBegin}, true, nil
	case strings.EqualFold(direction, directiveStatementEnd):
		return Directive{Name: directiveStatementEnd}, true, nil
	default:
		return Directive{}, false, fmt.Errorf("parse: unknown direction %q after %q, want %q, %q, %q or %q", direction, directiveMarker, directiveUp, directiveDown, directiveStatementBegin, directiveStatementEnd)
	}

	option, _ := nextField(rest)
	directive.NoTransaction = strings.EqualFold(option, directiveNoTransaction)
	return directive, true, nil
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

func nextField(s string) (field, rest string) {
	s = strings.TrimLeftFunc(s, unicode.IsSpace)
	if i := strings.IndexFunc(s, unicode.IsSpace); i >= 0 {
		return s[:i], s[i:]
	}
	return s, ""
}
