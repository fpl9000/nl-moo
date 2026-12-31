// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package contract

// This file is the EffectContract of §7.2: the machine-checked envelope of
// everything a method may do. It is stored as JSON in the methods.contract
// column (§5), and ParseContract reads that JSON strictly.

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/fpl9000/nl-moo/internal/world"
)

// Value types a WriteRule or ReturnRule may name (§7.2). The design names
// JSON's types, with "map" for a JSON object, plus "any". It does not name
// a type for object references, which are JSON strings (§4.5, "Values"), so
// M2 adds "object" for a string that is an object number, such as a home or
// a key (recorded in docs/decisions.md for review).
const (
	TypeAny     = "any"
	TypeString  = "string"
	TypeNumber  = "number"
	TypeBoolean = "boolean"
	TypeNull    = "null"
	TypeList    = "list"
	TypeMap     = "map"
	TypeObject  = "object"
)

var validTypes = []string{TypeAny, TypeString, TypeNumber, TypeBoolean, TypeNull, TypeList, TypeMap, TypeObject}

// CompareExact is the one value of a rule's compare field: compare string
// contents exactly in a high-care verification pass (§7.5).
const CompareExact = "exact"

// ValueRule is what a WriteRule and a ReturnRule share: the type of a value
// and the optional bounds on it. Tolerance and Compare are used by the
// high-care verification pass from M10 (§7.5); the validator parses and
// checks them but does not otherwise use them.
type ValueRule struct {
	Type      string      // one of the Type constants
	Range     *[2]float64 // inclusive [low, high]; numbers only; nil if none
	Tolerance *float64    // absolute slack between two passes; numbers only
	Compare   string      // "" or CompareExact; strings only
}

// WriteRule allows writing one property, or with a wildcard many (§7.2,
// "How a WriteRule names a property"; §7.8). It names its object and its
// property in two fields, as a MoveRule or CallRule names its object and a
// set_prop effect names its target, so an effect copies a rule's fields as
// they are: {"object": "this", "prop": "lit"} covers {"obj": "this",
// "prop": "lit"}.
type WriteRule struct {
	Object *Selector // an object selector, or the wildcard * (wizard-owned only)
	Prop   string    // a property name, or the property wildcard * (wizard-owned only)
	ValueRule
}

// PropWildcard is the property wildcard: a WriteRule whose Prop is
// PropWildcard covers any property of its object (§7.8).
const PropWildcard = "*"

// CoversName reports whether the rule's Prop covers the property name: the
// same name, or any name for the property wildcard. Names are
// case-sensitive, as everywhere else (§7.8).
func (w *WriteRule) CoversName(name string) bool {
	return w.Prop == PropWildcard || w.Prop == name
}

// MoveRule allows moving one object to any of a list of destinations.
type MoveRule struct {
	Object *Selector   // an object selector
	To     []*Selector // object selectors
}

// CreateRule allows creating up to Max children of Parent in one execution
// (§7.3, "Creating objects").
type CreateRule struct {
	Parent *Selector // an object selector
	Max    int       // at least 1
}

// CallRule allows calling one method of one object (§8). MayRefuse lets the
// caller see a refusal from such a call and go on (§8.6).
type CallRule struct {
	Object    *Selector // an object selector
	Method    string    // the method's name, matched without regard to case
	MayRefuse bool
}

// SystemSignaturePrefix begins the signature of a hook or of accept, such as
// "system:on_enter" (§4.3): methods that the engine runs on events and that no
// typed command or call reaches.
const SystemSignaturePrefix = "system:"

// Values of RunsAs (§4.4, "Acting as the typing player").
const (
	RunsAsOwner  = "owner"
	RunsAsPlayer = "player"
)

// EffectContract is the machine-enforced envelope of a method's possible
// effects (§7.2). The validator rejects any effect it does not cover, and
// also checks the permissions of every effect independently, so a contract
// can only narrow what a method's owner may do, never widen it.
type EffectContract struct {
	Writes   []WriteRule
	Moves    []MoveRule
	Creates  []CreateRule
	Messages []*Selector // who may be addressed: object selectors
	Calls    []CallRule
	Returns  *ValueRule // the value the method hands back; nil if none
	Random   bool       // may the method use server-supplied draws (§7.6)
	Proposes bool       // may it emit a propose effect (§11.3); wizard-owned only
	RunsAs   string     // RunsAsOwner (the default) or RunsAsPlayer
}

// ParseContract reads a contract from its JSON form, as stored in the
// methods.contract column and shown by @show:
//
//	{"writes":   [{"object": "this", "prop": "lit", "type": "boolean"}],
//	 "moves":    [{"object": "#412", "to": ["caller.location"]}],
//	 "creates":  [{"parent": "$thing", "max": 1}],
//	 "messages": ["caller", "caller.location"],
//	 "calls":    [{"object": "#2078", "method": "debit", "may_refuse": true}],
//	 "returns":  {"type": "number", "range": [1, 100]},
//	 "random":   false, "proposes": false, "runs_as": "owner"}
//
// Every field is optional, and an empty or null input is the empty contract,
// which allows nothing but a refusal. Parsing is strict: unknown fields,
// fields in the wrong case, duplicate keys and values of the wrong type are
// errors, as is the old contract-wide calls_may_fail, which per-call
// may_refuse replaced (§8.6). Every selector is parsed, but where it may
// appear and who may use it are save-time questions answered by Check.
func ParseContract(data []byte) (*EffectContract, error) {
	if k := kindOf(data); k == "" || k == "null" {
		return &EffectContract{RunsAs: RunsAsOwner}, nil
	}
	if err := checkWellFormed(data); err != nil {
		return nil, fmt.Errorf("contract: %w", err)
	}
	top, err := readObject(data, "contract",
		"writes", "moves", "creates", "messages", "calls", "returns", "random", "proposes", "runs_as")
	if err != nil {
		return nil, err
	}
	c := &EffectContract{RunsAs: RunsAsOwner}

	writes, err := top.list("writes")
	if err != nil {
		return nil, err
	}
	for i, r := range writes {
		where := fmt.Sprintf("contract.writes[%d]", i)
		o, err := readObject(r, where, "object", "prop", "type", "range", "tolerance", "compare")
		if err != nil {
			return nil, err
		}
		// prop is read first, so that a rule in the old joined form,
		// {"prop": "this.lit"}, which has no object, gets a message that
		// shows how to split it rather than "missing field object".
		prop, _, err := o.str("prop", true)
		if err != nil {
			return nil, err
		}
		if prop != PropWildcard && !IsName(prop) {
			if obj, name, ok := splitJoinedProp(prop); ok {
				return nil, parseErr(o.at("prop"), "%q is not a property name; name the object and the property separately, as in {\"object\": %q, \"prop\": %q}", prop, obj, name)
			}
			return nil, parseErr(o.at("prop"), "%q is not a property name or the wildcard *", prop)
		}
		obj, err := requiredSelector(o, "object")
		if err != nil {
			return nil, err
		}
		vr, err := parseValueRule(o)
		if err != nil {
			return nil, err
		}
		c.Writes = append(c.Writes, WriteRule{Object: obj, Prop: prop, ValueRule: vr})
	}

	moves, err := top.list("moves")
	if err != nil {
		return nil, err
	}
	for i, r := range moves {
		where := fmt.Sprintf("contract.moves[%d]", i)
		o, err := readObject(r, where, "object", "to")
		if err != nil {
			return nil, err
		}
		obj, err := requiredSelector(o, "object")
		if err != nil {
			return nil, err
		}
		if !o.has("to") {
			return nil, parseErr(where, "missing field %q", "to")
		}
		tos, err := o.strings("to")
		if err != nil {
			return nil, err
		}
		if len(tos) == 0 {
			return nil, parseErr(o.at("to"), "a move rule needs at least one destination")
		}
		mr := MoveRule{Object: obj}
		for j, t := range tos {
			sel, err := Parse(t, ObjectSel)
			if err != nil {
				return nil, parseErr(fmt.Sprintf("%s[%d]", o.at("to"), j), "%v", err)
			}
			mr.To = append(mr.To, sel)
		}
		c.Moves = append(c.Moves, mr)
	}

	creates, err := top.list("creates")
	if err != nil {
		return nil, err
	}
	for i, r := range creates {
		where := fmt.Sprintf("contract.creates[%d]", i)
		o, err := readObject(r, where, "parent", "max")
		if err != nil {
			return nil, err
		}
		parent, err := requiredSelector(o, "parent")
		if err != nil {
			return nil, err
		}
		max, ok, err := o.number("max")
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, parseErr(where, "missing field %q", "max")
		}
		if max != math.Trunc(max) || max < 1 || max > math.MaxInt32 {
			return nil, parseErr(o.at("max"), "want a whole number of at least 1")
		}
		c.Creates = append(c.Creates, CreateRule{Parent: parent, Max: int(max)})
	}

	msgs, err := top.strings("messages")
	if err != nil {
		return nil, err
	}
	for i, m := range msgs {
		sel, err := Parse(m, ObjectSel)
		if err != nil {
			return nil, parseErr(fmt.Sprintf("contract.messages[%d]", i), "%v", err)
		}
		c.Messages = append(c.Messages, sel)
	}

	calls, err := top.list("calls")
	if err != nil {
		return nil, err
	}
	for i, r := range calls {
		where := fmt.Sprintf("contract.calls[%d]", i)
		o, err := readObject(r, where, "object", "method", "may_refuse")
		if err != nil {
			return nil, err
		}
		obj, err := requiredSelector(o, "object")
		if err != nil {
			return nil, err
		}
		m, _, err := o.str("method", true)
		if err != nil {
			return nil, err
		}
		if !validMethodName(m) {
			return nil, parseErr(o.at("method"), "%q is not a method name", m)
		}
		mayRefuse, err := o.boolean("may_refuse")
		if err != nil {
			return nil, err
		}
		c.Calls = append(c.Calls, CallRule{Object: obj, Method: m, MayRefuse: mayRefuse})
	}

	if top.has("returns") {
		o, err := readObject(top.raw("returns"), "contract.returns", "type", "range", "tolerance", "compare")
		if err != nil {
			return nil, err
		}
		vr, err := parseValueRule(o)
		if err != nil {
			return nil, err
		}
		c.Returns = &vr
	}

	if c.Random, err = top.boolean("random"); err != nil {
		return nil, err
	}
	if c.Proposes, err = top.boolean("proposes"); err != nil {
		return nil, err
	}
	runsAs, present, err := top.str("runs_as", false)
	if err != nil {
		return nil, err
	}
	if present {
		if runsAs != RunsAsOwner && runsAs != RunsAsPlayer {
			return nil, parseErr("contract.runs_as", "want %q or %q, got %q", RunsAsOwner, RunsAsPlayer, runsAs)
		}
		c.RunsAs = runsAs
	}
	return c, nil
}

// splitJoinedProp splits a property named the old way, as one dotted path
// such as "this.lit" or "*.*", into its object part and its property name,
// for the message that says how to write it now. ok is false when s does
// not look like such a path.
func splitJoinedProp(s string) (obj, name string, ok bool) {
	i := strings.LastIndexByte(s, '.')
	if i <= 0 || i == len(s)-1 {
		return "", "", false
	}
	obj, name = s[:i], s[i+1:]
	if name != PropWildcard && !IsName(name) {
		return "", "", false
	}
	if _, err := Parse(obj, ObjectSel); err != nil {
		return "", "", false
	}
	return obj, name, true
}

// requiredSelector reads field k of o as an object selector.
func requiredSelector(o *object, k string) (*Selector, error) {
	text, _, err := o.str(k, true)
	if err != nil {
		return nil, err
	}
	sel, err := Parse(text, ObjectSel)
	if err != nil {
		return nil, parseErr(o.at(k), "%v", err)
	}
	return sel, nil
}

// validMethodName reports whether s can name a method in a call: non-empty,
// with no white space at either end and no control characters. Method names
// may contain spaces and "@" (§4.3, §9.3), so they are not §4.5 names.
func validMethodName(s string) bool {
	if s == "" || s[0] == ' ' || s[len(s)-1] == ' ' {
		return false
	}
	for _, r := range s {
		if r < ' ' || r == 0x7f {
			return false
		}
	}
	return true
}

// parseValueRule reads the type, range, tolerance and compare fields that a
// WriteRule and a ReturnRule share, and checks that they fit together: a
// range and a tolerance only on a number, compare only on a string.
func parseValueRule(o *object) (ValueRule, error) {
	var vr ValueRule
	typ, _, err := o.str("type", true)
	if err != nil {
		return vr, err
	}
	if !slices.Contains(validTypes, typ) {
		return vr, parseErr(o.at("type"), "unknown type %q; want one of %v", typ, validTypes)
	}
	vr.Type = typ
	if o.has("range") {
		elems, err := o.list("range")
		if err != nil {
			return vr, err
		}
		if len(elems) != 2 {
			return vr, parseErr(o.at("range"), "a range is [low, high]")
		}
		var r [2]float64
		for i, e := range elems {
			if r[i], err = toNumber(e); err != nil {
				return vr, parseErr(o.at("range"), "%v", err)
			}
		}
		if r[0] > r[1] {
			return vr, parseErr(o.at("range"), "low %v is above high %v", r[0], r[1])
		}
		if typ != TypeNumber {
			return vr, parseErr(o.at("range"), "a range applies only to type number")
		}
		vr.Range = &r
	}
	if tol, ok, err := o.number("tolerance"); err != nil {
		return vr, err
	} else if ok {
		if typ != TypeNumber || tol < 0 {
			return vr, parseErr(o.at("tolerance"), "a tolerance is a number of at least 0, on type number only")
		}
		vr.Tolerance = &tol
	}
	if cmp, ok, err := o.str("compare", false); err != nil {
		return vr, err
	} else if ok {
		if cmp != CompareExact || typ != TypeString {
			return vr, parseErr(o.at("compare"), `compare is "exact", on type string only`)
		}
		vr.Compare = cmp
	}
	return vr, nil
}

// Check applies the save-time checks of §7.2 and §7.8 that a contract can
// fail on its own, without its method's rule or body: every selector is
// checked for its place and for the kind of method (Check, above); the
// property wildcard is allowed only in a wizard-owned contract; no WriteRule
// names an engine field or the read-only quota (§4.2: "@program rejects a
// contract whose Writes names it"); and Proposes needs a wizard-owned
// method (§7.2). M5's rule checks and M7's @program/raw call it.
//
// The rules about RunsAs: player that need the method's signature and x bit
// (it must be a wizard's command method with x clear) are made where those
// are known, in M5's save-time checks.
func (c *EffectContract) Check(ctx SaveContext) error {
	check := func(s *Selector, what string) error {
		if err := s.checkPlace(InContract, ctx); err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		return nil
	}
	for i, w := range c.Writes {
		what := fmt.Sprintf("writes[%d]", i)
		if err := check(w.Object, what+".object"); err != nil {
			return err
		}
		if w.Prop == PropWildcard && !ctx.WizardOwned {
			return fmt.Errorf("%s.prop: only a wizard-owned method's contract may use the property wildcard *", what)
		}
		if world.IsReadOnlyName(w.Prop) {
			return fmt.Errorf("%s.prop: %q cannot be written by any method; it is kept by the server", what, w.Prop)
		}
	}
	for i, m := range c.Moves {
		if err := check(m.Object, fmt.Sprintf("moves[%d].object", i)); err != nil {
			return err
		}
		for j, t := range m.To {
			if err := check(t, fmt.Sprintf("moves[%d].to[%d]", i, j)); err != nil {
				return err
			}
		}
	}
	for i, cr := range c.Creates {
		if err := check(cr.Parent, fmt.Sprintf("creates[%d].parent", i)); err != nil {
			return err
		}
	}
	for i, m := range c.Messages {
		if err := check(m, fmt.Sprintf("messages[%d]", i)); err != nil {
			return err
		}
	}
	for i, cr := range c.Calls {
		if err := check(cr.Object, fmt.Sprintf("calls[%d].object", i)); err != nil {
			return err
		}
	}
	if c.Proposes && !ctx.WizardOwned {
		return fmt.Errorf("proposes: only a wizard-owned method may propose changes (§11.3)")
	}
	return nil
}

// CheckReads applies the save-time checks of §7.8 to a method's Reads: each
// entry parses as a read selector, uses only roots allowed in Reads for its
// kind of method, and stays within the length, fan-out and cap limits.
func CheckReads(reads []string, ctx SaveContext) error {
	for i, r := range reads {
		if _, err := Check(r, ReadSel, InReads, ctx); err != nil {
			return fmt.Errorf("reads[%d]: %w", i, err)
		}
	}
	return nil
}

// CheckValue reports whether v, a raw JSON value, satisfies the rule: its
// type and its range. The save-time checks of a mechanical rule (M5) use it
// for a literal value, as the validator does for every value.
func (vr *ValueRule) CheckValue(v json.RawMessage) error { return vr.checkValue(v) }

// AllowsKind reports whether a value of the given JSON kind ("string",
// "number", "boolean", "null", "list" or "map") could satisfy the rule's
// type. The save-time checks use it for a computed value whose kind is
// evident from its expression (§4.5, "Save-time checks"). An object
// reference is a string, so a string may satisfy the type object.
func (vr *ValueRule) AllowsKind(kind string) bool {
	switch vr.Type {
	case TypeAny, kind:
		return true
	case TypeObject:
		return kind == TypeString
	}
	return false
}

// checkValue reports whether v, a raw JSON value, satisfies the rule: its
// type and its range. It returns nil or an error saying what is wrong.
func (vr *ValueRule) checkValue(v json.RawMessage) error {
	if err := checkType(vr.Type, v); err != nil {
		return err
	}
	if vr.Range != nil {
		n, err := toNumber(v)
		if err != nil {
			return err
		}
		if n < vr.Range[0] || n > vr.Range[1] {
			return fmt.Errorf("%v is outside the range [%v, %v]", n, vr.Range[0], vr.Range[1])
		}
	}
	return nil
}

// checkType reports whether v has the type typ.
func checkType(typ string, v json.RawMessage) error {
	k := kindOf(v)
	switch typ {
	case TypeAny:
		return nil
	case TypeObject:
		if s, ok := decodeString(v); ok {
			if _, err := world.ParseObjID(s); err == nil {
				return nil
			}
		}
		return fmt.Errorf("want an object number such as \"#12\", got %s", describeValue(v))
	case k:
		return nil
	}
	return fmt.Errorf("want type %s, got %s", typ, describeValue(v))
}

// describeValue describes a value for a diagnostic without repeating more
// than a little of it, so a diagnostic never carries much of a value.
func describeValue(v json.RawMessage) string {
	k := kindOf(v)
	switch k {
	case "string", "number", "boolean", "null":
		s := string(v)
		if len(s) > 40 {
			s = s[:37] + "..."
		}
		if k == "null" {
			return "null"
		}
		return fmt.Sprintf("%s %s", describeKind(v), s)
	}
	return describeKind(v)
}
