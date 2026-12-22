// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package mech

// This file parses the expression language of §4.5 ("The expression
// language"). Its grammar, in EBNF:
//
//	expr     = and { "||" and } ;
//	and      = unary { "&&" unary } ;
//	unary    = "!" unary | compare ;
//	compare  = sum [ ( "==" | "!=" | "<" | "<=" | ">" | ">=" | "in" ) sum ] ;
//	sum      = primary { ( "+" | "-" ) primary } ;
//	primary  = literal | path | call | "(" expr ")" ;
//	path     = root { "." name } ;
//	root     = "this" | "caller" | "dobj" | "iobj" | "prep" | "args" | "event"
//	         | "result" | objid | placeholder | "$" name ;
//	call     = name "(" [ expr { "," expr } ] ")" ;
//	literal  = number | string | "true" | "false" | "null"
//	         | "[" [ literal { "," literal } ] "]" ;
//	objid    = "#" [ "-" ] digit { digit } ;
//	placeholder = "#new" digit { digit } ;
//
// A number is a JSON number and may be negative, though there is no unary
// minus operator: a "-" directly before a number where a primary is expected
// is the number's sign. A string is a JSON string in double quotes, or the
// same in single quotes, where a single quote is escaped as \' and a double
// quote needs no escape. Comparisons do not chain.
//
// Parsing happens once, when a method is saved or first run, and every
// error that needs no world state is reported then: an unknown root or
// function, a wrong number of arguments, and a text function (the(), you(),
// conj(), ...) anywhere but at the top of a template placeholder.

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/fpl9000/nl-moo/internal/contract"
	"github.com/fpl9000/nl-moo/internal/world"
)

// Limits on one expression (§4.5, "Limits").
const (
	MaxExprChars = 1000
	MaxExprNodes = 200
)

// node is a parsed expression.
type node interface {
	// at is the node's offset in the source, for error messages.
	at() int
}

// litNode is a literal value.
type litNode struct {
	pos int
	v   any
}

// rootKind says what a path starts from.
type rootKind int

const (
	rootThis rootKind = iota + 1
	rootCaller
	rootDobj
	rootIobj
	rootPrep
	rootArgs
	rootEvent
	rootResult
	rootObjID       // #412
	rootPlaceholder // #new1
	rootSystem      // $name
)

// rootNames maps each root that is spelled as a word to its kind.
var rootNames = map[string]rootKind{
	"this": rootThis, "caller": rootCaller, "dobj": rootDobj, "iobj": rootIobj,
	"prep": rootPrep, "args": rootArgs, "event": rootEvent, "result": rootResult,
}

// pathNode is a root followed by zero or more name steps.
type pathNode struct {
	pos   int
	root  rootKind
	id    world.ObjID // rootObjID
	ref   string      // rootPlaceholder: "#new1"; rootSystem: the name after $
	steps []string
	text  string // the path as written, without spaces
}

// callNode is a call of a built-in function or a text function.
type callNode struct {
	pos  int
	name string
	args []node
}

// unaryNode is "!" applied to an operand.
type unaryNode struct {
	pos int
	x   node
}

// binNode is a binary operator: || && == != < <= > >= in + -.
type binNode struct {
	pos  int
	op   string
	l, r node
}

func (n *litNode) at() int   { return n.pos }
func (n *pathNode) at() int  { return n.pos }
func (n *callNode) at() int  { return n.pos }
func (n *unaryNode) at() int { return n.pos }
func (n *binNode) at() int   { return n.pos }

// arity gives the number of arguments of each function: min and max, with
// max -1 for any number.
type arity struct{ min, max int }

// funcs are the built-in functions of §4.5, "Functions", valid anywhere.
var funcs = map[string]arity{
	"valid": {1, 1}, "has": {2, 2}, "has_flag": {2, 2}, "inside": {2, 2},
	"len": {1, 1}, "names": {1, 1}, "without": {2, 2},
	"with_flag": {2, 2}, "without_flag": {2, 2}, "min": {2, 2}, "max": {2, 2},
	"random": {1, 1}, "list": {0, -1}, "dict": {0, -1}, "split": {2, 2},
	"at": {2, 2}, "trim": {1, 1}, "lower": {1, 1}, "is_json": {1, 1},
	"parse_json": {1, 1}, "match": {1, 1}, "id": {1, 1},
}

// textFuncs are the text functions of §4.5, "Templates", valid only at the
// top of a template placeholder, because some depend on who reads the
// message.
var textFuncs = map[string]arity{
	"the": {1, 1}, "a": {1, 1}, "subj": {1, 1}, "obj": {1, 1}, "poss": {1, 1},
	"possp": {1, 1}, "refl": {1, 1}, "you": {1, 1}, "your": {1, 1},
	"yourself": {1, 1}, "conj": {2, 3},
}

// readerFuncs are the text functions whose output depends on the reader
// (§4.5, "One message, rendered for each reader").
var readerFuncs = map[string]bool{"you": true, "your": true, "yourself": true}

// lexical token kinds.
type tokKind int

const (
	tEOF tokKind = iota
	tIdent
	tNumber
	tString
	tObjID
	tPlaceholder
	tSystem
	tPunct
)

type token struct {
	kind tokKind
	pos  int
	text string // the token as written; for tString, the decoded value
	val  any    // tNumber: float64; tObjID: world.ObjID
}

// lexer splits an expression into tokens.
type lexer struct {
	src string
	pos int
}

// puncts are the punctuation tokens, longest first so that "<=" wins over
// "<".
var puncts = []string{"&&", "||", "==", "!=", "<=", ">=", "<", ">", "!", "+", "-", "(", ")", "[", "]", ",", "."}

func isIdentStart(c byte) bool {
	return c == '_' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}
func isIdentChar(c byte) bool { return isIdentStart(c) || isDigit(c) }
func isDigit(c byte) bool     { return '0' <= c && c <= '9' }

func (l *lexer) errorf(pos int, format string, args ...any) error {
	return fmt.Errorf("at column %d: %s", pos+1, fmt.Sprintf(format, args...))
}

// next returns the next token.
func (l *lexer) next() (token, error) {
	for l.pos < len(l.src) && (l.src[l.pos] == ' ' || l.src[l.pos] == '\t' || l.src[l.pos] == '\n' || l.src[l.pos] == '\r') {
		l.pos++
	}
	start := l.pos
	if l.pos >= len(l.src) {
		return token{kind: tEOF, pos: start}, nil
	}
	c := l.src[l.pos]
	switch {
	case isIdentStart(c):
		for l.pos < len(l.src) && isIdentChar(l.src[l.pos]) {
			l.pos++
		}
		return token{kind: tIdent, pos: start, text: l.src[start:l.pos]}, nil
	case isDigit(c):
		return l.number(start)
	case c == '"':
		return l.doubleQuoted(start)
	case c == '\'':
		return l.singleQuoted(start)
	case c == '#':
		l.pos++
		if strings.HasPrefix(l.src[l.pos:], "new") {
			l.pos += 3
			for l.pos < len(l.src) && isDigit(l.src[l.pos]) {
				l.pos++
			}
			text := l.src[start:l.pos]
			if !contract.IsPlaceholder(text) {
				return token{}, l.errorf(start, "%q is not a placeholder; write #new1, #new2, ...", text)
			}
			return token{kind: tPlaceholder, pos: start, text: text}, nil
		}
		if l.pos < len(l.src) && l.src[l.pos] == '-' {
			l.pos++
		}
		for l.pos < len(l.src) && isDigit(l.src[l.pos]) {
			l.pos++
		}
		text := l.src[start:l.pos]
		id, err := world.ParseObjID(text)
		if err != nil {
			return token{}, l.errorf(start, "%q is not an object number", text)
		}
		return token{kind: tObjID, pos: start, text: text, val: id}, nil
	case c == '$':
		l.pos++
		for l.pos < len(l.src) && isIdentChar(l.src[l.pos]) {
			l.pos++
		}
		name := l.src[start+1 : l.pos]
		if name == "" || !isIdentStart(name[0]) {
			return token{}, l.errorf(start, "$ must be followed by a name")
		}
		return token{kind: tSystem, pos: start, text: name}, nil
	}
	for _, p := range puncts {
		if strings.HasPrefix(l.src[l.pos:], p) {
			l.pos += len(p)
			return token{kind: tPunct, pos: start, text: p}, nil
		}
	}
	return token{}, l.errorf(start, "unexpected character %q", c)
}

// number scans a JSON number without its sign.
func (l *lexer) number(start int) (token, error) {
	digits := func() int {
		n := 0
		for l.pos < len(l.src) && isDigit(l.src[l.pos]) {
			l.pos++
			n++
		}
		return n
	}
	if l.src[l.pos] == '0' {
		l.pos++
	} else {
		digits()
	}
	if l.pos < len(l.src) && l.src[l.pos] == '.' && l.pos+1 < len(l.src) && isDigit(l.src[l.pos+1]) {
		l.pos++
		digits()
	}
	if l.pos < len(l.src) && (l.src[l.pos] == 'e' || l.src[l.pos] == 'E') {
		l.pos++
		if l.pos < len(l.src) && (l.src[l.pos] == '+' || l.src[l.pos] == '-') {
			l.pos++
		}
		if digits() == 0 {
			return token{}, l.errorf(start, "malformed number")
		}
	}
	if l.pos < len(l.src) && isIdentChar(l.src[l.pos]) {
		return token{}, l.errorf(start, "malformed number")
	}
	text := l.src[start:l.pos]
	f, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return token{}, l.errorf(start, "malformed number %q", text)
	}
	return token{kind: tNumber, pos: start, text: text, val: f}, nil
}

// doubleQuoted scans a JSON string literal.
func (l *lexer) doubleQuoted(start int) (token, error) {
	l.pos++
	for l.pos < len(l.src) {
		switch l.src[l.pos] {
		case '\\':
			l.pos += 2
			continue
		case '"':
			l.pos++
			var s string
			if err := json.Unmarshal([]byte(l.src[start:l.pos]), &s); err != nil {
				return token{}, l.errorf(start, "malformed string: %v", err)
			}
			return token{kind: tString, pos: start, text: s}, nil
		}
		l.pos++
	}
	return token{}, l.errorf(start, "unterminated string")
}

// singleQuoted scans a single-quoted string: JSON's escapes, plus \' for a
// single quote, and a double quote needs no escape. It is rewritten as a
// JSON string and decoded by the JSON decoder, so the escapes mean exactly
// what they mean in JSON.
func (l *lexer) singleQuoted(start int) (token, error) {
	l.pos++
	var b strings.Builder
	b.WriteByte('"')
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch c {
		case '\\':
			if l.pos+1 >= len(l.src) {
				return token{}, l.errorf(start, "unterminated string")
			}
			if l.src[l.pos+1] == '\'' {
				b.WriteByte('\'')
			} else {
				b.WriteByte('\\')
				b.WriteByte(l.src[l.pos+1])
			}
			l.pos += 2
			continue
		case '"':
			b.WriteString(`\"`)
		case '\'':
			l.pos++
			b.WriteByte('"')
			var s string
			if err := json.Unmarshal([]byte(b.String()), &s); err != nil {
				return token{}, l.errorf(start, "malformed string: %v", err)
			}
			return token{kind: tString, pos: start, text: s}, nil
		default:
			b.WriteByte(c)
		}
		l.pos++
	}
	return token{}, l.errorf(start, "unterminated string")
}

// parser is a recursive-descent parser over the token stream.
type parser struct {
	lex   lexer
	tok   token // the current token
	nodes int   // nodes made so far, for MaxExprNodes
}

// parseExpr parses an expression. allowText lets the whole expression be a
// call of a text function, as a template placeholder may be; text functions
// are rejected anywhere else.
func parseExpr(src string, allowText bool) (node, error) {
	if len(src) > MaxExprChars {
		return nil, fmt.Errorf("the expression is %d characters long; the limit is %d", len(src), MaxExprChars)
	}
	p := &parser{lex: lexer{src: src}}
	if err := p.advance(); err != nil {
		return nil, err
	}
	if p.tok.kind == tEOF {
		return nil, fmt.Errorf("the expression is empty")
	}
	n, err := p.expr()
	if err != nil {
		return nil, err
	}
	if p.tok.kind != tEOF {
		if p.isCompareOp() {
			return nil, p.lex.errorf(p.tok.pos, "comparisons do not chain; use && to join two")
		}
		return nil, p.lex.errorf(p.tok.pos, "unexpected %q", p.tokText())
	}
	if err := checkTextFuncs(n, allowText); err != nil {
		return nil, err
	}
	return n, nil
}

// checkTextFuncs rejects a text function anywhere but at the top of the
// expression, and at the top unless allowText.
func checkTextFuncs(n node, allowText bool) error {
	var walk func(n node, top bool) error
	walk = func(n node, top bool) error {
		switch t := n.(type) {
		case *callNode:
			if _, ok := textFuncs[t.name]; ok && !(top && allowText) {
				return fmt.Errorf("at column %d: the text function %s() may be used only alone in a template placeholder, as {%s(...)}", t.pos+1, t.name, t.name)
			}
			for _, a := range t.args {
				if err := walk(a, false); err != nil {
					return err
				}
			}
		case *unaryNode:
			return walk(t.x, false)
		case *binNode:
			if err := walk(t.l, false); err != nil {
				return err
			}
			return walk(t.r, false)
		}
		return nil
	}
	return walk(n, true)
}

func (p *parser) advance() error {
	t, err := p.lex.next()
	if err != nil {
		return err
	}
	p.tok = t
	return nil
}

func (p *parser) tokText() string {
	if p.tok.kind == tString {
		return strconv.Quote(p.tok.text)
	}
	return p.tok.text
}

// count records one more node and enforces MaxExprNodes.
func (p *parser) count() error {
	p.nodes++
	if p.nodes > MaxExprNodes {
		return fmt.Errorf("the expression has more than %d parts; the limit is %d", MaxExprNodes, MaxExprNodes)
	}
	return nil
}

func (p *parser) isPunct(s string) bool { return p.tok.kind == tPunct && p.tok.text == s }

func (p *parser) isCompareOp() bool {
	if p.tok.kind == tIdent && p.tok.text == "in" {
		return true
	}
	if p.tok.kind != tPunct {
		return false
	}
	switch p.tok.text {
	case "==", "!=", "<", "<=", ">", ">=":
		return true
	}
	return false
}

func (p *parser) expect(s string) error {
	if !p.isPunct(s) {
		if p.tok.kind == tEOF {
			return p.lex.errorf(p.tok.pos, "expected %q at the end", s)
		}
		return p.lex.errorf(p.tok.pos, "expected %q, found %q", s, p.tokText())
	}
	return p.advance()
}

func (p *parser) expr() (node, error) {
	l, err := p.and()
	if err != nil {
		return nil, err
	}
	for p.isPunct("||") {
		pos := p.tok.pos
		if err := p.advance(); err != nil {
			return nil, err
		}
		r, err := p.and()
		if err != nil {
			return nil, err
		}
		if err := p.count(); err != nil {
			return nil, err
		}
		l = &binNode{pos: pos, op: "||", l: l, r: r}
	}
	return l, nil
}

func (p *parser) and() (node, error) {
	l, err := p.unary()
	if err != nil {
		return nil, err
	}
	for p.isPunct("&&") {
		pos := p.tok.pos
		if err := p.advance(); err != nil {
			return nil, err
		}
		r, err := p.unary()
		if err != nil {
			return nil, err
		}
		if err := p.count(); err != nil {
			return nil, err
		}
		l = &binNode{pos: pos, op: "&&", l: l, r: r}
	}
	return l, nil
}

func (p *parser) unary() (node, error) {
	if p.isPunct("!") {
		pos := p.tok.pos
		if err := p.advance(); err != nil {
			return nil, err
		}
		x, err := p.unary()
		if err != nil {
			return nil, err
		}
		if err := p.count(); err != nil {
			return nil, err
		}
		return &unaryNode{pos: pos, x: x}, nil
	}
	return p.compare()
}

func (p *parser) compare() (node, error) {
	l, err := p.sum()
	if err != nil {
		return nil, err
	}
	if !p.isCompareOp() {
		return l, nil
	}
	pos, op := p.tok.pos, p.tok.text
	if err := p.advance(); err != nil {
		return nil, err
	}
	r, err := p.sum()
	if err != nil {
		return nil, err
	}
	if p.isCompareOp() {
		return nil, p.lex.errorf(p.tok.pos, "comparisons do not chain; use && to join two")
	}
	if err := p.count(); err != nil {
		return nil, err
	}
	return &binNode{pos: pos, op: op, l: l, r: r}, nil
}

func (p *parser) sum() (node, error) {
	l, err := p.primary()
	if err != nil {
		return nil, err
	}
	for p.isPunct("+") || p.isPunct("-") {
		pos, op := p.tok.pos, p.tok.text
		if err := p.advance(); err != nil {
			return nil, err
		}
		r, err := p.primary()
		if err != nil {
			return nil, err
		}
		if err := p.count(); err != nil {
			return nil, err
		}
		l = &binNode{pos: pos, op: op, l: l, r: r}
	}
	return l, nil
}

func (p *parser) primary() (node, error) {
	if err := p.count(); err != nil {
		return nil, err
	}
	t := p.tok
	switch {
	case t.kind == tEOF:
		return nil, p.lex.errorf(t.pos, "the expression ends where a value is expected")
	case t.kind == tNumber, t.kind == tString, p.isPunct("["), p.isPunct("-"),
		t.kind == tIdent && (t.text == "true" || t.text == "false" || t.text == "null"):
		v, err := p.literal()
		if err != nil {
			return nil, err
		}
		return &litNode{pos: t.pos, v: v}, nil
	case p.isPunct("("):
		if err := p.advance(); err != nil {
			return nil, err
		}
		n, err := p.expr()
		if err != nil {
			return nil, err
		}
		if err := p.expect(")"); err != nil {
			return nil, err
		}
		return n, nil
	case t.kind == tIdent:
		if err := p.advance(); err != nil {
			return nil, err
		}
		if p.isPunct("(") {
			return p.call(t)
		}
		kind, ok := rootNames[t.text]
		if !ok {
			if _, isFunc := funcs[t.text]; isFunc {
				return nil, p.lex.errorf(t.pos, "%s is a function; call it as %s(...)", t.text, t.text)
			}
			if _, isText := textFuncs[t.text]; isText {
				return nil, p.lex.errorf(t.pos, "%s is a text function; call it as %s(...)", t.text, t.text)
			}
			return nil, p.lex.errorf(t.pos, "unknown name %q; a path starts with this, caller, dobj, iobj, prep, args, event, result, an object number or a $name", t.text)
		}
		return p.path(&pathNode{pos: t.pos, root: kind, text: t.text})
	case t.kind == tObjID:
		if err := p.advance(); err != nil {
			return nil, err
		}
		return p.path(&pathNode{pos: t.pos, root: rootObjID, id: t.val.(world.ObjID), text: t.text})
	case t.kind == tPlaceholder:
		if err := p.advance(); err != nil {
			return nil, err
		}
		return p.path(&pathNode{pos: t.pos, root: rootPlaceholder, ref: t.text, text: t.text})
	case t.kind == tSystem:
		if err := p.advance(); err != nil {
			return nil, err
		}
		return p.path(&pathNode{pos: t.pos, root: rootSystem, ref: t.text, text: "$" + t.text})
	}
	return nil, p.lex.errorf(t.pos, "unexpected %q where a value is expected", p.tokText())
}

// path reads the name steps after a root.
func (p *parser) path(n *pathNode) (node, error) {
	for p.isPunct(".") {
		if err := p.advance(); err != nil {
			return nil, err
		}
		if p.tok.kind != tIdent {
			return nil, p.lex.errorf(p.tok.pos, "expected a name after \".\"")
		}
		n.steps = append(n.steps, p.tok.text)
		n.text += "." + p.tok.text
		if err := p.advance(); err != nil {
			return nil, err
		}
	}
	return n, nil
}

// call reads a function call whose name token is name; the current token
// is "(".
func (p *parser) call(name token) (node, error) {
	ar, ok := funcs[name.text]
	if !ok {
		if ar, ok = textFuncs[name.text]; !ok {
			return nil, p.lex.errorf(name.pos, "unknown function %s()", name.text)
		}
	}
	if err := p.advance(); err != nil { // past "("
		return nil, err
	}
	c := &callNode{pos: name.pos, name: name.text}
	if !p.isPunct(")") {
		for {
			a, err := p.expr()
			if err != nil {
				return nil, err
			}
			c.args = append(c.args, a)
			if !p.isPunct(",") {
				break
			}
			if err := p.advance(); err != nil {
				return nil, err
			}
		}
	}
	if err := p.expect(")"); err != nil {
		return nil, err
	}
	n := len(c.args)
	switch {
	case n < ar.min || (ar.max >= 0 && n > ar.max):
		want := strconv.Itoa(ar.min)
		if ar.max != ar.min {
			want = fmt.Sprintf("%d or %d", ar.min, ar.max)
		}
		return nil, p.lex.errorf(name.pos, "%s() takes %s arguments, not %d", name.text, want, n)
	case name.text == "dict" && n%2 != 0:
		return nil, p.lex.errorf(name.pos, "dict() takes an even number of arguments, keys and values in turn")
	}
	return c, nil
}

// literal reads a literal: a number (with an optional sign), a string, true,
// false, null, or a list of literals.
func (p *parser) literal() (any, error) {
	t := p.tok
	switch {
	case p.isPunct("-"):
		if err := p.advance(); err != nil {
			return nil, err
		}
		if p.tok.kind != tNumber || p.tok.pos != t.pos+1 {
			return nil, p.lex.errorf(t.pos, "there is no unary minus; write a negative number with its sign touching it, as -5")
		}
		f := -p.tok.val.(float64)
		return f, p.advance()
	case t.kind == tNumber:
		return t.val.(float64), p.advance()
	case t.kind == tString:
		return t.text, p.advance()
	case t.kind == tIdent && t.text == "true":
		return true, p.advance()
	case t.kind == tIdent && t.text == "false":
		return false, p.advance()
	case t.kind == tIdent && t.text == "null":
		return nil, p.advance()
	case p.isPunct("["):
		if err := p.advance(); err != nil {
			return nil, err
		}
		list := []any{}
		if !p.isPunct("]") {
			for {
				v, err := p.literal()
				if err != nil {
					return nil, err
				}
				list = append(list, v)
				if !p.isPunct(",") {
					break
				}
				if err := p.advance(); err != nil {
					return nil, err
				}
			}
		}
		if err := p.expect("]"); err != nil {
			return nil, err
		}
		return list, nil
	}
	return nil, p.lex.errorf(t.pos, "a list literal holds only literals; use list(...) for computed values")
}

// walkNodes calls f on n and every node inside it.
func walkNodes(n node, f func(node)) {
	f(n)
	switch t := n.(type) {
	case *callNode:
		for _, a := range t.args {
			walkNodes(a, f)
		}
	case *unaryNode:
		walkNodes(t.x, f)
	case *binNode:
		walkNodes(t.l, f)
		walkNodes(t.r, f)
	}
}

// nodeText prints n back as canonical source text, with single spaces
// around binary operators and none elsewhere, so that two expressions that
// differ only in spacing print alike. The save-time checks use it to compare
// expressions as text, as §4.5 asks for the arguments of you().
func nodeText(n node) string {
	switch t := n.(type) {
	case *litNode:
		if s, ok := t.v.(string); ok {
			return strconv.Quote(s)
		}
		b, err := toJSON(t.v)
		if err != nil {
			return "?"
		}
		return string(b)
	case *pathNode:
		return t.text
	case *callNode:
		args := make([]string, len(t.args))
		for i, a := range t.args {
			args[i] = nodeText(a)
		}
		return t.name + "(" + strings.Join(args, ", ") + ")"
	case *unaryNode:
		return "!" + nodeText(t.x)
	case *binNode:
		return "(" + nodeText(t.l) + " " + t.op + " " + nodeText(t.r) + ")"
	}
	return "?"
}
