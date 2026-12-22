// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package contract

// This file is the effects document of §7.3, the JSON that every execution
// produces, whether an interpreter wrote it or a mechanical rule did, and
// ParseEffectsDoc, step 1 of the validator (§7.4): a strict parse that
// checks everything about a document that needs no world state.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/fpl9000/nl-moo/internal/world"
)

// The ops an effect may have.
const (
	OpSetProp = "set_prop"
	OpMove    = "move"
	OpCreate  = "create"
	OpCall    = "call"
	// OpPropose is the agents' propose op (§11.3). Contracts may declare
	// Proposes from M2, but nothing honors a proposal until M14, so a
	// document holding one is rejected until then.
	OpPropose = "propose"
)

// Results of an execution (§7.3).
const (
	ResultOK     = "ok"
	ResultRefuse = "refuse"
)

// Speech kinds of a message (§7.3, "Speech").
const (
	KindSay   = "say"
	KindEmote = "emote"
)

// MaxNameLength is the longest name a create may give a new object, in
// characters. §4.5 sets this limit for a computed name_expr; M2 applies it
// to literal names too, so the two ways of naming an object agree.
const MaxNameLength = 100

// Effect is one entry of a document's effects list. Which fields are set
// depends on Op:
//
//	set_prop: Obj, Prop, Value (Value may be the JSON null)
//	move:     Obj, To
//	create:   Ref, Parent, Name, and optionally Owner
//	call:     Obj, Method, and optionally Args
//
// Obj, To, Parent and Owner are object selectors, which include literal
// object numbers ("#412") and placeholders ("#new1"); their parsed forms
// are kept beside the text.
type Effect struct {
	Op     string
	Obj    string
	Prop   string
	Value  json.RawMessage
	To     string
	Method string
	Args   map[string]json.RawMessage
	Ref    string
	Parent string
	Name   string
	Owner  string

	obj, to, parent, owner *Selector
}

// Message is one entry of a document's messages list (§7.3).
type Message struct {
	Scope    string            // who hears it: an object selector
	Text     string            // what they read
	Exclude  []string          // object selectors of players left out
	Personal map[string]string // object number -> that reader's own text
	Kind     string            // "say", "emote", or "" for narration
	Words    string            // the speaker's own words, for speech
	HasWords bool              // whether words was present; true exactly when Kind is set

	scope   *Selector
	exclude []*Selector
}

// EffectsDoc is a parsed effects document (§7.3).
type EffectsDoc struct {
	Effects  []Effect
	Messages []Message
	Result   string          // ResultOK or ResultRefuse
	Reason   *string         // nil when absent or null
	Value    json.RawMessage // the returned value (§7.3, "Return values"); nil when absent
}

// fencedJSON finds a Markdown code fence, optionally labelled json, around a
// document. (?s) lets . match newlines.
var fencedJSON = regexp.MustCompile("(?s)```[ \t]*(?:json|JSON)?[ \t]*\r?\n(.*?)\r?\n[ \t]*```")

// ExtractJSON returns the JSON document inside raw interpreter output. Step
// 1 of §7.4 extracts "fenced JSON ... if the model wrapped it in prose", so
// the output may be the document alone, or prose around exactly one fenced
// block. Two fenced blocks are ambiguous and give an error, as does output
// with neither a document nor a fence.
func ExtractJSON(raw []byte) ([]byte, error) {
	t := bytes.TrimSpace(raw)
	if len(t) > 0 && t[0] == '{' {
		return t, nil
	}
	m := fencedJSON.FindAllSubmatch(t, 2)
	switch len(m) {
	case 1:
		return bytes.TrimSpace(m[0][1]), nil
	case 0:
		return nil, fmt.Errorf("%w: the output holds no JSON document", errParse)
	default:
		return nil, fmt.Errorf("%w: the output holds more than one fenced block", errParse)
	}
}

// ParseEffectsDoc reads an effects document, applying every check of §7.4,
// step 1 and of §7.3 that needs no world state:
//
//   - the document is one JSON object, with no unknown fields, no field in
//     the wrong case, and no duplicate keys anywhere;
//   - result is "ok" or "refuse"; a refusal has no effects and no value;
//     reason, if present, is a string or null;
//   - each effect has a known op and exactly the fields that op uses;
//   - each create's ref is a placeholder used by no other create, and a
//     placeholder appears in an effect only after the create that defines
//     it, and in a message only if some create defines it;
//   - each message has a scope and a text; personal's keys are object
//     numbers; kind is "say" or "emote" and comes with words, and words
//     never comes without kind (§7.3, "Speech").
//
// Everything that depends on the world (does the object exist, does the
// contract allow it, may the owner do it) is checked by Validate.
func ParseEffectsDoc(data []byte) (*EffectsDoc, error) {
	if err := checkWellFormed(data); err != nil {
		return nil, err
	}
	top, err := readObject(data, "document", "effects", "messages", "result", "reason", "value")
	if err != nil {
		return nil, err
	}
	doc := &EffectsDoc{}

	result, _, err := top.str("result", true)
	if err != nil {
		return nil, err
	}
	if result != ResultOK && result != ResultRefuse {
		return nil, parseErr("document.result", "want %q or %q, got %q", ResultOK, ResultRefuse, result)
	}
	doc.Result = result
	if r := top.raw("reason"); r != nil && kindOf(r) != "null" {
		s, ok := decodeString(r)
		if !ok {
			return nil, parseErr("document.reason", "want a string or null, got %s", describeKind(r))
		}
		doc.Reason = &s
	}
	if r := top.raw("value"); r != nil {
		if result != ResultOK {
			return nil, parseErr("document.value", "a refusal carries no value (§7.3, \"Return values\")")
		}
		doc.Value = bytes.Clone(r)
	}

	effects, err := top.list("effects")
	if err != nil {
		return nil, err
	}
	if result == ResultRefuse && len(effects) > 0 {
		return nil, parseErr("document.effects", "a refusal has no effects (§7.3)")
	}
	defined := map[string]bool{} // placeholders defined so far
	for i, r := range effects {
		e, err := parseEffect(r, fmt.Sprintf("effects[%d]", i), defined)
		if err != nil {
			return nil, err
		}
		doc.Effects = append(doc.Effects, *e)
	}

	msgs, err := top.list("messages")
	if err != nil {
		return nil, err
	}
	for i, r := range msgs {
		m, err := parseMessage(r, fmt.Sprintf("messages[%d]", i), defined)
		if err != nil {
			return nil, err
		}
		doc.Messages = append(doc.Messages, *m)
	}
	return doc, nil
}

// fieldsOf lists the fields each op allows, "op" included.
var fieldsOf = map[string][]string{
	OpSetProp: {"op", "obj", "prop", "value"},
	OpMove:    {"op", "obj", "to"},
	OpCreate:  {"op", "ref", "parent", "name", "owner"},
	OpCall:    {"op", "obj", "method", "args"},
}

// parseEffect reads one effect. defined holds the placeholders that earlier
// creates defined, and gains this effect's if it is a create.
func parseEffect(r json.RawMessage, where string, defined map[string]bool) (*Effect, error) {
	// Read the op first, allowing every field any op uses, then read again
	// with exactly the fields of that op.
	if kindOf(r) != "map" {
		return nil, parseErr(where, "want a JSON object, got %s", describeKind(r))
	}
	var probe struct {
		Op json.RawMessage `json:"op"`
	}
	_ = json.Unmarshal(r, &probe) // r is a valid object, so this cannot fail
	op, ok := decodeString(probe.Op)
	if probe.Op == nil {
		return nil, parseErr(where, "missing field %q", "op")
	}
	if !ok {
		return nil, parseErr(where+".op", "want a string")
	}
	if op == OpPropose {
		return nil, parseErr(where+".op", "propose is the agents' op (§11.3), which this server does not support yet (M14)")
	}
	allowed, known := fieldsOf[op]
	if !known {
		return nil, parseErr(where+".op", "unknown op %q; want set_prop, move, create or call", op)
	}
	o, err := readObject(r, where, allowed...)
	if err != nil {
		return nil, err
	}
	e := &Effect{Op: op}

	// sel reads an object selector field. Placeholders must already be
	// defined, because an effect may name a new object only after the
	// create that makes it (§7.3).
	sel := func(k string, required bool) (string, *Selector, error) {
		text, present, err := o.str(k, required)
		if err != nil || !present {
			return "", nil, err
		}
		s, err := Parse(text, ObjectSel)
		if err == nil {
			err = s.checkPlace(InEffect, SaveContext{})
		}
		if err != nil {
			return "", nil, parseErr(o.at(k), "%v", err)
		}
		if s.Root == RootPlaceholder && !defined[s.Ref] {
			return "", nil, parseErr(o.at(k), "%s is used before the create that defines it", s.Ref)
		}
		return text, s, nil
	}

	switch op {
	case OpSetProp:
		if e.Obj, e.obj, err = sel("obj", true); err != nil {
			return nil, err
		}
		if e.Prop, _, err = o.str("prop", true); err != nil {
			return nil, err
		}
		if !IsName(e.Prop) {
			return nil, parseErr(o.at("prop"), "%q is not a property name", e.Prop)
		}
		if !o.has("value") {
			return nil, parseErr(where, "missing field %q (write null to clear a property)", "value")
		}
		e.Value = bytes.Clone(o.raw("value"))
	case OpMove:
		if e.Obj, e.obj, err = sel("obj", true); err != nil {
			return nil, err
		}
		if e.To, e.to, err = sel("to", true); err != nil {
			return nil, err
		}
	case OpCreate:
		ref, _, err := o.str("ref", true)
		if err != nil {
			return nil, err
		}
		if !IsPlaceholder(ref) {
			return nil, parseErr(o.at("ref"), "%q is not a placeholder such as #new1", ref)
		}
		if defined[ref] {
			return nil, parseErr(o.at("ref"), "%s is defined twice", ref)
		}
		e.Ref = ref
		if e.Parent, e.parent, err = sel("parent", true); err != nil {
			return nil, err
		}
		if e.Owner, e.owner, err = sel("owner", false); err != nil {
			return nil, err
		}
		if e.Name, _, err = o.str("name", true); err != nil {
			return nil, err
		}
		if strings.TrimSpace(e.Name) == "" || utf8.RuneCountInString(e.Name) > MaxNameLength {
			return nil, parseErr(o.at("name"), "a new object needs a name of 1 to %d characters", MaxNameLength)
		}
		defined[ref] = true // later effects may now use it
	case OpCall:
		if e.Obj, e.obj, err = sel("obj", true); err != nil {
			return nil, err
		}
		if e.Method, _, err = o.str("method", true); err != nil {
			return nil, err
		}
		if !validMethodName(e.Method) {
			return nil, parseErr(o.at("method"), "%q is not a method name", e.Method)
		}
		if o.has("args") {
			if kindOf(o.raw("args")) != "map" {
				return nil, parseErr(o.at("args"), "want a JSON object of named arguments")
			}
			if err := json.Unmarshal(o.raw("args"), &e.Args); err != nil {
				return nil, parseErr(o.at("args"), "%v", err)
			}
			for _, k := range sortedKeys(e.Args) {
				if !IsName(k) {
					return nil, parseErr(o.at("args"), "%q is not an argument name", k)
				}
			}
		}
	}
	return e, nil
}

// parseMessage reads one message.
func parseMessage(r json.RawMessage, where string, defined map[string]bool) (*Message, error) {
	o, err := readObject(r, where, "scope", "text", "exclude", "personal", "kind", "words")
	if err != nil {
		return nil, err
	}
	m := &Message{}
	selector := func(text, at string) (*Selector, error) {
		s, err := Parse(text, ObjectSel)
		if err == nil {
			err = s.checkPlace(InEffect, SaveContext{})
		}
		if err != nil {
			return nil, parseErr(at, "%v", err)
		}
		if s.Root == RootPlaceholder && !defined[s.Ref] {
			return nil, parseErr(at, "%s is not defined by any create in the document", s.Ref)
		}
		return s, nil
	}
	if m.Scope, _, err = o.str("scope", true); err != nil {
		return nil, err
	}
	if m.scope, err = selector(m.Scope, o.at("scope")); err != nil {
		return nil, err
	}
	if m.Text, _, err = o.str("text", true); err != nil {
		return nil, err
	}
	if m.Exclude, err = o.strings("exclude"); err != nil {
		return nil, err
	}
	for i, x := range m.Exclude {
		s, err := selector(x, fmt.Sprintf("%s[%d]", o.at("exclude"), i))
		if err != nil {
			return nil, err
		}
		m.exclude = append(m.exclude, s)
	}
	if o.has("personal") {
		raw := o.raw("personal")
		if kindOf(raw) != "map" {
			return nil, parseErr(o.at("personal"), "want a JSON object from object numbers to text")
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, parseErr(o.at("personal"), "%v", err)
		}
		m.Personal = make(map[string]string, len(fields))
		for _, k := range sortedKeys(fields) {
			if _, err := world.ParseObjID(k); err != nil {
				return nil, parseErr(o.at("personal"), "key %q is not an object number", k)
			}
			s, ok := decodeString(fields[k])
			if !ok {
				return nil, parseErr(o.at("personal"), "the text for %s is not a string", k)
			}
			m.Personal[k] = s
		}
	}
	if m.Kind, _, err = o.str("kind", false); err != nil {
		return nil, err
	}
	if o.has("words") {
		w, ok := decodeString(o.raw("words"))
		if !ok {
			return nil, parseErr(o.at("words"), "the words of speech must be a string")
		}
		m.Words, m.HasWords = w, true
	}
	if err := CheckSpeech(m.Kind, o.has("kind"), m.HasWords); err != nil {
		return nil, parseErr(where, "%v", err)
	}
	return m, nil
}

// CheckSpeech applies §7.3's rules on the speech fields of a message, which
// hold for an effects document and for a rule's MessageTmpl alike (M5 calls
// this when it parses rules): kind, if present, is "say" or "emote" and comes
// with words, and words never comes without kind. hasKind says whether the
// kind field was present at all, so that an empty kind is caught.
func CheckSpeech(kind string, hasKind, hasWords bool) error {
	switch {
	case hasKind && kind != KindSay && kind != KindEmote:
		return fmt.Errorf("a message's kind is %q or %q, not %q", KindSay, KindEmote, kind)
	case hasKind && !hasWords:
		return fmt.Errorf("a message with kind %q must carry words, the speaker's own text", kind)
	case !hasKind && hasWords:
		return fmt.Errorf("words belongs only to speech, a message with kind %q or %q", KindSay, KindEmote)
	}
	return nil
}
