// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package exec

// The snapshot builder (§7.7, item 4; §7.8): what an NL method's prompt
// shows of the world, built from one published snapshot of it.
//
// It resolves the method's Reads selectors, and every object selector in
// its contract whether or not Reads names it (§7.8, "Matching a
// contract"), with the read rights of the method's principal (its owner,
// or the typing player for a method that acts as them, §4.4). Every
// property and engine field that a resolution passes through, including
// every intermediate value of a path, is recorded in the read set of §6,
// so that the writer can tell at commit whether the world has changed
// under the inference. A read selector never fails the snapshot: a part
// that cannot be resolved becomes a marker such as {"unresolved": "not
// readable"}. Every object that appears anywhere in the snapshot, in a
// binding or a value, carries its name and text properties with the
// derived pronoun set (§7.7, item 4), and every $name used is shown with
// the object it names.
//
// The snapshot is one JSON object with four keys, written in the
// canonical form of snapshot.go, so that it is stored once per distinct
// content and so that the prompt built from it can be rebuilt byte for
// byte (§5, "Rebuilding a past prompt"):
//
//	{
//	  "objects":   {"#1023": {"name": "brass lamp", "proper": false, ...}, ...},
//	  "reads":     {"this.genie_present": true, "caller.location": "#77", ...},
//	  "selectors": {"caller.location": "#77", "#412": "#412", ...},
//	  "names":     {"$thing": "#5"}
//	}
//
// An object reference is written as its number, "#77", as values are
// everywhere in NL-MOO (§4.5, "Values"). A fan-out ([*]) followed by more
// steps gives a list of {"element": ..., "value": ...} pairs, so that each
// value says which element it came from; a fan-out with nothing after it,
// or a bare list, gives the list itself.
//
// The caps of §7.8 apply: 20 elements per list unless a fan-out asks for
// more, up to 100; 100 values per read selector; 200 objects per
// snapshot; 4,000 characters per string. Each cut is marked in the
// snapshot, such as "...and 14 more objects".

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"unicode/utf8"

	"github.com/fpl9000/nl-moo/internal/contract"
	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/world"
)

// Snapshot caps (§7.8, "Caps and limits").
const (
	DefaultListCap     = 20   // elements kept per list without an explicit cap
	MaxValuesPerRead   = 100  // values one read selector contributes
	MaxSnapshotObjects = 200  // distinct objects one snapshot describes
	MaxStringLength    = 4000 // characters kept of one string
)

// ReadRecorder receives every read a snapshot makes, for the read set of §6.
// *engine.ReadSet is one.
type ReadRecorder interface {
	// Field records a read of one of obj's engine-maintained fields:
	// name, aliases, location, contents, parent or owner.
	Field(obj world.ObjID, field string)
	// Prop records a read of property name as seen from obj.
	Prop(obj world.ObjID, name string)
}

// SnapshotInput is what BuildSnapshot needs.
type SnapshotInput struct {
	// World is the published snapshot the prompt is built from.
	World *world.World
	// Principal is whose read rights apply (§4.4).
	Principal world.PlayerID
	// Bindings are this, caller, dobj, iobj, args and event.
	Bindings contract.Bindings
	// Player is the typing player, or Nothing; an object the prompt names,
	// so it gets text properties too.
	Player world.ObjID
	// Contract is the method's contract, whose object selectors are
	// resolved; nil is the empty contract.
	Contract *contract.EffectContract
	// Reads are the method's read selectors (§4.3, Reads), in order.
	Reads []string
	// Recorder, if not nil, receives every read.
	Recorder ReadRecorder
}

// BuildSnapshot builds the snapshot of an NL execution, in canonical form.
// It fails only on a bug (a value that cannot be written as JSON); every
// problem with the world or a selector becomes a marker in the snapshot.
func BuildSnapshot(in SnapshotInput) (json.RawMessage, error) {
	b := &builder{in: in, objects: map[string]any{}, names: map[string]any{}}
	// The objects the bindings name come first, so that a full snapshot
	// still describes them.
	for _, id := range []world.ObjID{in.Bindings.This, in.Player, in.Bindings.Caller, in.Bindings.Dobj, in.Bindings.Iobj} {
		b.note(id)
	}
	selectors := map[string]any{}
	for _, text := range contractObjectSelectors(in.Contract) {
		selectors[text] = b.contractObject(text)
	}
	reads := map[string]any{}
	for _, text := range in.Reads {
		reads[text] = b.read(text)
	}
	doc := map[string]any{"objects": b.objects, "reads": reads, "selectors": selectors, "names": b.names}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("exec: writing a snapshot: %w", err)
	}
	return CanonicalJSON(raw)
}

// builder holds the state of one BuildSnapshot.
type builder struct {
	in      SnapshotInput
	objects map[string]any // "#N" -> text properties
	names   map[string]any // "$name" -> "#N" or a marker
	full    bool           // the objects cap has been reached
}

// unresolved is the marker for a part of a read that cannot be resolved
// (§7.8, "Resolving a selector").
func unresolved(why string) map[string]any { return map[string]any{"unresolved": why} }

// errNoObject marks a value that is not an object where one was needed.
var errNoObject = errors.New("not an object")

// note records that the snapshot mentions object id, adding its text
// properties unless it is #-1, not live, already there, or the snapshot is
// full. It reports whether the object is described.
func (b *builder) note(id world.ObjID) bool {
	if id == world.Nothing || id == 0 {
		return false
	}
	key := id.String()
	if _, ok := b.objects[key]; ok {
		return true
	}
	o, ok := b.in.World.Object(id)
	if !ok {
		return false
	}
	if len(b.objects) >= MaxSnapshotObjects {
		b.full = true
		return false
	}
	b.field(id, "name")
	for _, p := range []string{"proper", "plural", "article", "pronouns"} {
		b.prop(id, p)
	}
	tp, err := mech.TextProperties(b.in.World, b.in.Principal, id)
	if err != nil {
		b.objects[key] = map[string]any{"name": truncate(o.Name), "unresolved": err.Error()}
		return true
	}
	tp["name"] = truncate(o.Name)
	b.objects[key] = tp
	return true
}

func (b *builder) field(id world.ObjID, name string) {
	if b.in.Recorder != nil {
		b.in.Recorder.Field(id, name)
	}
}

func (b *builder) prop(id world.ObjID, name string) {
	if b.in.Recorder != nil {
		b.in.Recorder.Prop(id, name)
	}
}

// contractObjectSelectors lists the object selectors of a contract that
// name one object and can be resolved before the execution runs, in the
// order the contract gives them, each once: the object part of each
// WriteRule, each MoveRule's object and destinations, each CreateRule's
// parent, each Messages entry and each CallRule's object. The wildcard,
// created and placeholders name no object yet and are left out.
func contractObjectSelectors(c *contract.EffectContract) []string {
	if c == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(s *contract.Selector) {
		if s == nil {
			return
		}
		switch s.Root {
		case contract.RootWildcard, contract.RootCreated, contract.RootPlaceholder:
			return
		}
		if !seen[s.Text] {
			seen[s.Text] = true
			out = append(out, s.Text)
		}
	}
	for _, w := range c.Writes {
		if w.Prop != nil && w.Prop.Root != contract.RootWildcard {
			add(w.Prop.ObjectPart())
		}
	}
	for _, m := range c.Moves {
		add(m.Object)
		for _, t := range m.To {
			add(t)
		}
	}
	for _, cr := range c.Creates {
		add(cr.Parent)
	}
	for _, m := range c.Messages {
		add(m)
	}
	for _, cl := range c.Calls {
		add(cl.Object)
	}
	return out
}

// contractObject resolves one of the contract's object selectors to "#N",
// or a marker.
func (b *builder) contractObject(text string) any {
	sel, err := contract.Parse(text, contract.ObjectSel)
	if err != nil {
		return unresolved("not an object selector")
	}
	v := b.root(sel)
	steps := sel.Steps
	if sel.Root == contract.RootArgs || sel.Root == contract.RootEvent {
		steps = steps[1:]
	}
	for _, st := range steps {
		if m, ok := v.(map[string]any); ok && isMarker(m) {
			return m
		}
		v = b.step(v, st.Name)
	}
	if m, ok := v.(map[string]any); ok && isMarker(m) {
		return m
	}
	id, ok := asRef(v)
	if !ok {
		return unresolved(errNoObject.Error())
	}
	if id == world.Nothing {
		return unresolved("#-1")
	}
	if !b.in.World.IsLive(id) {
		return unresolved(deadReason(b.in.World, id))
	}
	b.note(id)
	return id.String()
}

// read resolves one read selector to its value in the snapshot.
func (b *builder) read(text string) any {
	sel, err := contract.Parse(text, contract.ReadSel)
	if err != nil {
		return unresolved("not a read selector")
	}
	switch sel.Root {
	case contract.RootWildcard, contract.RootCreated, contract.RootPlaceholder:
		return unresolved("not allowed in reads")
	}
	v := b.root(sel)
	steps := sel.Steps
	if sel.Root == contract.RootArgs || sel.Root == contract.RootEvent {
		steps = steps[1:]
	}
	budget := MaxValuesPerRead
	return b.walk(v, steps, &budget)
}

// root returns the value a selector starts from: an ObjID, a decoded JSON
// value for args and event (after their first step), or a marker.
func (b *builder) root(sel *contract.Selector) any {
	bd := b.in.Bindings
	switch sel.Root {
	case contract.RootThis:
		return bd.This
	case contract.RootCaller:
		return bd.Caller
	case contract.RootDobj:
		return bd.Dobj
	case contract.RootIobj:
		return bd.Iobj
	case contract.RootObjID:
		return sel.ID
	case contract.RootSystem:
		// $name is #0.name, read afresh (§12.1); the snapshot shows which
		// object it named (§7.8 via plan M9).
		key := "$" + sel.Ref
		v := b.step(world.SystemObject, sel.Ref)
		if m, ok := v.(map[string]any); ok && isMarker(m) {
			b.names[key] = m
			return m
		}
		id, ok := asRef(v)
		if !ok {
			m := unresolved(fmt.Sprintf("#0.%s holds %s, not an object", sel.Ref, kindOf(v)))
			b.names[key] = m
			return m
		}
		b.names[key] = id.String()
		b.note(id)
		return id
	case contract.RootArgs, contract.RootEvent:
		m := bd.Args
		if sel.Root == contract.RootEvent {
			if bd.Event == nil {
				return unresolved("event is bound only in hooks")
			}
			m = bd.Event
		}
		if len(sel.Steps) == 0 {
			return unresolved("no field named")
		}
		raw, ok := m[sel.Steps[0].Name]
		if !ok {
			return unresolved("no such argument")
		}
		v, err := decode(raw)
		if err != nil {
			return unresolved("not valid JSON")
		}
		return v
	}
	return unresolved("names no object")
}

// walk applies steps to v and returns the finished value, spending budget,
// the values the read selector may still contribute.
func (b *builder) walk(v any, steps []contract.Step, budget *int) any {
	for i, st := range steps {
		if m, ok := v.(map[string]any); ok && isMarker(m) {
			*budget--
			return m
		}
		if st.Fanout {
			return b.fanout(v, st.Cap, steps[i+1:], budget)
		}
		v = b.step(v, st.Name)
	}
	*budget--
	return b.finish(v, DefaultListCap)
}

// fanout applies rest to each element of the list v (§7.8, "Fan-out in
// Reads").
func (b *builder) fanout(v any, cap int, rest []contract.Step, budget *int) any {
	list, ok := v.([]any)
	if !ok {
		*budget--
		return unresolved("not a list")
	}
	if cap <= 0 {
		cap = DefaultListCap
	}
	out := []any{}
	for i, el := range list {
		left := len(list) - i
		if i >= cap {
			out = append(out, moreMarker(left, list[i:]))
			break
		}
		if *budget <= 0 {
			out = append(out, fmt.Sprintf("...and %d more (a read selector shows at most %d values)", left, MaxValuesPerRead))
			break
		}
		if id, ok := asRef(el); ok && b.in.World.IsLive(id) && !b.note(id) {
			// The snapshot is full: stop expanding (§7.8, "Objects per
			// snapshot").
			out = append(out, fmt.Sprintf("...and %d more (a snapshot describes at most %d objects)", left, MaxSnapshotObjects))
			break
		}
		if len(rest) == 0 {
			*budget--
			out = append(out, b.finish(el, DefaultListCap))
		} else {
			out = append(out, map[string]any{"element": b.finish(el, DefaultListCap), "value": b.walk(el, rest, budget)})
		}
	}
	return out
}

// moreMarker is the marker for the elements of a list left out past its
// cap.
func moreMarker(n int, rest []any) string {
	allObjects := true
	for _, el := range rest {
		if _, ok := asRef(el); !ok {
			allObjects = false
			break
		}
	}
	if allObjects {
		if n == 1 {
			return "...and 1 more object"
		}
		return fmt.Sprintf("...and %d more objects", n)
	}
	if n == 1 {
		return "...and 1 more value"
	}
	return fmt.Sprintf("...and %d more values", n)
}

// step reads one name from v: a field or property of an object, or a key
// of a map. It records the read and returns the value or a marker.
func (b *builder) step(v any, name string) any {
	if id, ok := asRef(v); ok {
		return b.objectStep(id, name)
	}
	if m, ok := v.(map[string]any); ok {
		x, ok := m[name]
		if !ok {
			return unresolved("no such key")
		}
		return x
	}
	return unresolved(fmt.Sprintf("cannot read .%s of %s", name, kindOf(v)))
}

// objectStep reads name from the object id.
func (b *builder) objectStep(id world.ObjID, name string) any {
	w := b.in.World
	if id == world.Nothing {
		return unresolved("#-1")
	}
	o, ok := w.Object(id)
	if !ok {
		return unresolved(deadReason(w, id))
	}
	switch name {
	case "name":
		b.field(id, name)
		return o.Name
	case "aliases":
		b.field(id, name)
		out := make([]any, len(o.Aliases))
		for i, a := range o.Aliases {
			out[i] = a
		}
		return out
	case "location":
		b.field(id, name)
		return o.Location
	case "contents":
		b.field(id, name)
		out := make([]any, len(o.Contents))
		for i, c := range o.Contents {
			out[i] = c
		}
		return out
	case "parent":
		b.field(id, name)
		return o.Parent
	case "owner":
		b.field(id, name)
		return o.Owner
	case "quota":
		// A read-only view of players.quota (§4.2), readable by anyone,
		// which only players have. It has no stamp.
		q, err := w.Quota(id)
		if err != nil || !o.Flags.Has(world.FlagPlayer) {
			return unresolved("no such property")
		}
		return json.Number(strconv.Itoa(q))
	}
	b.prop(id, name)
	if err := w.CheckReadProp(b.in.Principal, id, name); err != nil {
		switch {
		case errors.Is(err, world.ErrNoSuchProperty):
			return unresolved("no such property")
		case errors.Is(err, world.ErrPermission):
			return unresolved("not readable")
		}
		return unresolved("cannot be read")
	}
	p, _, err := w.LookupProp(id, name)
	if err != nil {
		return unresolved("no such property")
	}
	x, err := decode(p.Value)
	if err != nil {
		return unresolved("not valid JSON")
	}
	return x
}

// finish turns a resolved value into what the snapshot holds: object
// references as "#N" (noting each object), strings cut to MaxStringLength,
// lists cut to cap (and lists inside a value to DefaultListCap), maps with
// their values finished.
func (b *builder) finish(v any, cap int) any {
	switch x := v.(type) {
	case world.ObjID:
		b.note(x)
		return x.String()
	case string:
		if id, err := world.ParseObjID(x); err == nil {
			b.note(id)
			return x
		}
		return truncate(x)
	case []any:
		out := []any{}
		for i, el := range x {
			if i >= cap {
				out = append(out, moreMarker(len(x)-i, x[i:]))
				break
			}
			out = append(out, b.finish(el, DefaultListCap))
		}
		return out
	case map[string]any:
		if isMarker(x) {
			return x
		}
		out := make(map[string]any, len(x))
		for k, el := range x {
			out[k] = b.finish(el, DefaultListCap)
		}
		return out
	}
	return v
}

// truncate cuts s to MaxStringLength characters, marking the cut (§7.8,
// "String length").
func truncate(s string) string {
	n := utf8.RuneCountInString(s)
	if n <= MaxStringLength {
		return s
	}
	cut := 0
	for i := range s {
		if cut == MaxStringLength {
			return s[:i] + fmt.Sprintf("...[%s more characters]", groupDigits(n-MaxStringLength))
		}
		cut++
	}
	return s
}

// groupDigits writes n with commas between groups of three digits, as in
// "2,310".
func groupDigits(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// isMarker reports whether m is an unresolved marker.
func isMarker(m map[string]any) bool {
	_, ok := m["unresolved"]
	return ok && len(m) == 1
}

// asRef reports whether v is an object reference: an ObjID, or a string
// that is an object number in canonical form (§4.5, "Values").
func asRef(v any) (world.ObjID, bool) {
	switch x := v.(type) {
	case world.ObjID:
		return x, true
	case string:
		id, err := world.ParseObjID(x)
		return id, err == nil
	}
	return world.Nothing, false
}

// decode decodes a JSON value with numbers kept as written (json.Number).
func decode(raw json.RawMessage) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

// deadReason says why id is not a live object.
func deadReason(w *world.World, id world.ObjID) string {
	if w.IsRecycled(id) {
		return "recycled"
	}
	return "no such object"
}

// kindOf names the kind of a value for markers.
func kindOf(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "a boolean"
	case json.Number, float64:
		return "a number"
	case string:
		return "a string"
	case []any:
		return "a list"
	case map[string]any:
		return "a map"
	}
	return "a value"
}
