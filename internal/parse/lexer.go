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
	"unicode/utf8"
)

// TokenType identifies the kind of token scanned.
type TokenType int

const (
	EOF TokenType = iota
	Alter
	Comment
	Create
	Delete
	Do
	Drop
	Error
	Grant
	// Hint is a block comment which the database reads, either a MySQL
	// executable comment "/*! */" or an optimizer hint "/*+ */".
	Hint
	Ident
	Insert
	OtherChar
	Select
	Semicolon
	String
	Truncate
	Update
	With
)

func (t TokenType) String() string {
	switch t {
	case EOF:
		return "EOF"
	case Alter:
		return "ALTER"
	case Comment:
		return "Comment"
	case Create:
		return "CREATE"
	case Delete:
		return "DELETE"
	case Do:
		return "DO"
	case Drop:
		return "DROP"
	case Error:
		return "Error"
	case Grant:
		return "GRANT"
	case Hint:
		return "Hint"
	case Ident:
		return "Ident"
	case Insert:
		return "INSERT"
	case OtherChar:
		return "OtherChar"
	case Select:
		return "SELECT"
	case String:
		return "String"
	case Semicolon:
		return ";"
	case Truncate:
		return "TRUNCATE"
	case Update:
		return "UPDATE"
	case With:
		return "WITH"
	default:
		return fmt.Sprintf("TokenType(%d)", int(t))
	}
}

// Gap describes what separates a token from the previous non-comment token.
type Gap int

const (
	// GapNone means the token directly follows the previous token.
	GapNone Gap = iota
	// GapSpace means whitespace or comments without a newline precede the token.
	GapSpace
	// GapNewline means whitespace or comments with a newline precede the token.
	GapNewline
)

// Token represents a single lexical item scanned.
type Token struct {
	Line int
	Type TokenType
	Val  string
	Gap  Gap
}

func (t Token) String() string {
	return fmt.Sprintf("Token{Line: %d, Type: %s, Val: %s}", t.Line, t.Type.String(), t.Val)
}

// Lexer represents the current cursor in the scanner.
type Lexer struct {
	input     string
	line      int
	pos       int
	start     int
	startLine int // the line of start
	gap       Gap
	tokens    chan Token
}

// byteOrderMark is the UTF-8 encoding of U+FEFF, which some editors write at
// the start of a file.
const byteOrderMark = "\ufeff"

// NewLexer constructs a Lexer and starts the goroutine scanner. A byte order
// mark at the start of input is skipped.
// The tokens channel should be drained, or call NextToken until the EOF token.
func NewLexer(input string) *Lexer {
	lexer := &Lexer{
		input:     strings.TrimPrefix(input, byteOrderMark),
		line:      1,
		startLine: 1,
		tokens:    make(chan Token, 16),
	}
	go lexer.run()
	return lexer
}

// NextToken returns the next token from the scanner channel.
func (l *Lexer) NextToken() Token {
	return <-l.tokens
}

func (l *Lexer) backup() {
	if l.pos == 0 {
		return
	}
	_, size := utf8.DecodeLastRuneInString(l.input[:l.pos])
	r, _ := utf8.DecodeRuneInString(l.input[l.pos-size:])
	l.pos -= size
	if r == '\n' {
		l.line--
	}
}

func (l *Lexer) current() string {
	return l.input[l.start:l.pos]
}

func (l *Lexer) emit(t TokenType, val string) {
	l.tokens <- Token{Line: l.line, Type: t, Val: val, Gap: l.gap}
	l.start, l.startLine = l.pos, l.line
	if t == Comment {
		l.widenGap(GapSpace)
	} else {
		l.gap = GapNone
	}
}

func (l *Lexer) widenGap(g Gap) {
	if g > l.gap {
		l.gap = g
	}
}

// whitespace widens the gap for a whitespace character. A carriage return
// counts as a newline, as in Postgres, so string constants separated by one
// stay concatenated.
func (l *Lexer) whitespace(r rune) {
	if r == '\n' || r == '\r' {
		l.widenGap(GapNewline)
	} else {
		l.widenGap(GapSpace)
	}
}

func (l *Lexer) ignore() {
	l.start, l.startLine = l.pos, l.line
}

// errorf emits an Error token on the line where the current token started,
// and stops the lexer.
func (l *Lexer) errorf(format string, args ...any) stateFn {
	l.tokens <- Token{Line: l.startLine, Type: Error, Val: fmt.Sprintf(format, args...)}
	return nil
}

const eof = -1

func (l *Lexer) next() rune {
	if l.pos >= len(l.input) {
		return eof
	}
	r, size := utf8.DecodeRuneInString(l.input[l.pos:])
	l.pos += size
	if r == '\n' {
		l.line++
	}
	return r
}

func (l *Lexer) peek() rune {
	if l.pos >= len(l.input) {
		return eof
	}
	r, _ := utf8.DecodeRuneInString(l.input[l.pos:])
	return r
}

type stateFn func(*Lexer) stateFn

func (l *Lexer) run() {
	for state := lexInitial; state != nil; {
		state = state(l)
	}
	close(l.tokens)
}

func lexInitial(l *Lexer) stateFn {
	for {
		r := l.next()
		switch {
		case r == eof:
			l.emit(EOF, "")
			return nil
		case isWhitespace(r):
			l.whitespace(r)
			for isWhitespace(l.peek()) {
				l.whitespace(l.next())
			}
			l.ignore()
		case r == '-' && l.peek() == '-':
			l.next()
			return lexLineComment(len("--"))
		case r == '#' && l.atLineStart() && isHashCommentFollower(l.peek()):
			return lexLineComment(len("#"))
		case r == '/' && l.peek() == '*':
			return lexBlockComment
		case r == ';':
			l.emit(Semicolon, ";")
		case r == '\'':
			return lexString
		case r == '"':
			return lexQuotedIdent
		case (r == 'E' || r == 'e') && l.peek() == '\'':
			l.next()
			return lexEscapeString
		case r == '$':
			if delim, ok := l.lexDollarOpen(); ok {
				return lexDollarString(delim)
			}
			l.emit(OtherChar, l.current())
		case r == '\\' && l.atLineStart():
			if command := psqlCommand(l.input[l.pos:]); command != "" {
				return l.errorf("psql meta-command \\%s on line %d is not supported, migrations are sent to the database as SQL", command, l.startLine)
			}
			l.emit(OtherChar, l.current())
		case isIdentStart(r):
			l.backup()
			return lexIdentOrKeyword
		default:
			// The source text rather than string(r), so an invalid UTF-8 byte
			// is passed through unchanged instead of becoming U+FFFD.
			l.emit(OtherChar, l.current())
		}
	}
}

// lexLineComment reads a comment up to the end of its line. A carriage return
// ends it too, as in Postgres, so files with old Mac line endings work.
func lexLineComment(introducer int) stateFn {
	return func(l *Lexer) stateFn {
		for {
			r := l.peek()
			if r == '\n' || r == '\r' || r == eof {
				break
			}
			l.next()
		}
		l.emit(Comment, l.current()[introducer:])
		return lexInitial
	}
}

func (l *Lexer) atLineStart() bool {
	for i := l.start - 1; i >= 0; i-- {
		switch l.input[i] {
		case '\n':
			return true
		case ' ', '\t', '\r', '\f', '\v':
		default:
			return false
		}
	}
	return true
}

func isHashCommentFollower(r rune) bool {
	return r == eof || isWhitespace(r)
}

// psqlCommand returns the name of the psql meta-command, such as "set" or
// "connect", at the start of text, which follows a '\' at the start of a
// line, or "" if there is none. psql runs these itself rather than sending
// them to the server, so they are not SQL. MySQL's \N, an old spelling of
// NULL, is not a command.
func psqlCommand(text string) string {
	end := 0
	for end < len(text) && ('a' <= text[end] && text[end] <= 'z' || 'A' <= text[end] && text[end] <= 'Z') {
		end++
	}
	if command := text[:end]; command != "N" {
		return command
	}
	return ""
}

func lexBlockComment(l *Lexer) stateFn {
	l.next() // the '*' of the opening "/*", which lexInitial only peeked at
	depth := 1
	for {
		r := l.next()
		switch {
		case r == eof:
			return l.errorf("unclosed block comment starting on line %d", l.startLine)
		case r == '/' && l.peek() == '*':
			l.next()
			depth++
		case r == '*' && l.peek() == '/':
			l.next()
			depth--
			if depth == 0 {
				body := l.current()
				if strings.HasPrefix(body, "/*!") || strings.HasPrefix(body, "/*+") {
					l.emit(Hint, body)
				} else {
					l.emit(Comment, body)
				}
				return lexInitial
			}
		}
	}
}

func lexString(l *Lexer) stateFn {
	for {
		r := l.next()
		switch {
		case r == eof:
			return l.errorf("unclosed string starting on line %d", l.startLine)
		case r == '\'':
			if l.peek() == '\'' {
				l.next()
				continue
			}
			l.emit(String, l.current())
			return lexInitial
		}
	}
}

func lexEscapeString(l *Lexer) stateFn {
	for {
		r := l.next()
		switch {
		case r == eof:
			return l.errorf("unclosed string starting on line %d", l.startLine)
		case r == '\\':
			l.next() // escaped character
		case r == '\'':
			if l.peek() == '\'' {
				l.next()
				continue
			}
			l.emit(String, l.current())
			return lexInitial
		}
	}
}

func lexQuotedIdent(l *Lexer) stateFn {
	for {
		r := l.next()
		switch {
		case r == eof:
			return l.errorf("unclosed quoted identifier starting on line %d", l.startLine)
		case r == '"':
			if l.peek() == '"' {
				l.next()
				continue
			}
			l.emit(Ident, l.current())
			return lexInitial
		}
	}
}

func (l *Lexer) lexDollarOpen() (string, bool) {
	mark := l.pos
	if isIdentStart(l.peek()) {
		l.next()
		for isDollarTagContinue(l.peek()) {
			l.next()
		}
	}
	if l.peek() != '$' {
		l.pos = mark
		return "", false
	}
	l.next() // closing '$'
	return l.current(), true
}

func lexDollarString(delim string) stateFn {
	return func(l *Lexer) stateFn {
		for {
			if l.pos >= len(l.input) {
				return l.errorf("unclosed dollar-quoted string starting on line %d", l.startLine)
			}
			if strings.HasPrefix(l.input[l.pos:], delim) {
				for i := 0; i < len(delim); i++ {
					l.next() // consume closing delimiter
				}
				l.emit(String, l.current())
				return lexInitial
			}
			l.next()
		}
	}
}

func lexIdentOrKeyword(l *Lexer) stateFn {
	l.next()
	for isIdentContinue(l.peek()) {
		l.next()
	}
	word := l.current()
	switch strings.ToUpper(word) {
	case "ALTER":
		l.emit(Alter, word)
	case "CREATE":
		l.emit(Create, word)
	case "DELETE":
		l.emit(Delete, word)
	case "DO":
		l.emit(Do, word)
	case "DROP":
		l.emit(Drop, word)
	case "GRANT":
		l.emit(Grant, word)
	case "INSERT":
		l.emit(Insert, word)
	case "SELECT":
		l.emit(Select, word)
	case "TRUNCATE":
		l.emit(Truncate, word)
	case "UPDATE":
		l.emit(Update, word)
	case "WITH":
		l.emit(With, word)
	default:
		l.emit(Ident, word)
	}
	return lexInitial
}

// isIdentContinue includes '$' because Postgres reads a '$' after an
// identifier character as part of the identifier, so "a$b$" is a name and does
// not open a dollar quote.
func isIdentContinue(r rune) bool {
	return isDollarTagContinue(r) || r == '$'
}

func isDollarTagContinue(r rune) bool {
	return isIdentStart(r) || (r >= '0' && r <= '9')
}

// isIdentStart includes every character outside ASCII, as Postgres, MySQL and
// SQLite all allow them in names, so a name such as été or a dollar quote tag
// such as $é$ is read whole. An invalid UTF-8 byte counts too, and is kept
// unchanged because token values are slices of the source.
func isIdentStart(r rune) bool {
	return r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r >= utf8.RuneSelf
}

func isWhitespace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\r' || r == '\n' || r == '\f' || r == '\v'
}
