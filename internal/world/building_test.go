// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package world

// Tests of the M7 building mutators in building.go: RemoveMethod and the
// version floor, RemoveProp, Chparent, Recycle, SetOwner and SetPropInfo.

import (
	"errors"
	"slices"
	"testing"
)

func TestRemoveMethodAndVersionFloor(t *testing.T) {
	f := newFixture(t)
	w := f.w
	lamp := f.create(t, Nothing, f.owner, "lamp", 0)
	m := nlMethod("Rub", f.owner, 0, "glow")
	m.Aliases = []string{"polish"}
	must(t, w.SetMethod(lamp, m))
	m.Body = "glow brighter"
	must(t, w.SetMethod(lamp, m)) // version 2
	m.Body = "glow most"
	must(t, w.SetMethod(lamp, m)) // version 3

	// An alias is not a name; MethodAliasOf explains which method has it.
	if _, err := w.RemoveMethod(lamp, "polish"); !errors.Is(err, ErrNoSuchMethod) {
		t.Fatalf("removing an alias: %v", err)
	}
	if got := w.MethodAliasOf(lamp, "POLISH"); got != "Rub" {
		t.Errorf("MethodAliasOf = %q, want Rub", got)
	}

	removed, err := w.RemoveMethod(lamp, "RUB")
	must(t, err)
	if removed.Version != 3 {
		t.Errorf("removed version %d, want 3", removed.Version)
	}
	if _, ok := w.MethodByName(lamp, "rub"); ok {
		t.Fatal("the method is still there")
	}
	if got := w.MethodVersionFloor(lamp, "Rub"); got != 3 {
		t.Errorf("floor %d, want 3", got)
	}
	// A method saved later under the same name continues the numbering.
	must(t, w.SetMethod(lamp, nlMethod("rub", f.owner, 0, "again")))
	if m, _ := w.MethodByName(lamp, "rub"); m.Version != 4 {
		t.Errorf("new method has version %d, want 4", m.Version)
	}
	checkWorld(t, w)
}

func TestRemoveMethodInheritedAndForkIsolation(t *testing.T) {
	f := newFixture(t)
	w := f.w
	proto := f.create(t, Nothing, f.wiz, "proto", FlagFertile)
	must(t, w.SetMethod(proto, nlMethod("rub", f.wiz, 0, "glow")))
	child := f.create(t, proto, f.owner, "child", 0)
	if _, err := w.RemoveMethod(child, "rub"); !errors.Is(err, ErrNotDefinedHere) {
		t.Fatalf("removing an inherited method: %v", err)
	}
	// A fork's floor does not leak into the world it was forked from.
	fork := w.Fork()
	if _, err := fork.RemoveMethod(proto, "rub"); err != nil {
		t.Fatal(err)
	}
	if w.MethodVersionFloor(proto, "rub") != 0 || fork.MethodVersionFloor(proto, "rub") != 1 {
		t.Errorf("floors: world %d, fork %d", w.MethodVersionFloor(proto, "rub"), fork.MethodVersionFloor(proto, "rub"))
	}
	if _, ok := w.MethodByName(proto, "rub"); !ok {
		t.Error("the fork's removal changed the world")
	}
}

func TestRemoveProp(t *testing.T) {
	f := newFixture(t)
	w := f.w
	lamp := f.create(t, Nothing, f.owner, "lamp", FlagFertile)
	must(t, w.DefineProp(lamp, "lit", prop(f.owner, PropRead, `false`)))
	must(t, w.DefineProp(lamp, "description", prop(f.owner, PropRead|PropCopy, `"a lamp"`)))
	a := f.create(t, lamp, f.other, "a", FlagFertile)
	b := f.create(t, a, f.other, "b", 0)
	c := f.create(t, lamp, f.other, "c", 0)
	must(t, w.SetProp(a, "lit", JSONValue(`true`)))
	must(t, w.SetProp(b, "lit", JSONValue(`true`)))

	// Inherited, even with an own value: refused.
	if _, err := w.RemoveProp(a, "lit"); !errors.Is(err, ErrNotDefinedHere) {
		t.Fatalf("removing an inherited property: %v", err)
	}
	if _, err := w.RemoveProp(lamp, "nope"); !errors.Is(err, ErrNoSuchProperty) {
		t.Fatalf("removing a missing property: %v", err)
	}
	for _, name := range []string{"description", "location", "quota", "name"} {
		if _, err := w.RemoveProp(lamp, name); !errors.Is(err, ErrNotWritable) {
			t.Errorf("removing %s: %v, want ErrNotWritable", name, err)
		}
	}

	cleared, err := w.RemoveProp(lamp, "lit")
	must(t, err)
	if !slices.Equal(cleared, []ObjID{a, b}) {
		t.Errorf("cleared %v, want [%v %v]", cleared, a, b)
	}
	for _, id := range []ObjID{lamp, a, b, c} {
		if _, _, err := w.LookupProp(id, "lit"); !errors.Is(err, ErrNoSuchProperty) {
			t.Errorf("%v still has lit: %v", id, err)
		}
	}
	// It can be added again, with no trace of the old type.
	must(t, w.DefineProp(lamp, "lit", prop(f.owner, PropRead, `"yes"`)))
	checkWorld(t, w)
}

func TestChparent(t *testing.T) {
	// root (#R) defines base; P1 below it defines p1, P2 below it defines
	// p2; obj is a child of P1 with a child kid.
	f := newFixture(t)
	w := f.w
	root := f.create(t, Nothing, f.wiz, "root", FlagFertile)
	must(t, w.DefineProp(root, "base", prop(f.wiz, PropRead, `1`)))
	p1 := f.create(t, root, f.wiz, "p1", FlagFertile)
	must(t, w.DefineProp(p1, "p1", prop(f.wiz, PropRead, `1`)))
	p2 := f.create(t, root, f.wiz, "p2", FlagFertile)
	must(t, w.DefineProp(p2, "p2", prop(f.wiz, PropRead, `2`)))
	obj := f.create(t, p1, f.owner, "obj", FlagFertile)
	must(t, w.DefineProp(obj, "mine", prop(f.owner, PropRead, `"m"`)))
	kid := f.create(t, obj, f.owner, "kid", 0)
	must(t, w.SetProp(obj, "p1", JSONValue(`5`)))
	must(t, w.SetProp(kid, "p1", JSONValue(`6`)))
	must(t, w.SetProp(kid, "base", JSONValue(`7`)))
	must(t, w.SetProp(kid, "mine", JSONValue(`"k"`)))

	if got := w.CommonAncestor(p1, p2); got != root {
		t.Errorf("common ancestor %v, want %v", got, root)
	}
	// Loops.
	if _, err := w.Chparent(obj, obj); !errors.Is(err, ErrParentLoop) {
		t.Errorf("onto itself: %v", err)
	}
	if _, err := w.Chparent(obj, kid); !errors.Is(err, ErrParentLoop) {
		t.Errorf("onto a descendant: %v", err)
	}

	removed, err := w.Chparent(obj, p2)
	must(t, err)
	want := []OwnValue{{obj, "p1"}, {kid, "p1"}}
	if !slices.Equal(removed, want) {
		t.Errorf("removed %v, want %v", removed, want)
	}
	o, _ := w.Object(obj)
	if o.Parent != p2 {
		t.Fatalf("parent %v, want %v", o.Parent, p2)
	}
	// Kept: base (at the common ancestor) and mine (defined in the subtree).
	if p, _, _ := w.LookupProp(kid, "base"); string(p.Value) != "7" {
		t.Errorf("kid.base = %s, want 7", p.Value)
	}
	if p, _, _ := w.LookupProp(kid, "mine"); string(p.Value) != `"k"` {
		t.Errorf("kid.mine = %s", p.Value)
	}
	// Gained: p2, read from the new parent with no own value.
	if p, where, err := w.LookupProp(kid, "p2"); err != nil || where != p2 || string(p.Value) != "2" {
		t.Errorf("kid.p2 = %s from %v (%v)", p.Value, where, err)
	}
	if _, _, err := w.LookupProp(kid, "p1"); !errors.Is(err, ErrNoSuchProperty) {
		t.Errorf("kid still has p1: %v", err)
	}
	checkWorld(t, w)
}

func TestChparentClash(t *testing.T) {
	f := newFixture(t)
	w := f.w
	light := f.create(t, Nothing, f.wiz, "generic light", FlagFertile)
	must(t, w.DefineProp(light, "lit", prop(f.wiz, PropRead, `false`)))
	must(t, w.DefineProp(light, "fuel", prop(f.wiz, PropRead, `1`)))
	must(t, w.DefineProp(light, "wick", prop(f.wiz, PropRead, `1`)))
	lamp := f.create(t, Nothing, f.owner, "lamp", FlagFertile)
	cracked := f.create(t, lamp, f.owner, "cracked lamp", 0)
	must(t, w.DefineProp(cracked, "lit", prop(f.owner, PropRead, `true`)))
	must(t, w.DefineProp(lamp, "fuel", prop(f.owner, PropRead, `2`)))
	must(t, w.DefineProp(cracked, "wick", prop(f.owner, PropRead, `2`)))
	// A method of the same name on both chains is fine.
	must(t, w.SetMethod(light, nlMethod("rub", f.wiz, 0, "x")))
	must(t, w.SetMethod(lamp, nlMethod("rub", f.owner, 0, "y")))

	before := w.Fork()
	_, err := w.Chparent(lamp, light)
	var clash *ChparentClash
	if !errors.As(err, &clash) || !errors.Is(err, ErrPropertyExists) {
		t.Fatalf("got %v, want a clash", err)
	}
	// Ordered by defining object, then name: fuel on the lamp first.
	if clash.Prop != "fuel" || clash.Lower != lamp || clash.Upper != light || clash.More != 2 {
		t.Errorf("clash %+v", *clash)
	}
	if d := w.Delta(before); len(d.Objects) != 0 {
		t.Errorf("a refused chparent changed %d objects", len(d.Objects))
	}
	checkWorld(t, w)
}

func TestRecycle(t *testing.T) {
	f := newFixture(t)
	w := f.w
	home := f.create(t, Nothing, f.wiz, "home", FlagRoom)
	thing := f.create(t, Nothing, f.wiz, "generic thing", FlagFertile)
	must(t, w.DefineProp(thing, "weight", prop(f.wiz, PropRead, `1`)))
	box := f.create(t, thing, f.owner, "box", FlagRoom|FlagFertile) // a room, so players can be inside
	must(t, w.DefineProp(box, "shine", prop(f.owner, PropRead, `1`)))
	child := f.create(t, box, f.other, "child box", 0)
	grand := f.create(t, child, f.other, "grandchild", 0)
	must(t, w.SetProp(child, "shine", JSONValue(`2`)))
	must(t, w.SetProp(grand, "shine", JSONValue(`3`)))
	must(t, w.SetProp(child, "weight", JSONValue(`4`)))
	wick := f.create(t, Nothing, f.owner, "wick", 0)
	pebble := f.create(t, Nothing, f.owner, "pebble", 0)
	must(t, w.Move(box, f.room))
	must(t, w.Move(wick, box))
	must(t, w.Move(pebble, wick)) // keeps its own contents
	must(t, w.Move(f.other, box))
	must(t, w.Move(f.owner, box))

	if _, err := w.Recycle(f.owner, nil); !errors.Is(err, ErrPlayerRecycle) {
		t.Fatalf("recycling a player: %v", err)
	}
	homes := map[ObjID]ObjID{f.other: home, f.owner: box} // box is the recycled object
	rep, err := w.Recycle(box, func(p ObjID) ObjID { return homes[p] })
	must(t, err)

	if rep.Location != f.room || rep.Parent != thing {
		t.Errorf("report %+v", rep)
	}
	if !slices.Equal(rep.Children, []ObjID{child}) {
		t.Errorf("children %v", rep.Children)
	}
	if want := []OwnValue{{child, "shine"}, {grand, "shine"}}; !slices.Equal(rep.LostValues, want) {
		t.Errorf("lost %v, want %v", rep.LostValues, want)
	}
	if want := []Moved{{f.owner, box, Nothing}, {f.other, box, home}}; !slices.Equal(rep.SentHome, want) {
		t.Errorf("sent home %v, want %v", rep.SentHome, want)
	}
	if !slices.Equal(rep.ToNowhere, []ObjID{wick}) {
		t.Errorf("to nowhere %v", rep.ToNowhere)
	}
	if !w.IsRecycled(box) || w.IsLive(box) {
		t.Fatal("box not recycled")
	}
	if o, _ := w.Object(child); o.Parent != thing {
		t.Errorf("child's parent %v, want %v", o.Parent, thing)
	}
	if p, _, _ := w.LookupProp(child, "weight"); string(p.Value) != "4" {
		t.Errorf("child kept weight? %s", p.Value)
	}
	if o, _ := w.Object(pebble); o.Location != wick {
		t.Errorf("pebble left the wick")
	}
	room, _ := w.Object(f.room)
	if slices.Contains(room.Contents, box) {
		t.Error("the room still lists the box")
	}
	// The number is never reused, and a value naming it cannot be written.
	next := f.create(t, Nothing, f.owner, "new", 0)
	if next == box {
		t.Error("number reused")
	}
	if err := w.SetProp(child, "weight", JSONValue(`"`+box.String()+`"`)); err == nil {
		t.Error("wrote a reference to a recycled object")
	}
	checkWorld(t, w)
}

func TestRecycleRoot(t *testing.T) {
	f := newFixture(t)
	w := f.w
	root := f.create(t, Nothing, f.wiz, "root", FlagFertile)
	must(t, w.DefineProp(root, "r", prop(f.wiz, PropRead|PropCopy, `1`)))
	kid := f.create(t, root, f.owner, "kid", 0) // gets its own copy of r (c bit)
	rep, err := w.Recycle(root, nil)
	must(t, err)
	if o, _ := w.Object(kid); o.Parent != Nothing {
		t.Errorf("kid's parent %v", o.Parent)
	}
	if len(rep.LostValues) != 1 || rep.LostValues[0] != (OwnValue{kid, "r"}) {
		t.Errorf("lost %v", rep.LostValues)
	}
	checkWorld(t, w)
}

func TestRoomOf(t *testing.T) {
	f := newFixture(t)
	w := f.w
	bag := f.create(t, Nothing, f.owner, "bag", 0)
	coin := f.create(t, Nothing, f.owner, "coin", 0)
	must(t, w.Move(f.owner, f.room))
	must(t, w.Move(bag, f.owner))
	must(t, w.Move(coin, bag))
	if got := w.RoomOf(coin); got != f.room {
		t.Errorf("RoomOf(coin) = %v, want %v", got, f.room)
	}
	if got := w.RoomOf(f.room); got != Nothing {
		t.Errorf("RoomOf(room) = %v, want nothing", got)
	}
}

func TestSetOwnerAndPropInfo(t *testing.T) {
	f := newFixture(t)
	w := f.w
	proto := f.create(t, Nothing, f.wiz, "proto", FlagFertile)
	must(t, w.DefineProp(proto, "p", prop(f.wiz, PropRead, `1`)))
	lamp := f.create(t, proto, f.owner, "lamp", 0)
	must(t, w.DefineProp(lamp, "lit", prop(f.owner, PropRead, `false`)))

	must(t, w.SetOwner(lamp, f.other))
	o, _ := w.Object(lamp)
	if o.Owner != f.other || o.Props["lit"].Owner != f.owner {
		t.Errorf("owner %v, lit owner %v", o.Owner, o.Props["lit"].Owner)
	}
	if err := w.SetOwner(lamp, f.room); !errors.Is(err, ErrBadOwner) {
		t.Errorf("owner a room: %v", err)
	}
	must(t, w.SetPropInfo(lamp, "lit", f.other, PropRead|PropWrite))
	if p := w.objects[lamp].Props["lit"]; p.Owner != f.other || p.Perms != PropRead|PropWrite {
		t.Errorf("lit %+v", p)
	}
	if err := w.SetPropInfo(lamp, "p", f.owner, 0); !errors.Is(err, ErrNotDefinedHere) {
		t.Errorf("inherited: %v", err)
	}
	if err := w.SetPropInfo(lamp, "zzz", f.owner, 0); !errors.Is(err, ErrNoSuchProperty) {
		t.Errorf("missing: %v", err)
	}
	checkWorld(t, w)
}
