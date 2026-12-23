// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package contract

// This file resolves selectors against a world state (§7.8, "Resolving a
// selector"): it starts from the value of the root and applies each step by
// the path rules of §4.5, "Paths". On an object, a step reads an engine
// field (name, aliases, location, contents, parent, owner), the read-only
// quota, or a property, inherited through the parent chain and checked
// against the principal's read rights; on a map, a step reads a key.
// Anything else is an error, deliberately strict, because a misspelled name
// must not quietly become null.
//
// M2 resolves only object selectors, which is what the validator needs.
// Read selectors, with their fan-outs and snapshot caps, are resolved by the
// snapshot builder at M8. Recording each value read, for the freshness
// check of §6, arrives with the stamps at M4.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/fpl9000/nl-moo/internal/world"
)

// Bindings are the values of the roots for one execution (§4.5, "Roots").
type Bindings struct {
	This   world.ObjID // the object the method was found through
	Caller world.ObjID // who invoked it; #-1 for an engine-caused hook
	Dobj   world.ObjID // #-1 when the command has none
	Iobj   world.ObjID // #-1 when the command has none
	// Args holds the named arguments as JSON values: strings for a typed
	// command (§9.1), anything a caller passed for a call (§4.3).
	Args map[string]json.RawMessage
	// Event is a hook's payload (§4.3), nil for every other method.
	Event map[string]json.RawMessage
}

// QuotaSource supplies each player's object quota, the players.quota
// column of §5, which is the only record of it (§4.1). A *world.World is
// one, since it holds the players table in memory (M3).
type QuotaSource interface {
	// Quota returns p's quota: the most objects p may own at once (§12.5).
	Quota(p world.PlayerID) (int, error)
}

// DefaultQuota is the quota of a new player, the default_quota setting of
// §12.5 and §14.4.
const DefaultQuota = 20

// FixedQuota is a QuotaSource that gives every player the same quota, for
// tests that build worlds without accounts.
type FixedQuota int

// Quota returns q for every player.
func (q FixedQuota) Quota(world.PlayerID) (int, error) { return int(q), nil }

// errResolve marks a selector that could not be resolved. The validator
// reports it as a rejection (§7.8: "handled like any other validator
// rejection").
var errResolve = errors.New("cannot resolve")

// resolver resolves selectors against one world state with one principal's
// read rights.
type resolver struct {
	w            *world.World
	who          world.PlayerID         // whose read rights apply
	b            *Bindings              // the roots' values
	placeholders map[string]world.ObjID // #new1 -> the ID it stands for
	quotas       QuotaSource
}

// object resolves s, an object selector, to a live object. A selector that
// ends at #-1 is an error unless allowNothing is set, as it is for a move's
// destination: a move into #-1 is how an object is put nowhere (§4.3).
// RootWildcard and RootCreated cannot be resolved; they are matched by the
// contract check instead.
func (r *resolver) object(s *Selector, allowNothing bool) (world.ObjID, error) {
	fail := func(format string, args ...any) (world.ObjID, error) {
		return world.Nothing, fmt.Errorf("%w %s: %s", errResolve, s.Text, fmt.Sprintf(format, args...))
	}
	var v any
	switch s.Root {
	case RootThis:
		v = r.b.This
	case RootCaller:
		v = r.b.Caller
	case RootDobj:
		v = r.b.Dobj
	case RootIobj:
		v = r.b.Iobj
	case RootObjID:
		v = s.ID
	case RootPlaceholder:
		id, ok := r.placeholders[s.Ref]
		if !ok {
			return fail("%s names no object created by this execution", s.Ref)
		}
		v = id
	case RootSystem:
		// $name is #0.name, read afresh every time (§12.1). #0's
		// properties may hold any type of value (decided Dec 23, 2026),
		// but a $name must name an object, so a map there cannot be
		// stepped into as $name.key: that is an error, as §12.1's
		// "strict errors" asks, and as the expression language's $name
		// already is (mech's system).
		pv, err := r.step(world.SystemObject, s.Ref)
		if err != nil {
			return fail("$%s: %v", s.Ref, err)
		}
		if _, ok := asRef(pv); !ok {
			return fail("$%s: #0.%s holds %s, not an object", s.Ref, s.Ref, describeAny(pv))
		}
		v = pv
	case RootArgs, RootEvent:
		m := r.b.Args
		if s.Root == RootEvent {
			if r.b.Event == nil {
				return fail("event is bound only in hooks")
			}
			m = r.b.Event
		}
		// The first step names a field of the map (Parse ensures there is
		// one).
		raw, ok := m[s.Steps[0].Name]
		if !ok {
			return fail("there is no %s", s.Steps[0].Name)
		}
		dv, err := decodeValue(raw)
		if err != nil {
			return fail("%v", err)
		}
		v = dv
	default:
		return fail("this selector names no single object")
	}
	steps := s.Steps
	if s.Root == RootArgs || s.Root == RootEvent {
		steps = steps[1:]
	}
	for _, st := range steps {
		next, err := r.apply(v, st.Name)
		if err != nil {
			return fail("%v", err)
		}
		v = next
	}
	id, ok := asRef(v)
	if !ok {
		return fail("this is %s, not an object", describeAny(v))
	}
	if id == world.Nothing {
		if allowNothing {
			return id, nil
		}
		return fail("this is #-1, which is no object")
	}
	if !r.w.IsLive(id) {
		if r.w.IsRecycled(id) {
			return fail("%v has been recycled", id)
		}
		return fail("%v does not exist", id)
	}
	return id, nil
}

// apply reads name from v: a field or property of an object, or a key of a
// map.
func (r *resolver) apply(v any, name string) (any, error) {
	if id, ok := asRef(v); ok {
		return r.step(id, name)
	}
	if m, ok := v.(map[string]any); ok {
		x, ok := m[name]
		if !ok {
			return nil, fmt.Errorf("the map has no key %q", name)
		}
		return x, nil
	}
	return nil, fmt.Errorf("cannot read .%s of %s", name, describeAny(v))
}

// step reads name from the object id.
func (r *resolver) step(id world.ObjID, name string) (any, error) {
	if id == world.Nothing {
		return nil, fmt.Errorf("cannot read .%s through #-1", name)
	}
	o, ok := r.w.Object(id)
	if !ok {
		if r.w.IsRecycled(id) {
			return nil, fmt.Errorf("cannot read .%s of %v, which has been recycled", name, id)
		}
		return nil, fmt.Errorf("cannot read .%s of %v, which does not exist", name, id)
	}
	switch name {
	case "name":
		return o.Name, nil
	case "aliases":
		out := make([]any, len(o.Aliases))
		for i, a := range o.Aliases {
			out[i] = a
		}
		return out, nil
	case "location":
		return o.Location, nil
	case "contents":
		out := make([]any, len(o.Contents))
		for i, c := range o.Contents {
			out[i] = c
		}
		return out, nil
	case "parent":
		return o.Parent, nil
	case "owner":
		return o.Owner, nil
	case "quota":
		// quota is a read-only view of players.quota (§4.2), readable by
		// anyone, and only players have one.
		if !o.Flags.Has(world.FlagPlayer) || r.quotas == nil {
			return nil, fmt.Errorf("%v has no quota", id)
		}
		q, err := r.quotas.Quota(id)
		if err != nil {
			return nil, err
		}
		return json.Number(fmt.Sprint(q)), nil
	}
	if err := r.w.CheckReadProp(r.who, id, name); err != nil {
		switch {
		case errors.Is(err, world.ErrNoSuchProperty):
			return nil, fmt.Errorf("%v has no property %q", id, name)
		case errors.Is(err, world.ErrPermission):
			return nil, fmt.Errorf("%v.%s is not readable", id, name)
		}
		return nil, err
	}
	p, _, err := r.w.LookupProp(id, name)
	if err != nil {
		return nil, err
	}
	return decodeValue(p.Value)
}

// decodeValue decodes a JSON value into the generic form the resolver walks:
// map[string]any, []any, string, json.Number, bool or nil.
func decodeValue(raw json.RawMessage) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

// asRef reports whether v is an object reference: an ObjID from an engine
// field, or a string that is an object number in canonical form (§4.5,
// "Values").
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

// describeAny names the kind of a resolved value for error messages.
func describeAny(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "a boolean"
	case json.Number:
		return "a number"
	case string:
		return "a string"
	case []any:
		return "a list"
	case map[string]any:
		return "a map"
	}
	return fmt.Sprintf("%T", v)
}

// sortedKeys returns a map's keys in sorted order, for deterministic loops
// and error messages.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
