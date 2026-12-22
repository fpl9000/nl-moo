// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package world

// Tests for what M2 adds to this package: Fork, schema enforcement, and the
// M1 rework items R4 (built-in names, read-only quota), R5 (#0 is wizard-only)
// and R6 (flags is no longer reserved).

import (
	"errors"
	"slices"
	"testing"
)

// TestForkIsolation: changes to a fork never show in the world it came
// from. (The reverse is not promised: a world must not change while a fork
// of it is in use; see Fork.)
func TestForkIsolation(t *testing.T) {
	f := newFixture(t)
	box := f.create(t, Nothing, f.owner, "box", 0)
	lamp := f.create(t, Nothing, f.owner, "lamp", 0)
	must(t, f.w.DefineProp(lamp, "lit", prop(f.owner, PropRead, `false`)))
	must(t, f.w.Move(lamp, f.room))

	fk := f.w.Fork()
	must(t, fk.Move(lamp, box))
	must(t, fk.SetProp(lamp, "lit", JSONValue(`true`)))
	must(t, fk.DefineProp(box, "color", prop(f.owner, 0, `"red"`)))
	must(t, fk.SetFlags(box, FlagVehicle))
	must(t, fk.SetMethod(box, nlMethod("rattle", f.owner, 0, "Rattle.")))
	made, err := fk.Create(box, f.owner, "child", 0)
	must(t, err)

	// The original is untouched.
	o, _ := f.w.Object(lamp)
	if o.Location != f.room {
		t.Errorf("original lamp moved to %v", o.Location)
	}
	if r, _ := f.w.Object(f.room); !slices.Contains(r.Contents, lamp) {
		t.Errorf("original room lost the lamp: %v", r.Contents)
	}
	if b, _ := f.w.Object(box); len(b.Contents) != 0 || b.Flags != 0 || len(b.Props) != 0 || len(b.Methods) != 0 {
		t.Errorf("original box changed: %+v", b)
	}
	if p, _, _ := f.w.LookupProp(lamp, "lit"); string(p.Value) != "false" {
		t.Errorf("original lamp.lit = %s", p.Value)
	}
	if f.w.IsLive(made) || f.w.NextID() != made {
		t.Errorf("the fork's Create leaked into the original")
	}

	// The fork sees its own changes.
	if o, _ := fk.Object(lamp); o.Location != box {
		t.Errorf("fork lamp at %v", o.Location)
	}
	checkWorld(t, f.w)
	checkWorld(t, fk)

}

// TestForkOfFork: the validator's pattern of keeping a world as a frozen
// view and forking it again to go on changing things. Each fork is isolated
// from the worlds it came from and from its siblings.
func TestForkOfFork(t *testing.T) {
	f := newFixture(t)
	thing := f.create(t, Nothing, f.owner, "thing", 0)
	must(t, f.w.DefineProp(thing, "n", prop(f.owner, 0, `1`)))
	a := f.w.Fork()
	must(t, a.SetProp(thing, "n", JSONValue(`2`)))
	b := a.Fork() // a is now a frozen view
	c := a.Fork()
	must(t, b.SetProp(thing, "n", JSONValue(`3`)))
	must(t, c.SetProp(thing, "n", JSONValue(`4`)))
	for _, c := range []struct {
		w    *World
		want string
	}{{f.w, "1"}, {a, "2"}, {b, "3"}, {c, "4"}} {
		if p, _, _ := c.w.LookupProp(thing, "n"); string(p.Value) != c.want {
			t.Errorf("got %s, want %s", p.Value, c.want)
		}
	}
}

// TestSchemaEnforced: a property's schema is checked by DefineProp, by
// SetProp on the defining object, and by SetProp on a descendant that
// inherits the slot, and CheckInvariants finds a stored value that breaks it.
func TestSchemaEnforced(t *testing.T) {
	f := newFixture(t)
	proto := f.create(t, Nothing, f.owner, "proto", FlagFertile)
	gold := Property{Value: JSONValue(`5`), Owner: f.owner, Perms: PropRead,
		Schema: JSONValue(`{"type":"integer","minimum":0,"maximum":1000000000}`)}
	must(t, f.w.DefineProp(proto, "gold", gold))
	child := f.create(t, proto, f.owner, "child", 0)

	for _, v := range []string{`-1`, `"lots"`, `1.5`, `2000000000`} {
		wantErr(t, f.w.SetProp(proto, "gold", JSONValue(v)), ErrSchema)
		wantErr(t, f.w.SetProp(child, "gold", JSONValue(v)), ErrSchema)
	}
	must(t, f.w.SetProp(child, "gold", JSONValue(`42`)))
	bad := gold
	bad.Value = JSONValue(`-3`)
	wantErr(t, f.w.DefineProp(proto, "silver", bad), ErrSchema)

	// A schema that tries to load another document is refused, so a
	// builder's schema can never make the server read a file or the net.
	for _, ref := range []string{`{"$ref":"file:///etc/passwd"}`, `{"$ref":"https://example.com/s.json"}`} {
		p := Property{Value: JSONValue(`1`), Owner: f.owner, Schema: JSONValue(ref)}
		wantErr(t, f.w.DefineProp(proto, "r", p), ErrBadValue)
	}
	// A reference inside the schema itself is fine.
	local := Property{Value: JSONValue(`3`), Owner: f.owner,
		Schema: JSONValue(`{"$defs":{"n":{"type":"number"}},"$ref":"#/$defs/n"}`)}
	must(t, f.w.DefineProp(proto, "local", local))
	// A null schema means no schema.
	must(t, f.w.DefineProp(proto, "free", Property{Value: JSONValue(`"x"`), Owner: f.owner, Schema: JSONValue(`null`)}))
	checkWorld(t, f.w)

	// Corrupt the stored value behind the World's back.
	o := f.w.objects[proto]
	p := o.Props["gold"]
	p.Value = JSONValue(`-7`)
	o.Props["gold"] = p
	if err := f.w.CheckInvariants(); !errors.Is(err, ErrSchema) {
		t.Fatalf("CheckInvariants = %v, want ErrSchema", err)
	}
}

// TestSystemObjectWizardOnly (R5): no one but a wizard may write or add a
// property of #0, whatever its bits.
func TestSystemObjectWizardOnly(t *testing.T) {
	w := New()
	sys, err := w.Create(Nothing, Nothing, "Wizard?", FlagPlayer|FlagWizard)
	must(t, err)
	if sys != SystemObject {
		t.Fatalf("first object is %v, want #0", sys)
	}
	// #0 here is itself a wizard player, which is enough for this test:
	// what matters is who asks.
	wiz := sys
	player, err := w.Create(Nothing, Nothing, "Fran", FlagPlayer)
	must(t, err)
	must(t, w.DefineProp(SystemObject, "thing", prop(wiz, PropRead|PropWrite, `"#1"`)))

	wantErr(t, w.CheckWriteProp(player, SystemObject, "thing"), ErrPermission)
	wantErr(t, w.CheckDefineProp(player, SystemObject), ErrPermission)
	wantErr(t, w.CheckWriteProp(player, SystemObject, "name"), ErrPermission)
	must(t, w.CheckWriteProp(wiz, SystemObject, "thing"))
	must(t, w.CheckDefineProp(wiz, SystemObject))
	// The w bit still works elsewhere.
	other, err := w.Create(Nothing, wiz, "other", 0)
	must(t, err)
	must(t, w.DefineProp(other, "open", prop(wiz, PropWrite, `1`)))
	must(t, w.CheckWriteProp(player, other, "open"))
}

// TestReservedNamesM2 covers R4 and R6: quota can never be defined, written
// or removed as a property, while flags is now an ordinary name.
func TestReservedNamesM2(t *testing.T) {
	f := newFixture(t)
	thing := f.create(t, Nothing, f.owner, "thing", 0)
	must(t, f.w.DefineProp(thing, "flags", prop(f.owner, 0, `["red"]`)))
	wantErr(t, f.w.DefineProp(thing, "quota", prop(f.owner, 0, `1`)), ErrBadName)
	wantErr(t, f.w.SetProp(thing, "quota", JSONValue(`99`)), ErrNotWritable)
	wantErr(t, f.w.CheckWriteProp(f.wiz, thing, "quota"), ErrNotWritable)
	must(t, f.w.CheckReadProp(f.other, thing, "quota"))

	if !IsReadOnlyName("quota") || !IsReadOnlyName("location") || IsReadOnlyName("name") || IsReadOnlyName("flags") {
		t.Error("IsReadOnlyName is wrong")
	}
	want := []string{"name", "aliases", "description", "proper", "plural", "article", "pronouns", "home", "quota"}
	if got := BuiltinPropNames(); !slices.Equal(got, want) {
		t.Errorf("BuiltinPropNames = %v", got)
	}
	for _, n := range want {
		if !IsBuiltinProp(n) {
			t.Errorf("IsBuiltinProp(%q) = false", n)
		}
	}
	if IsBuiltinProp("flags") || IsObjectField("quota") || !IsObjectField("contents") {
		t.Error("IsBuiltinProp or IsObjectField is wrong")
	}
	checkWorld(t, f.w)
}

// TestDescendantDefiningAndOwnedCount covers two queries the validator uses.
func TestDescendantDefiningAndOwnedCount(t *testing.T) {
	f := newFixture(t)
	a := f.create(t, Nothing, f.owner, "a", FlagFertile)
	b := f.create(t, a, f.owner, "b", FlagFertile)
	c := f.create(t, b, f.other, "c", 0)
	must(t, f.w.DefineProp(c, "lit", prop(f.other, 0, `true`)))
	if d, ok := f.w.DescendantDefining(a, "lit"); !ok || d != c {
		t.Errorf("DescendantDefining(a) = %v, %v", d, ok)
	}
	if _, ok := f.w.DescendantDefining(c, "lit"); ok {
		t.Error("an object is not its own descendant")
	}
	if _, ok := f.w.DescendantDefining(a, "dark"); ok {
		t.Error("found a property nobody defines")
	}
	// f.owner owns a and b; the fixture's players own themselves, which
	// does not count.
	if n := f.w.OwnedCount(f.owner); n != 2 {
		t.Errorf("OwnedCount(owner) = %d, want 2", n)
	}
	if n := f.w.OwnedCount(f.wiz); n != 1 { // the room
		t.Errorf("OwnedCount(wiz) = %d, want 1", n)
	}
}

// TestPropertyType covers §4.2, "A property's type": the type belongs to the
// definition, is fixed by its first value other than null, and never
// changes, so null clears a value and keeps its type.
func TestPropertyType(t *testing.T) {
	f := newFixture(t)
	proto := f.create(t, Nothing, f.owner, "proto", FlagFertile)
	must(t, f.w.DefineProp(proto, "lit", prop(f.owner, PropRead|PropCopy, `false`)))
	must(t, f.w.DefineProp(proto, "note", prop(f.owner, PropRead, `null`)))
	child := f.create(t, proto, f.owner, "child", 0)

	typ := func(obj ObjID, name string) string {
		t.Helper()
		ty, err := f.w.PropType(obj, name)
		must(t, err)
		return ty
	}
	if typ(proto, "lit") != KindBoolean || typ(child, "lit") != KindBoolean || typ(proto, "note") != "" {
		t.Fatal("types after definition")
	}
	// The c bit's copy is an own value and records no type itself.
	if o, _ := f.w.Object(child); o.Props["lit"].Type != "" {
		t.Errorf("own value records the type %q", o.Props["lit"].Type)
	}

	// Null clears a value and keeps the type, on the definition and on an
	// own value alike.
	must(t, f.w.SetProp(proto, "lit", JSONValue(`null`)))
	wantErr(t, f.w.SetProp(proto, "lit", JSONValue(`"on"`)), ErrWrongType)
	must(t, f.w.SetProp(child, "lit", JSONValue(`null`)))
	wantErr(t, f.w.SetProp(child, "lit", JSONValue(`1`)), ErrWrongType)
	must(t, f.w.SetProp(child, "lit", JSONValue(`true`)))

	// A property defined with null takes the type of its first other value,
	// even when that value is written as a descendant's own value, and the
	// type is recorded on the definition.
	must(t, f.w.SetProp(child, "note", JSONValue(`"hello"`)))
	if typ(proto, "note") != KindString {
		t.Fatalf("note's type = %q", typ(proto, "note"))
	}
	if o, _ := f.w.Object(proto); o.Props["note"].Type != KindString || string(o.Props["note"].Value) != "null" {
		t.Errorf("definition slot = %+v", o.Props["note"])
	}
	wantErr(t, f.w.SetProp(proto, "note", JSONValue(`[1]`)), ErrWrongType)
	must(t, f.w.SetProp(proto, "note", JSONValue(`"hi"`)))

	// A definition may name its type, which its value must then have.
	must(t, f.w.DefineProp(proto, "tags", Property{Value: JSONValue(`null`), Owner: f.owner, Type: KindList}))
	wantErr(t, f.w.SetProp(child, "tags", JSONValue(`"x"`)), ErrWrongType)
	wantErr(t, f.w.DefineProp(proto, "bad", Property{Value: JSONValue(`1`), Owner: f.owner, Type: KindList}), ErrWrongType)
	wantErr(t, f.w.DefineProp(proto, "odd", Property{Value: JSONValue(`1`), Owner: f.owner, Type: "integer"}), ErrBadValue)
	checkWorld(t, f.w)

	// CheckInvariants finds the three ways a stored type can be wrong.
	corrupt := []struct {
		name string
		do   func(w *World)
		want error
	}{
		{"own value with a type", func(w *World) {
			p := w.objects[child].Props["lit"]
			p.Type = KindBoolean
			w.objects[child].Props["lit"] = p
		}, ErrInconsistent},
		{"value of another type", func(w *World) {
			p := w.objects[child].Props["lit"]
			p.Value = JSONValue(`"on"`)
			w.objects[child].Props["lit"] = p
		}, ErrWrongType},
		{"typed value on an untyped definition", func(w *World) {
			p := w.objects[proto].Props["lit"]
			p.Type = ""
			p.Value = JSONValue(`true`)
			w.objects[proto].Props["lit"] = p
		}, ErrInconsistent},
	}
	for _, c := range corrupt {
		t.Run(c.name, func(t *testing.T) {
			w := f.w.Fork()
			// Corrupt private copies, never objects shared with f.w.
			w.own(w.objects[child])
			w.own(w.objects[proto])
			c.do(w)
			if err := w.CheckInvariants(); !errors.Is(err, c.want) {
				t.Fatalf("CheckInvariants = %v, want %v", err, c.want)
			}
		})
	}
}
