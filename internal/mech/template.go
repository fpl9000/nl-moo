// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package mech

// This file renders message templates (§4.5, "Templates"): literal text
// with {expr} placeholders, where expr is an expression or a call of one of
// the text functions, and {{ and }} are literal braces. It is deliberately
// not Go's text/template, which has loops, calls methods on its data and has
// a second expression syntax (§4.5).
//
// A placeholder renders its value thus: a string as itself, a number in its
// shortest form, a boolean as true or false, null as "nothing", an object as
// the() renders it, and a list of objects as names() does. A map, or a list
// holding anything but objects, is an error.
//
// The text functions follow §4.5. Three of them, you(), your() and
// yourself(), depend on who reads the message, so a template that uses them
// is rendered once for each object they name that hears the message, and
// once more for everyone else. conj() makes a verb agree with the form in
// which its subject was most recently rendered in the same message: "you",
// a pronoun, or a name.
//
// After rendering, the first letter of the message and the first letter
// after each ".", "!" or "?" followed by a space are capitalized, except a
// letter that came from an object's name or from any other interpolated
// value: capitals at the start of a sentence come only from literal text,
// articles, pronouns and "you" (§4.5, "Capitalization"). Control characters
// are stripped from interpolated values, so that a player-chosen name cannot
// carry terminal escape sequences to other players' screens.

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fpl9000/nl-moo/internal/world"
)

// Limits on one template (§4.5, "Limits").
const (
	MaxTemplateChars  = 1000
	MaxTemplateReader = 4 // distinct objects named with you(), your(), yourself()
)

// Template is a parsed message template.
type Template struct {
	Src   string
	parts []tpart
	// readers are the arguments of you(), your() and yourself(), distinct
	// by source text, in order of appearance.
	readers []node
}

// tpart is literal text or a placeholder.
type tpart struct {
	lit string
	ph  node // nil for literal text
}

// ParseTemplate parses a template and checks it: every placeholder parses,
// text functions appear only alone in a placeholder, and at most four
// distinct objects are named with you(), your() and yourself(), compared as
// source text.
func ParseTemplate(src string) (*Template, error) {
	if len(src) > MaxTemplateChars {
		return nil, fmt.Errorf("the template is %d characters long; the limit is %d", len(src), MaxTemplateChars)
	}
	t := &Template{Src: src}
	var lit strings.Builder
	seen := map[string]bool{}
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '{' && strings.HasPrefix(src[i:], "{{"):
			lit.WriteByte('{')
			i += 2
		case c == '}' && strings.HasPrefix(src[i:], "}}"):
			lit.WriteByte('}')
			i += 2
		case c == '}':
			return nil, fmt.Errorf("at column %d: a lone \"}\"; write }} for a literal brace", i+1)
		case c == '{':
			end := placeholderEnd(src[i+1:])
			if end < 0 {
				return nil, fmt.Errorf("at column %d: a placeholder is not closed with \"}\"", i+1)
			}
			inner := src[i+1 : i+1+end]
			n, err := parseExpr(inner, true)
			if err != nil {
				return nil, fmt.Errorf("in the placeholder at column %d: %v", i+1, err)
			}
			if lit.Len() > 0 {
				t.parts = append(t.parts, tpart{lit: lit.String()})
				lit.Reset()
			}
			t.parts = append(t.parts, tpart{ph: n})
			if c, ok := n.(*callNode); ok && readerFuncs[c.name] {
				key := nodeText(c.args[0])
				if !seen[key] {
					seen[key] = true
					t.readers = append(t.readers, c.args[0])
				}
			}
			i += end + 2
		default:
			lit.WriteByte(c)
			i++
		}
	}
	if lit.Len() > 0 {
		t.parts = append(t.parts, tpart{lit: lit.String()})
	}
	if len(t.readers) > MaxTemplateReader {
		return nil, fmt.Errorf("the template names %d objects with you(), your() and yourself(); the limit is %d", len(t.readers), MaxTemplateReader)
	}
	return t, nil
}

// placeholderEnd returns the index in s of the "}" that closes a
// placeholder, skipping any "}" inside a string literal, so that a
// placeholder such as {parse_json('{"k": 1}')} works; or -1 if there is none.
// A backslash in a string escapes the next character, as in the expression
// language's strings.
func placeholderEnd(s string) int {
	var quote byte // the open string's quote character, or 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0 && c == '\\':
			i++
		case quote != 0 && c == quote:
			quote = 0
		case quote != 0:
		case c == '"' || c == '\'':
			quote = c
		case c == '}':
			return i
		}
	}
	return -1
}

// seg is a piece of rendered text. cap says whether its first letter may be
// capitalized at the start of a sentence.
type seg struct {
	s   string
	cap bool
}

// form is how an object was most recently rendered in a message, for conj().
type form int

const (
	formNone form = iota
	formYou
	formPronoun
	formName
)

// rendering is the state of rendering one template for one reader.
type rendering struct {
	e      *env
	reader world.ObjID // world.Nothing for "everyone else"
	segs   []seg
	forms  map[world.ObjID]form
	plural map[world.ObjID]bool // a pronoun set's plural_verbs, for formPronoun
}

// render renders t for reader.
func (e *env) render(t *Template, reader world.ObjID) (string, error) {
	r := &rendering{e: e, reader: reader, forms: map[world.ObjID]form{}, plural: map[world.ObjID]bool{}}
	for _, p := range t.parts {
		if p.ph == nil {
			r.segs = append(r.segs, seg{s: p.lit, cap: true})
			continue
		}
		if err := r.placeholder(p.ph); err != nil {
			return "", err
		}
	}
	return capitalize(r.segs), nil
}

// placeholder renders one placeholder.
func (r *rendering) placeholder(n node) error {
	if c, ok := n.(*callNode); ok {
		if _, isText := textFuncs[c.name]; isText {
			return r.textFunc(c)
		}
		if c.name == "names" {
			v, err := r.e.eval(c.args[0])
			if err != nil {
				return err
			}
			return r.names(v)
		}
	}
	v, err := r.e.eval(n)
	if err != nil {
		return err
	}
	return r.value(v)
}

// value renders a placeholder's value.
func (r *rendering) value(v any) error {
	switch t := v.(type) {
	case nil:
		r.add("nothing", true)
	case bool:
		r.add(fmt.Sprint(t), false)
	case float64:
		r.add(formatNumber(t), false)
	case string:
		r.add(t, false)
	case world.ObjID:
		return r.the(t)
	case []any:
		return r.names(v)
	default:
		return evalErr("a placeholder cannot render %s", kindName(v))
	}
	return nil
}

// add appends interpolated text, with control characters stripped.
func (r *rendering) add(s string, cap bool) {
	r.segs = append(r.segs, seg{s: stripControl(s), cap: cap})
}

// stripControl removes control characters, and any invalid UTF-8, from s.
func stripControl(s string) string {
	if !strings.ContainsFunc(s, func(c rune) bool { return unicode.IsControl(c) || c == utf8.RuneError }) {
		return s
	}
	return strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || c == utf8.RuneError {
			return -1
		}
		return c
	}, s)
}

// object checks that v is a live object and returns it.
func (r *rendering) object(fn string, v any) (world.ObjID, error) {
	id, ok := v.(world.ObjID)
	if !ok {
		return 0, evalErr("%s() needs an object, not %s", fn, kindName(v))
	}
	if !r.e.w.IsLive(id) {
		return 0, evalErr("%s() needs a live object, not %v", fn, id)
	}
	return id, nil
}

// the renders the definite form of x (§4.5): the name alone for a proper
// name, otherwise "the" and the name.
func (r *rendering) the(x world.ObjID) error {
	t, err := r.e.textProps(x)
	if err != nil {
		return err
	}
	if !t.proper {
		r.add("the ", true)
	}
	r.add(t.name, false)
	r.forms[x] = formName
	return nil
}

// a renders the indefinite form of x (§4.5).
func (r *rendering) a(x world.ObjID) error {
	t, err := r.e.textProps(x)
	if err != nil {
		return err
	}
	if art := t.indefinite(); art != "" {
		r.add(art+" ", true)
	}
	r.add(t.name, false)
	r.forms[x] = formName
	return nil
}

// names renders a list of objects as English, each in its indefinite form:
// "a lamp", "a lamp and some coins", "a lamp, an oak chest and Michelle",
// and "nothing" for an empty list.
func (r *rendering) names(v any) error {
	list, ok := v.([]any)
	if !ok {
		return evalErr("names() needs a list, not %s", kindName(v))
	}
	if err := r.e.charge(len(list)); err != nil {
		return err
	}
	if len(list) == 0 {
		r.add("nothing", true)
		return nil
	}
	for i, x := range list {
		id, err := r.object("names", x)
		if err != nil {
			return err
		}
		switch {
		case i == 0:
		case i == len(list)-1:
			r.add(" and ", true)
		default:
			r.add(", ", true)
		}
		if err := r.a(id); err != nil {
			return err
		}
	}
	return nil
}

// textFunc renders a call of a text function.
func (r *rendering) textFunc(c *callNode) error {
	if err := r.e.charge(1); err != nil {
		return err
	}
	arg, err := r.e.eval(c.args[0])
	if err != nil {
		return err
	}
	x, err := r.object(c.name, arg)
	if err != nil {
		return err
	}
	switch c.name {
	case "the":
		return r.the(x)
	case "a":
		return r.a(x)
	case "subj", "obj", "poss", "possp", "refl":
		return r.pronoun(x, c.name)
	case "you":
		if x == r.reader {
			r.add("you", true)
			r.forms[x] = formYou
			return nil
		}
		return r.the(x)
	case "your":
		if x == r.reader {
			r.add("your", true)
			r.forms[x] = formYou
			return nil
		}
		t, err := r.e.textProps(x)
		if err != nil {
			return err
		}
		if !t.proper {
			r.add("the ", true)
		}
		// The possessive: "'s", or only "'" for a plural name ending in s
		// ("the boots'").
		suffix := "'s"
		if t.plural && strings.HasSuffix(t.name, "s") {
			suffix = "'"
		}
		r.add(t.name, false)
		r.add(suffix, false)
		r.forms[x] = formName
		return nil
	case "yourself":
		if x == r.reader {
			r.add("yourself", true)
			r.forms[x] = formYou
			return nil
		}
		return r.pronoun(x, "refl")
	case "conj":
		return r.conj(c, x)
	}
	return evalErr("internal error: unknown text function %s()", c.name)
}

// pronoun renders one form of x's pronoun set.
func (r *rendering) pronoun(x world.ObjID, which string) error {
	p, err := r.e.pronounsOf(x)
	if err != nil {
		return err
	}
	var s string
	switch which {
	case "subj":
		s = p.subj
	case "obj":
		s = p.obj
	case "poss":
		s = p.poss
	case "possp":
		s = p.possp
	case "refl":
		s = p.refl
	}
	r.add(s, true)
	r.forms[x] = formPronoun
	r.plural[x] = p.pluralVerbs
	return nil
}

// conj renders the verb of conj(x, v) or conj(x, v, s) to agree with x
// (§4.5, "Verb agreement").
func (r *rendering) conj(c *callNode, x world.ObjID) error {
	verb, err := r.stringArg(c, 1)
	if err != nil {
		return err
	}
	var plural bool
	switch r.forms[x] {
	case formYou:
		plural = true
	case formPronoun:
		plural = r.plural[x]
	default:
		t, err := r.e.textProps(x)
		if err != nil {
			return err
		}
		plural = t.plural
	}
	if plural {
		r.add(verb, false)
		return nil
	}
	if len(c.args) == 3 {
		s, err := r.stringArg(c, 2)
		if err != nil {
			return err
		}
		r.add(s, false)
		return nil
	}
	r.add(singular(verb), false)
	return nil
}

func (r *rendering) stringArg(c *callNode, i int) (string, error) {
	v, err := r.e.eval(c.args[i])
	if err != nil {
		return "", err
	}
	s, ok := v.(string)
	if !ok {
		return "", evalErr("%s()'s argument %d must be a string, not %s", c.name, i+1, kindName(v))
	}
	return s, nil
}

// singular makes the singular form of an English verb given in its plural
// form, by the ordinary spelling rules and a small table (§4.5): "take" →
// "takes", "push" → "pushes", "carry" → "carries", "are" → "is".
func singular(v string) string {
	switch v {
	case "are":
		return "is"
	case "have":
		return "has"
	case "do":
		return "does"
	case "go":
		return "goes"
	case "":
		return ""
	}
	lower := strings.ToLower(v)
	for _, end := range []string{"s", "x", "z", "ch", "sh", "o"} {
		if strings.HasSuffix(lower, end) {
			return v + "es"
		}
	}
	if n := len(lower); n >= 2 && lower[n-1] == 'y' && !strings.ContainsRune("aeiou", rune(lower[n-2])) {
		return v[:len(v)-1] + "ies"
	}
	return v + "s"
}

// capitalize joins the segments, capitalizing the first letter of the
// message and the first letter after each ".", "!" or "?" followed by a
// space, but only in a segment that may be capitalized.
func capitalize(segs []seg) string {
	var b strings.Builder
	start := true    // the next letter starts a sentence
	pending := false // a sentence end was just seen; a space confirms it
	for _, sg := range segs {
		for _, c := range sg.s {
			switch {
			case pending && c == ' ':
				start, pending = true, false
			case pending:
				pending = false
			}
			if c == '.' || c == '!' || c == '?' {
				pending = true
			}
			if unicode.IsLetter(c) {
				if start && sg.cap {
					c = unicode.ToUpper(c)
				}
				start = false
			}
			b.WriteRune(c)
		}
	}
	return b.String()
}

// textInfo is what rendering needs to know about an object's name (§4.5,
// "Text properties").
type textInfo struct {
	name    string
	proper  bool
	plural  bool
	article *string // nil when the property is null or absent
}

// indefinite returns the indefinite article of the object, or "" for none.
func (t textInfo) indefinite() string {
	switch {
	case t.proper:
		return ""
	case t.article != nil:
		return *t.article
	case t.plural:
		return "some"
	}
	if c, _ := utf8.DecodeRuneInString(t.name); strings.ContainsRune("aeiouAEIOU", c) {
		return "an"
	}
	return "a"
}

// textProps reads x's name and text properties. A missing text property
// takes its default; one of the wrong type is an error.
func (e *env) textProps(x world.ObjID) (textInfo, error) {
	o, ok := e.w.Object(x)
	if !ok {
		return textInfo{}, evalErr("%v is not a live object", x)
	}
	t := textInfo{name: o.Name}
	for _, p := range []string{"proper", "plural"} {
		v, found, err := e.optionalProp(x, p)
		if err != nil {
			return textInfo{}, err
		}
		if !found || v == nil {
			continue
		}
		b, ok := v.(bool)
		if !ok {
			return textInfo{}, evalErr("%v.%s must be true or false, not %s", x, p, kindName(v))
		}
		if p == "proper" {
			t.proper = b
		} else {
			t.plural = b
		}
	}
	v, found, err := e.optionalProp(x, "article")
	if err != nil {
		return textInfo{}, err
	}
	if found && v != nil {
		s, ok := v.(string)
		if !ok {
			return textInfo{}, evalErr("%v.article must be a string or null, not %s", x, kindName(v))
		}
		t.article = &s
	}
	return t, nil
}

// pronounSet is an object's pronoun forms (§4.5, "Text properties").
type pronounSet struct {
	subj, obj, poss, possp, refl string
	pluralVerbs                  bool
}

var (
	pronounsThey = pronounSet{"they", "them", "their", "theirs", "themselves", true}
	pronounsIt   = pronounSet{"it", "it", "its", "its", "itself", false}
)

// pronounsOf returns x's pronoun set: its pronouns property, or, when that
// is null or absent, they/them for players and plural things and it/its for
// anything else.
func (e *env) pronounsOf(x world.ObjID) (pronounSet, error) {
	v, found, err := e.optionalProp(x, "pronouns")
	if err != nil {
		return pronounSet{}, err
	}
	if !found || v == nil {
		o, _ := e.w.Object(x)
		t, err := e.textProps(x)
		if err != nil {
			return pronounSet{}, err
		}
		if (o != nil && o.Flags.Has(world.FlagPlayer)) || t.plural {
			return pronounsThey, nil
		}
		return pronounsIt, nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return pronounSet{}, evalErr("%v.pronouns must be a map of pronoun forms or null, not %s", x, kindName(v))
	}
	var p pronounSet
	for _, f := range []struct {
		key string
		dst *string
	}{{"subj", &p.subj}, {"obj", &p.obj}, {"poss", &p.poss}, {"possp", &p.possp}, {"refl", &p.refl}} {
		s, ok := m[f.key].(string)
		if !ok {
			return pronounSet{}, evalErr("%v.pronouns needs the string key %q", x, f.key)
		}
		*f.dst = s
	}
	if pv, ok := m["plural_verbs"]; ok {
		b, ok := pv.(bool)
		if !ok {
			return pronounSet{}, evalErr("%v.pronouns.plural_verbs must be true or false", x)
		}
		p.pluralVerbs = b
	}
	return p, nil
}
