// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package mech

// This file holds the MechanicalRule of §4.5 ("The Go types") and its strict
// parser. A rule is stored as one JSON object in the methods.rule column
// (§5), with its expressions, selectors and templates as source text, and is
// parsed once, when it is saved or first run; evaluation never re-parses
// text.
//
// Parsing is strict, as §7.4, step 1 requires of effects documents: unknown
// fields and fields in the wrong case are errors, duplicate keys anywhere
// are errors, "v" must be 1, each op carries exactly the fields it uses, and
// so on (§4.5, the paragraph after the Go types). The checks that need the
// method's contract, owner or signature are CheckMethod's (check.go).

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/fpl9000/nl-moo/internal/contract"
)

// Limits on one rule (§4.5, "Limits"), enforced when it is parsed.
const (
	MaxRuleBytes      = 16 * 1024
	MaxCases          = 32
	MaxOutcomeEffects = 16 // per outcome, counting its then branches
	MaxOutcomeCalls   = 8
	MaxOutcomeMsgs    = 8
	MaxThenDepth      = 4
	MaxDraws          = 8
)

// Rule is a parsed MechanicalRule (§4.5).
type Rule struct {
	Version int        // always 1
	Draws   int        // server random draws to make first, 0 to 8
	Cases   []*Case    // tried in order; the first whose guard is true wins
	Else    *Outcome   // used when no guard is true; nil means the default refusal
	Source  string     // the rule's JSON as stored
	all     []*Outcome // every outcome, cases first, for the checks
}

// Case is one guarded branch: its guard and its outcome.
type Case struct {
	When *Expr
	*Outcome
}

// Outcome is what a selected branch produces (§4.5). Its fields map one to
// one onto an effects document's.
type Outcome struct {
	Result   string // contract.ResultOK or contract.ResultRefuse
	Effects  []*EffectTmpl
	Messages []*MessageTmpl
	Reason   string
	Return   *Expr // the value handed back to a caller; nil if none
	where    string
}

// EffectTmpl is an effect whose objects and values are filled in when the
// rule is evaluated. Which fields are set depends on Op, as in §4.5.
type EffectTmpl struct {
	Op string

	Obj      *contract.Selector // set_prop, move, call: the object
	ObjExpr  *Expr              // set_prop, move: a computed object instead
	Prop     string             // set_prop: a literal property name...
	PropExpr *Expr              // ...or a computed one
	Value    json.RawMessage    // set_prop: a literal value (may be null)...
	Expr     *Expr              // ...or a computed one
	To       *contract.Selector // move: the destination

	Method string    // call: the method's name
	Args   []CallArg // call: named arguments, sorted by name
	Then   []*Branch // call: what to do after the callee returns

	Ref      string             // create: the placeholder, "#new1"
	Parent   *contract.Selector // create: the new object's parent
	Name     string             // create: a literal name...
	NameExpr *Expr              // ...or a computed one
	Owner    *contract.Selector // create: another owner (wizard-owned methods only)

	where string
}

// CallArg is one named argument of a call.
type CallArg struct {
	Name string
	Expr *Expr
}

// Branch is one guarded continuation after a call returns (§4.5, "Calls").
type Branch struct {
	When     *Expr
	Effects  []*EffectTmpl
	Messages []*MessageTmpl
	where    string
}

// MessageTmpl is a message whose text is a template.
type MessageTmpl struct {
	Scope   *contract.Selector
	Text    *Template
	Exclude []*contract.Selector
	Kind    string // "say", "emote", or "" for narration
	Words   *Expr  // with Kind only: the speaker's own words
	where   string
}

// Expr is a parsed expression with its source.
type Expr struct {
	Src string
	n   node
}

// ParseRule parses a rule's JSON strictly and checks everything about it that
// needs neither its method nor the world: the format, every expression,
// selector and template, and the limits of §4.5.
func ParseRule(data []byte) (*Rule, error) {
	if len(data) > MaxRuleBytes {
		return nil, fmt.Errorf("the rule is %d bytes of JSON; the limit is %d", len(data), MaxRuleBytes)
	}
	if err := contract.CheckWellFormed(data); err != nil {
		return nil, err
	}
	top, err := readFields(data, "rule", "v", "draws", "cases", "else")
	if err != nil {
		return nil, err
	}
	r := &Rule{Source: string(data)}
	v, err := top.integer("v", true)
	if err != nil {
		return nil, err
	}
	if v != 1 {
		return nil, fmt.Errorf("rule.v: the format version must be 1, not %d", v)
	}
	r.Version = v
	if r.Draws, err = top.integer("draws", false); err != nil {
		return nil, err
	}
	if r.Draws < 0 || r.Draws > MaxDraws {
		return nil, fmt.Errorf("rule.draws: must be 0 to %d, not %d", MaxDraws, r.Draws)
	}
	cases, err := top.list("cases", true)
	if err != nil {
		return nil, err
	}
	if len(cases) > MaxCases {
		return nil, fmt.Errorf("rule.cases: %d cases; the limit is %d", len(cases), MaxCases)
	}
	for i, raw := range cases {
		where := fmt.Sprintf("cases[%d]", i)
		f, err := readFields(raw, where, "when", "result", "effects", "messages", "reason", "return")
		if err != nil {
			return nil, err
		}
		c := &Case{}
		if c.When, err = f.expr("when", true, false); err != nil {
			return nil, err
		}
		if c.Outcome, err = parseOutcome(f, where); err != nil {
			return nil, err
		}
		r.Cases = append(r.Cases, c)
		r.all = append(r.all, c.Outcome)
	}
	if raw, ok := top.fields["else"]; ok {
		f, err := readFields(raw, "else", "result", "effects", "messages", "reason", "return")
		if err != nil {
			return nil, err
		}
		if r.Else, err = parseOutcome(f, "else"); err != nil {
			return nil, err
		}
		r.all = append(r.all, r.Else)
	}
	return r, nil
}

// parseOutcome reads an outcome's fields from f, which may also hold a
// case's "when".
func parseOutcome(f *fields, where string) (*Outcome, error) {
	o := &Outcome{where: where}
	var err error
	if o.Result, err = f.str("result", true); err != nil {
		return nil, err
	}
	if o.Result != contract.ResultOK && o.Result != contract.ResultRefuse {
		return nil, fmt.Errorf("%s.result: want %q or %q, got %q", where, contract.ResultOK, contract.ResultRefuse, o.Result)
	}
	if o.Reason, err = f.str("reason", false); err != nil {
		return nil, err
	}
	if f.has("return") {
		if o.Result != contract.ResultOK {
			return nil, fmt.Errorf("%s.return: only an \"ok\" outcome may return a value (§7.3, \"Return values\")", where)
		}
		if o.Return, err = f.expr("return", true, false); err != nil {
			return nil, err
		}
	}
	if o.Effects, err = parseEffects(f, where, 0); err != nil {
		return nil, err
	}
	if o.Messages, err = parseMessages(f, where); err != nil {
		return nil, err
	}
	// Count the outcome's effects, calls and messages, its branches
	// included (§4.5, "Limits").
	var effects, calls, msgs int
	countBlock(o.Effects, o.Messages, &effects, &calls, &msgs)
	switch {
	case effects > MaxOutcomeEffects:
		return nil, fmt.Errorf("%s: %d effects, counting its then branches; the limit is %d", where, effects, MaxOutcomeEffects)
	case calls > MaxOutcomeCalls:
		return nil, fmt.Errorf("%s: %d calls, counting its then branches; the limit is %d", where, calls, MaxOutcomeCalls)
	case msgs > MaxOutcomeMsgs:
		return nil, fmt.Errorf("%s: %d messages, counting its then branches; the limit is %d", where, msgs, MaxOutcomeMsgs)
	}
	return o, nil
}

// countBlock adds up the effects, calls and messages of a block and of every
// branch inside it.
func countBlock(effects []*EffectTmpl, msgs []*MessageTmpl, ne, nc, nm *int) {
	*ne += len(effects)
	*nm += len(msgs)
	for _, e := range effects {
		if e.Op == contract.OpCall {
			*nc++
			for _, b := range e.Then {
				countBlock(b.Effects, b.Messages, ne, nc, nm)
			}
		}
	}
}

// opFields lists the fields each op allows, "op" included (§4.5).
var opFields = map[string][]string{
	contract.OpSetProp: {"op", "obj", "obj_expr", "prop", "prop_expr", "value", "expr"},
	contract.OpMove:    {"op", "obj", "obj_expr", "to"},
	contract.OpCall:    {"op", "obj", "method", "args", "then"},
	contract.OpCreate:  {"op", "ref", "parent", "name", "name_expr", "owner"},
}

// parseEffects reads the "effects" list of f. depth is how many then
// branches deep the list is.
func parseEffects(f *fields, where string, depth int) ([]*EffectTmpl, error) {
	list, err := f.list("effects", false)
	if err != nil {
		return nil, err
	}
	var out []*EffectTmpl
	for i, raw := range list {
		e, err := parseEffect(raw, fmt.Sprintf("%s.effects[%d]", where, i), depth)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

func parseEffect(raw json.RawMessage, where string, depth int) (*EffectTmpl, error) {
	any, err := readFields(raw, where, "op", "obj", "obj_expr", "prop", "prop_expr", "value", "expr",
		"to", "method", "args", "then", "ref", "parent", "name", "name_expr", "owner")
	if err != nil {
		return nil, err
	}
	op, err := any.str("op", true)
	if err != nil {
		return nil, err
	}
	allowed, ok := opFields[op]
	if !ok {
		if op == contract.OpPropose {
			return nil, fmt.Errorf("%s.op: propose is the agents' op and is not available to rules (§4.5)", where)
		}
		return nil, fmt.Errorf("%s.op: unknown op %q", where, op)
	}
	f, err := readFields(raw, where, allowed...)
	if err != nil {
		return nil, fmt.Errorf("%w (a %s takes only %s)", err, op, strings.Join(allowed[1:], ", "))
	}
	e := &EffectTmpl{Op: op, where: where}
	exactlyOne := func(a, b string) error {
		if f.has(a) == f.has(b) {
			return fmt.Errorf("%s: a %s carries exactly one of %s and %s", where, op, a, b)
		}
		return nil
	}
	switch op {
	case contract.OpSetProp:
		for _, pair := range [][2]string{{"obj", "obj_expr"}, {"prop", "prop_expr"}, {"value", "expr"}} {
			if err := exactlyOne(pair[0], pair[1]); err != nil {
				return nil, err
			}
		}
		if f.has("obj") {
			if e.Obj, err = f.selector("obj"); err != nil {
				return nil, err
			}
		} else if e.ObjExpr, err = f.expr("obj_expr", true, false); err != nil {
			return nil, err
		}
		if f.has("prop") {
			if e.Prop, err = f.str("prop", true); err != nil {
				return nil, err
			}
			if !contract.IsName(e.Prop) {
				return nil, fmt.Errorf("%s.prop: %q is not a property name", where, e.Prop)
			}
		} else if e.PropExpr, err = f.expr("prop_expr", true, false); err != nil {
			return nil, err
		}
		if f.has("value") {
			e.Value = f.fields["value"]
		} else if e.Expr, err = f.expr("expr", true, false); err != nil {
			return nil, err
		}
	case contract.OpMove:
		// A move names its object with a selector or, in a wizard-owned
		// rule whose contract has a MoveRule for *, computes it with
		// obj_expr (§4.5, "Computed names", added Dec 22, 2026).
		if err := exactlyOne("obj", "obj_expr"); err != nil {
			return nil, err
		}
		if f.has("obj") {
			if e.Obj, err = f.selector("obj"); err != nil {
				return nil, err
			}
		} else if e.ObjExpr, err = f.expr("obj_expr", true, false); err != nil {
			return nil, err
		}
		if e.To, err = f.requiredSelector("to"); err != nil {
			return nil, err
		}
	case contract.OpCall:
		if e.Obj, err = f.requiredSelector("obj"); err != nil {
			return nil, err
		}
		if e.Method, err = f.str("method", true); err != nil {
			return nil, err
		}
		if raw, ok := f.fields["args"]; ok {
			af, err := readFields(raw, where+".args")
			if err != nil {
				return nil, err
			}
			for _, k := range af.keys() {
				if !contract.IsName(k) {
					return nil, fmt.Errorf("%s.args: %q is not a name", where, k)
				}
				x, err := af.expr(k, true, false)
				if err != nil {
					return nil, err
				}
				e.Args = append(e.Args, CallArg{Name: k, Expr: x})
			}
		}
		branches, err := f.list("then", false)
		if err != nil {
			return nil, err
		}
		if len(branches) > 0 && depth >= MaxThenDepth {
			return nil, fmt.Errorf("%s.then: then branches nest at most %d deep", where, MaxThenDepth)
		}
		for i, raw := range branches {
			bw := fmt.Sprintf("%s.then[%d]", where, i)
			bf, err := readFields(raw, bw, "when", "effects", "messages")
			if err != nil {
				return nil, err
			}
			b := &Branch{where: bw}
			if b.When, err = bf.expr("when", true, false); err != nil {
				return nil, err
			}
			if b.Effects, err = parseEffects(bf, bw, depth+1); err != nil {
				return nil, err
			}
			if b.Messages, err = parseMessages(bf, bw); err != nil {
				return nil, err
			}
			e.Then = append(e.Then, b)
		}
	case contract.OpCreate:
		if e.Ref, err = f.str("ref", true); err != nil {
			return nil, err
		}
		if !contract.IsPlaceholder(e.Ref) {
			return nil, fmt.Errorf("%s.ref: %q is not a placeholder such as #new1", where, e.Ref)
		}
		if e.Parent, err = f.requiredSelector("parent"); err != nil {
			return nil, err
		}
		if err := exactlyOne("name", "name_expr"); err != nil {
			return nil, err
		}
		if f.has("name") {
			if e.Name, err = f.str("name", true); err != nil {
				return nil, err
			}
			if n := len([]rune(e.Name)); n == 0 || n > contract.MaxNameLength {
				return nil, fmt.Errorf("%s.name: a new object's name is 1 to %d characters", where, contract.MaxNameLength)
			}
		} else if e.NameExpr, err = f.expr("name_expr", true, false); err != nil {
			return nil, err
		}
		if f.has("owner") {
			if e.Owner, err = f.selector("owner"); err != nil {
				return nil, err
			}
		}
	}
	return e, nil
}

// parseMessages reads the "messages" list of f.
func parseMessages(f *fields, where string) ([]*MessageTmpl, error) {
	list, err := f.list("messages", false)
	if err != nil {
		return nil, err
	}
	var out []*MessageTmpl
	for i, raw := range list {
		mw := fmt.Sprintf("%s.messages[%d]", where, i)
		mf, err := readFields(raw, mw, "scope", "text", "exclude", "kind", "words")
		if err != nil {
			return nil, err
		}
		m := &MessageTmpl{where: mw}
		if m.Scope, err = mf.requiredSelector("scope"); err != nil {
			return nil, err
		}
		text, err := mf.str("text", true)
		if err != nil {
			return nil, err
		}
		if m.Text, err = ParseTemplate(text); err != nil {
			return nil, fmt.Errorf("%s.text: %v", mw, err)
		}
		ex, err := mf.list("exclude", false)
		if err != nil {
			return nil, err
		}
		for j, r := range ex {
			var s string
			if err := json.Unmarshal(r, &s); err != nil {
				return nil, fmt.Errorf("%s.exclude[%d]: want a selector string", mw, j)
			}
			sel, err := contract.Parse(s, contract.ObjectSel)
			if err != nil {
				return nil, fmt.Errorf("%s.exclude[%d]: %v", mw, j, err)
			}
			m.Exclude = append(m.Exclude, sel)
		}
		if m.Kind, err = mf.str("kind", false); err != nil {
			return nil, err
		}
		if mf.has("words") {
			if m.Words, err = mf.expr("words", true, false); err != nil {
				return nil, err
			}
		}
		if err := contract.CheckSpeech(m.Kind, mf.has("kind"), mf.has("words")); err != nil {
			return nil, fmt.Errorf("%s: %v", mw, err)
		}
		out = append(out, m)
	}
	return out, nil
}

// fields is one JSON object of a rule, its keys exact.
type fields struct {
	where  string
	fields map[string]json.RawMessage
}

// readFields reads raw as a JSON object whose keys are all in allowed,
// compared exactly. With no allowed keys given, any key is allowed (for a
// call's args). The whole rule has passed contract.CheckWellFormed, so there
// are no duplicate keys.
func readFields(raw json.RawMessage, where string, allowed ...string) (*fields, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, fmt.Errorf("%s: want a JSON object", where)
	}
	if len(allowed) > 0 {
		ok := map[string]bool{}
		for _, a := range allowed {
			ok[a] = true
		}
		for _, k := range sortedKeys(m) {
			if !ok[k] {
				return nil, fmt.Errorf("%s: unknown field %q", where, k)
			}
		}
	}
	return &fields{where: where, fields: m}, nil
}

func (f *fields) has(k string) bool { _, ok := f.fields[k]; return ok }

func (f *fields) keys() []string { return sortedKeys(f.fields) }

func (f *fields) at(k string) string { return f.where + "." + k }

// str reads a string field. An absent optional field is "".
func (f *fields) str(k string, required bool) (string, error) {
	raw, ok := f.fields[k]
	if !ok {
		if required {
			return "", fmt.Errorf("%s: missing", f.at(k))
		}
		return "", nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil || len(raw) == 0 || raw[0] != '"' {
		return "", fmt.Errorf("%s: want a string", f.at(k))
	}
	return s, nil
}

// integer reads a whole-number field. An absent optional field is 0.
func (f *fields) integer(k string, required bool) (int, error) {
	raw, ok := f.fields[k]
	if !ok {
		if required {
			return 0, fmt.Errorf("%s: missing", f.at(k))
		}
		return 0, nil
	}
	var n int
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, fmt.Errorf("%s: want a whole number", f.at(k))
	}
	return n, nil
}

// list reads a list field. An absent optional field is an empty list.
func (f *fields) list(k string, required bool) ([]json.RawMessage, error) {
	raw, ok := f.fields[k]
	if !ok {
		if required {
			return nil, fmt.Errorf("%s: missing", f.at(k))
		}
		return nil, nil
	}
	var l []json.RawMessage
	if err := json.Unmarshal(raw, &l); err != nil || len(raw) == 0 || raw[0] != '[' {
		return nil, fmt.Errorf("%s: want a list", f.at(k))
	}
	return l, nil
}

// expr reads and parses an expression field.
func (f *fields) expr(k string, required, allowText bool) (*Expr, error) {
	s, err := f.str(k, required)
	if err != nil || (!required && !f.has(k)) {
		return nil, err
	}
	n, err := parseExpr(s, allowText)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", f.at(k), err)
	}
	return &Expr{Src: s, n: n}, nil
}

// selector reads an object selector field. Where each root may appear is
// checked by CheckMethod, which knows the kind of method.
func (f *fields) selector(k string) (*contract.Selector, error) {
	s, err := f.str(k, true)
	if err != nil {
		return nil, err
	}
	sel, err := contract.Parse(s, contract.ObjectSel)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", f.at(k), err)
	}
	return sel, nil
}

func (f *fields) requiredSelector(k string) (*contract.Selector, error) {
	if !f.has(k) {
		return nil, fmt.Errorf("%s: missing", f.at(k))
	}
	return f.selector(k)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
