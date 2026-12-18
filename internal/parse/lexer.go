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
	Comment
	Error
	// Hint is a block comment which the database reads: a MySQL executable
	// comment "/*! */", a MariaDB one "/*M! */" or an optimizer hint
	// "/*+ */".
	Hint
	// Ident is a word, which may be a keyword, or a quoted identifier
	// including its double quotes or backticks.
	Ident
	OtherChar
	Semicolon
	String
)

// String returns the name of the token type.
func (t TokenType) String() string {
	switch t {
	case EOF:
		return "EOF"
	case Comment:
		return "Comment"
	case Error:
		return "Error"
	case Hint:
		return "Hint"
	case Ident:
		return "Ident"
	case OtherChar:
		return "OtherChar"
	case Semicolon:
		return ";"
	case String:
		return "String"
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

// String returns the token for debugging output.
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
	state     stateFn // nil once the EOF or an Error token has been emitted
	pending   []Token // emitted tokens which NextToken has not returned yet
}

// byteOrderMark is the UTF-8 encoding of U+FEFF, which some editors write at
// the start of a file.
const byteOrderMark = "\ufeff"

// NewLexer constructs a Lexer which scans input. A byte order mark at the
// start of input is skipped.
func NewLexer(input string) *Lexer {
	return &Lexer{
		input:     strings.TrimPrefix(input, byteOrderMark),
		line:      1,
		startLine: 1,
		state:     lexInitial,
	}
}

// NextToken scans and returns the next token. After the EOF token or an Error
// token it returns an EOF token on every call.
func (l *Lexer) NextToken() Token {
	for len(l.pending) == 0 {
		if l.state == nil {
			return Token{Line: l.line, Type: EOF}
		}
		l.state = l.state(l)
	}
	t := l.pending[0]
	l.pending = append(l.pending[:0], l.pending[1:]...)
	return t
}

func (l *Lexer) current() string {
	return l.input[l.start:l.pos]
}

func (l *Lexer) emit(t TokenType, val string) {
	l.pending = append(l.pending, Token{Line: l.line, Type: t, Val: val, Gap: l.gap})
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
	l.pending = append(l.pending, Token{Line: l.startLine, Type: Error, Val: fmt.Sprintf(format, args...)})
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

// stateFn scans from the current position and returns the next state, or nil
// to stop. A state emits at most one token before it returns, so NextToken
// never holds more than one pending token.
type stateFn func(*Lexer) stateFn

func lexInitial(l *Lexer) stateFn {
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
	case r == '"' || r == '`':
		return lexQuotedIdent(r)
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
		return lexIdent
	default:
		// The source text rather than string(r), so an invalid UTF-8 byte
		// is passed through unchanged instead of becoming U+FFFD.
		l.emit(OtherChar, l.current())
	}
	return lexInitial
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
		case '\n', '\r':
			return true
		case ' ', '\t', '\f', '\v':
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
				// A directive written as /*+migrate Down*/, in any case,
				// looks like an optimizer hint, but it is for the migration
				// parser.
				if strings.HasPrefix(body, "/*!") || strings.HasPrefix(body, "/*M!") ||
					(strings.HasPrefix(body, "/*+") && !hasPrefixFold(body[len("/*"):], directiveMarker)) {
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

// lexQuotedIdent reads an identifier quoted with double quotes, or with
// backticks as in MySQL, where a doubled quote character stands for itself.
func lexQuotedIdent(quote rune) stateFn {
	return func(l *Lexer) stateFn {
		for {
			switch l.next() {
			case eof:
				return l.errorf("unclosed quoted identifier starting on line %d", l.startLine)
			case quote:
				if l.peek() == quote {
					l.next()
					continue
				}
				l.emit(Ident, l.current())
				return lexInitial
			}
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
				l.pos += len(delim) // a tag never contains a newline
				l.emit(String, l.current())
				return lexInitial
			}
			l.next()
		}
	}
}

// lexIdent reads the rest of a word after its first character.
func lexIdent(l *Lexer) stateFn {
	for isIdentContinue(l.peek()) {
		l.next()
	}
	l.emit(Ident, l.current())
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
