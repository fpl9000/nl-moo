// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package engine

import (
	"slices"
	"testing"

	"github.com/fpl9000/nl-moo/internal/world"
)

// Tests of the version stamps of §6 and of read sets.

// TestStampsOfAMove checks that one move bumps exactly three stamps:
// (x, location), (a, contents) and (b, contents) (§6).
func TestStampsOfAMove(t *testing.T) {
	f := newFixture(t)
	s0 := f.e.Snapshot()
	res := f.do(t, func(w *world.World) (Change, error) { return Change{}, w.Move(f.lamp, f.cellar) })
	s1 := res.Snapshot
	bumped := []StampKey{{f.lamp, FieldLocation}, {f.fran, FieldContents}, {f.cellar, FieldContents}}
	for _, k := range bumped {
		if s0.Stamp(k) != 0 || s1.Stamp(k) != 1 {
			t.Errorf("%v: stamp %d -> %d, want 0 -> 1", k, s0.Stamp(k), s1.Stamp(k))
		}
	}
	for _, k := range []StampKey{{f.lamp, "lit"}, {f.lamp, FieldName}, {f.garden, FieldContents}, {f.fran, FieldLocation}} {
		if s1.Stamp(k) != 0 {
			t.Errorf("%v was bumped by a move that does not change it", k)
		}
	}
}

// TestStampsOfProperties checks that a property's stamp moves with its
// value, owner, bits, type and existence, and that a write to one property
// leaves another's alone, which is why §6 stamps per property.
func TestStampsOfProperties(t *testing.T) {
	f := newFixture(t)
	f.do(t, func(w *world.World) (Change, error) {
		return Change{}, w.SetProp(f.lamp, "lit", world.JSONValue(`true`))
	})
	s := f.e.Snapshot()
	if s.Stamp(StampKey{f.lamp, "lit"}) != 1 || s.Stamp(StampKey{f.lamp, "secret"}) != 0 {
		t.Errorf("lit %d, secret %d", s.Stamp(StampKey{f.lamp, "lit"}), s.Stamp(StampKey{f.lamp, "secret"}))
	}
	// Writing the same value again copies the object, so a commit happens,
	// but no stamp may move.
	f.do(t, func(w *world.World) (Change, error) {
		return Change{}, w.SetProp(f.lamp, "lit", world.JSONValue(`true`))
	})
	if f.e.Snapshot().Stamp(StampKey{f.lamp, "lit"}) != 1 {
		t.Error("an equal write bumped the stamp")
	}
	// A new property, a name and aliases.
	f.do(t, func(w *world.World) (Change, error) {
		if err := w.DefineProp(f.lamp, "fuel", world.Property{Value: world.JSONValue(`3`), Owner: f.fran, Perms: world.PropRead}); err != nil {
			return Change{}, err
		}
		if err := w.SetName(f.lamp, "old lamp"); err != nil {
			return Change{}, err
		}
		return Change{}, w.SetAliases(f.lamp, []string{"lamp"})
	})
	s = f.e.Snapshot()
	for _, k := range []StampKey{{f.lamp, "fuel"}, {f.lamp, FieldName}, {f.lamp, FieldAliases}} {
		if s.Stamp(k) != s.Version {
			t.Errorf("%v: stamp %d, want %d", k, s.Stamp(k), s.Version)
		}
	}
}

// TestStampsOfCreateAndRecycle checks that creating an object makes every
// stamp of it new, and bumps the contents of where it is placed, and that
// recycling does the same. No mutator recycles yet (M7), so the recycling
// half drives advance directly.
func TestStampsOfCreateAndRecycle(t *testing.T) {
	f := newFixture(t)
	var coin world.ObjID
	res := f.do(t, func(w *world.World) (Change, error) {
		var err error
		if coin, err = w.Create(5, f.fran, "coin", 0); err != nil {
			return Change{}, err
		}
		return Change{}, w.Move(coin, f.garden)
	})
	v := res.Snapshot.Version
	if res.Snapshot.Stamp(StampKey{coin, "anything"}) != v || res.Snapshot.Stamp(StampKey{f.garden, FieldContents}) != v {
		t.Error("a create did not bump its object's stamps or its room's contents")
	}

	base := res.Snapshot
	tx := world.CommittedTx{Recycled: []world.ObjID{f.lamp}}
	st := base.stamps.advance(base.World, base.World, &tx, v+1)
	if st.get(StampKey{f.lamp, "lit"}) != v+1 || st.get(StampKey{f.fran, FieldContents}) != v+1 {
		t.Error("recycling did not bump the object's stamps and its container's contents")
	}
	if base.Stamp(StampKey{f.lamp, "lit"}) != 0 {
		t.Error("advance changed the published stamps")
	}
}

// TestReadSetOfAnInheritedProperty checks what a read of an inherited
// property records: every slot between the object and the one that
// supplies the value, and the parent fields it went past. A write to the
// ancestor's value, or a new own value on the object, makes the read stale;
// a write to an unrelated property does not.
func TestReadSetOfAnInheritedProperty(t *testing.T) {
	f := newFixture(t)
	var small world.ObjID
	f.do(t, func(w *world.World) (Change, error) {
		var err error
		small, err = w.Create(f.lamp, f.fran, "small lamp", 0) // lit has no c bit, so small inherits it live
		return Change{}, err
	})
	rs := f.e.Snapshot().NewReadSet()
	rs.Prop(small, "lit")
	want := []StampKey{{f.lamp, "lit"}, {small, "lit"}, {small, FieldParent}}
	if got := rs.Keys(); !slices.Equal(got, want) {
		t.Fatalf("recorded %v, want %v", got, want)
	}
	f.do(t, func(w *world.World) (Change, error) {
		return Change{}, w.SetProp(f.lamp, "secret", world.JSONValue(`"plugh"`))
	})
	if st := f.e.Snapshot().Stale(rs); len(st) != 0 {
		t.Errorf("an unrelated write made the read stale: %v", st)
	}
	f.do(t, func(w *world.World) (Change, error) {
		return Change{}, w.SetProp(f.lamp, "lit", world.JSONValue(`true`))
	})
	if st := f.e.Snapshot().Stale(rs); !slices.Equal(st, []StampKey{{f.lamp, "lit"}}) {
		t.Errorf("a write to the ancestor's value: stale %v", st)
	}
	rs = f.e.Snapshot().NewReadSet()
	rs.Prop(small, "lit")
	f.do(t, func(w *world.World) (Change, error) {
		return Change{}, w.SetProp(small, "lit", world.JSONValue(`false`))
	})
	if st := f.e.Snapshot().Stale(rs); !slices.Equal(st, []StampKey{{small, "lit"}}) {
		t.Errorf("a new own value: stale %v", st)
	}

	// A property no object on the chain has: every slot on the chain is
	// recorded, up to the root.
	rs = f.e.Snapshot().NewReadSet()
	rs.Prop(small, "wick")
	if n := rs.Len(); n != 7 { // small, lamp, #5, #1: four slots and three parents
		t.Errorf("a missing property recorded %v", rs.Keys())
	}

	rs2 := f.e.Snapshot().NewReadSet()
	rs2.Prop(f.lamp, "description") // the lamp has its own copy, made by the c bit
	if got := rs2.Keys(); !slices.Equal(got, []StampKey{{f.lamp, "description"}}) {
		t.Errorf("a read of an own value recorded %v", got)
	}
	rs2.Field(f.garden, FieldContents)
	f.do(t, func(w *world.World) (Change, error) { return Change{}, w.Move(f.genie, f.garden) })
	if st := f.e.Snapshot().Stale(rs2); !slices.Equal(st, []StampKey{{f.garden, FieldContents}}) {
		t.Errorf("an arrival in a listed room: stale %v", st)
	}
}
