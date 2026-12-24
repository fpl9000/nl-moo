// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package mech_test

// Tests of the shipped mechanical commands (§12.1; plan M5): each one's
// success path and each guard.

import (
	"testing"

	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/world"
)

// TestShippedMethodBits: every shipped method has its r bit set and its x
// bit clear and belongs to #2 (§12.1; §4.4), and a new method gets the r
// bit by default.
func TestShippedMethodBits(t *testing.T) {
	f := newFx(t)
	n := 0
	for id := world.ObjID(0); id <= 14; id++ {
		o, _ := f.w.Object(id)
		for _, m := range o.Methods {
			n++
			if m.Perms != world.MethodRead || m.Owner != f.wiz {
				t.Errorf("%v:%s has bits %q and owner %v, want r and #2", id, m.Name, m.Perms, m.Owner)
			}
			if kind, _ := m.Kind(); kind != world.Mechanical {
				t.Errorf("%v:%s is %v", id, m.Name, kind)
			}
		}
	}
	if n != 25 { // 21 from M5 and M6, M7's four command methods on #7, #6's examine, less whisper, now a built-in
		t.Errorf("%d shipped methods, want 25", n)
	}
	f.method(t, f.lamp, f.fran, "rub", "this none none", 0, `{}`, `{"v": 1, "cases": [], "else": {"result": "ok"}}`)
	m, _, err := f.w.LookupMethod(f.lamp, "rub")
	must(t, err)
	if m.Perms != world.MethodRead {
		t.Errorf("a new method has bits %q, want r", m.Perms)
	}
	// Clearing it is an edit of the method, which keeps what it is given.
	f.method(t, f.lamp, f.fran, "rub", "this none none", 0, `{}`, `{"v": 1, "cases": [], "else": {"result": "ok"}}`)
	if m, _, _ := f.w.LookupMethod(f.lamp, "rub"); m.Perms != 0 || m.Version != 2 {
		t.Errorf("an edit clearing r: bits %q, version %d", m.Perms, m.Version)
	}
}

func TestTake(t *testing.T) {
	f := newFx(t)
	expect(t, f.do(t, f.fran, cmd{this: f.lamp, verb: "take"}), mech.Done,
		r(f.room)+": Fran takes the brass lamp.",
		r(f.fran)+"> You take the brass lamp.")
	if f.loc(t, f.lamp) != f.fran {
		t.Fatal("the lamp is not in Fran's hands")
	}
	// Guards, in order.
	expect(t, f.do(t, f.fran, cmd{this: f.lamp, verb: "take"}), mech.Refused,
		r(f.fran)+": You already have the brass lamp.")
	boots := f.create(t, 5, f.fran, "boots", 0, f.hall)
	f.set(t, boots, "plural", "true")
	expect(t, f.do(t, f.fran, cmd{this: boots, verb: "take"}), mech.Refused,
		r(f.fran)+": The boots are not here.")
	anvil := f.create(t, 5, f.wiz, "anvil", 0, f.room)
	f.set(t, anvil, "takeable", "false")
	expect(t, f.do(t, f.fran, cmd{this: anvil, verb: "take"}), mech.Refused,
		r(f.fran)+": The anvil won't budge.")
	for i := 0; i < 9; i++ {
		f.create(t, 5, f.fran, "pebble", 0, f.fran)
	}
	pebble := f.create(t, 5, f.fran, "pebble", 0, f.room)
	expect(t, f.do(t, f.fran, cmd{this: pebble, verb: "take"}), mech.Refused,
		r(f.fran)+": Your hands are full.")
	// An alias reaches the same method: the parser (M6) looks it up, and
	// code calls a method by its name.
	m, _, err := f.w.LookupMethod(f.lamp, "take")
	must(t, err)
	if len(m.Aliases) != 3 || m.Aliases[2] != "pick up" {
		t.Errorf("take's aliases are %q", m.Aliases)
	}
}

func TestDrop(t *testing.T) {
	f := newFx(t)
	expect(t, f.do(t, f.fran, cmd{this: f.lamp, verb: "drop"}), mech.Refused,
		r(f.fran)+": You don't have the brass lamp.")
	f.do(t, f.fran, cmd{this: f.lamp, verb: "take"})
	expect(t, f.do(t, f.fran, cmd{this: f.lamp, verb: "drop"}), mech.Done,
		r(f.room)+": Fran drops the brass lamp.",
		r(f.fran)+"> You drop the brass lamp.")
	if f.loc(t, f.lamp) != f.room {
		t.Error("the lamp is not on the floor")
	}
}

func TestGive(t *testing.T) {
	f := newFx(t)
	f.do(t, f.fran, cmd{this: f.lamp, verb: "take"})
	// One message, rendered for each reader (§4.5).
	expect(t, f.do(t, f.fran, cmd{this: f.lamp, verb: "give", prep: "to", iobj: f.michelle}), mech.Done,
		r(f.room)+": Fran gives the brass lamp to Michelle.",
		r(f.fran)+"> You give the brass lamp to Michelle.",
		r(f.michelle)+"> Fran gives the brass lamp to you.")
	if f.loc(t, f.lamp) != f.michelle {
		t.Fatal("Michelle does not have the lamp")
	}
	expect(t, f.do(t, f.fran, cmd{this: f.lamp, verb: "give", prep: "to", iobj: f.michelle}), mech.Refused,
		r(f.fran)+": You don't have the brass lamp.")
	expect(t, f.do(t, f.michelle, cmd{this: f.lamp, verb: "give", prep: "to"}), mech.Refused,
		r(f.michelle)+": Give the brass lamp to whom?")
	expect(t, f.do(t, f.michelle, cmd{this: f.lamp, verb: "give", prep: "to", iobj: f.michelle}), mech.Refused,
		r(f.michelle)+": You already have the brass lamp.")
	expect(t, f.do(t, f.michelle, cmd{this: f.lamp, verb: "give", prep: "to", iobj: f.chest}), mech.Refused,
		r(f.michelle)+": The oak chest can't take the brass lamp.")
	must(t, f.w.Move(f.fran, f.hall))
	expect(t, f.do(t, f.michelle, cmd{this: f.lamp, verb: "give", prep: "to", iobj: f.fran}), mech.Refused,
		r(f.michelle)+": Fran is not here.")
}

func TestPut(t *testing.T) {
	f := newFx(t)
	putIn := func(phrase string) cmd {
		return cmd{this: f.chest, verb: "put", prep: "in", args: map[string]string{"verb": "put",
			"dobjstr": phrase, "prepstr": "in", "iobjstr": "chest", "argstr": phrase + " in chest", "in": "chest"}}
	}
	expect(t, f.do(t, f.fran, putIn("")), mech.Refused,
		r(f.fran)+": Put what in the oak chest?")
	// A phrase that matched nothing in reach: the message says so, and
	// reads right with or without an article (no "Put what" for a thing
	// the player named).
	expect(t, f.do(t, f.fran, putIn("sword")), mech.Refused,
		r(f.fran)+": You don't have any sword.")
	expect(t, f.do(t, f.fran, putIn("the sword")), mech.Refused,
		r(f.fran)+": You don't have the sword.")
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "put", dobj: f.lamp, prep: "in"}), mech.Refused,
		r(f.fran)+": You don't have the brass lamp.")
	f.do(t, f.fran, cmd{this: f.lamp, verb: "take"})
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "put", dobj: f.lamp, prep: "in"}), mech.Refused,
		r(f.fran)+": The oak chest is closed.")
	f.do(t, f.fran, cmd{this: f.chest, verb: "open"})
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "put", dobj: f.lamp, prep: "in"}), mech.Done,
		r(f.room)+": Fran puts the brass lamp in the oak chest.",
		r(f.fran)+"> You put the brass lamp in the oak chest.")

	// A container inside itself, and a container inside what it would hold.
	f.do(t, f.fran, cmd{this: f.chest, verb: "take"})
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "put", dobj: f.chest, prep: "in"}), mech.Refused,
		r(f.fran)+": You can't put the oak chest inside itself.")
	sack := f.create(t, 6, f.fran, "sack", 0, f.fran)
	f.set(t, sack, "open", "true")
	must(t, f.w.Move(f.chest, sack))
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "put", dobj: sack, prep: "in"}), mech.Refused,
		r(f.fran)+": The oak chest is inside the sack.")
	// A container out of reach.
	box := f.create(t, 6, f.fran, "box", 0, f.hall)
	expect(t, f.do(t, f.fran, cmd{this: box, verb: "put", dobj: sack, prep: "in"}), mech.Refused,
		r(f.fran)+": The box is not here.")
}

func TestOpenClose(t *testing.T) {
	f := newFx(t)
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "close"}), mech.Refused,
		r(f.fran)+": The oak chest is already closed.")
	pebble := f.create(t, 5, f.wiz, "pebble", 0, world.Nothing)
	must(t, f.w.Move(pebble, f.chest))
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "open"}), mech.Done,
		r(f.room)+": Fran opens the oak chest.",
		r(f.fran)+"> You open the oak chest.",
		r(f.fran)+": Inside you see a pebble.")
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "open"}), mech.Refused,
		r(f.fran)+": The oak chest is already open.")
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "lock"}), mech.Refused,
		r(f.fran)+": You need to close the oak chest first.")
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "close"}), mech.Done)
	if f.prop(t, f.chest, "open") != "false" {
		t.Error("the chest is open")
	}
}

// TestLockUnlock covers §4.5, "Locking": with no key only the owner may lock
// and unlock; with a key, whoever carries it may; a recycled key unlocks
// nothing.
func TestLockUnlock(t *testing.T) {
	f := newFx(t)
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "unlock"}), mech.Refused,
		r(f.fran)+": The oak chest is not locked.")
	// No key: Michelle, who owns the chest, may; Fran may not.
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "lock"}), mech.Refused,
		r(f.fran)+": Only Michelle can lock the oak chest.")
	expect(t, f.do(t, f.michelle, cmd{this: f.chest, verb: "lock"}), mech.Done,
		r(f.room)+": Michelle locks the oak chest.",
		r(f.michelle)+"> You lock the oak chest.")
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "lock"}), mech.Refused,
		r(f.fran)+": The oak chest is already locked.")
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "open"}), mech.Refused,
		r(f.fran)+": The oak chest is locked.")
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "unlock"}), mech.Refused,
		r(f.fran)+": Only Michelle can unlock the oak chest.")

	// With a key, whoever carries it, at any depth, may.
	key := f.create(t, 5, f.michelle, "iron key", 0, f.room)
	f.set(t, f.chest, "key", `"`+key.String()+`"`)
	expect(t, f.do(t, f.michelle, cmd{this: f.chest, verb: "unlock"}), mech.Refused,
		r(f.michelle)+": You don't have the key.")
	pouch := f.create(t, 6, f.fran, "pouch", 0, f.fran)
	must(t, f.w.Move(key, pouch))
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "unlock"}), mech.Done,
		r(f.room)+": Fran unlocks the oak chest.",
		r(f.fran)+"> You unlock the oak chest.")
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "lock"}), mech.Done)

	// A recycled key unlocks nothing. Recycling arrives with M7's @recycle,
	// so the world is rebuilt with the key recycled, as a reload would
	// give it.
	f.w = recycled(t, f.w, key)
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "unlock"}), mech.Refused,
		r(f.fran)+": You don't have the key.")
}

// recycled rebuilds w with gone recycled, as the store would load it.
func recycled(t testing.TB, w *world.World, gone world.ObjID) *world.World {
	t.Helper()
	var objs []*world.Object
	for _, id := range w.ObjectIDs() {
		if id == gone {
			continue
		}
		o, _ := w.Object(id)
		c := *o
		c.Contents = nil
		if c.Location == gone {
			c.Location = world.Nothing
		}
		objs = append(objs, &c)
	}
	nw, err := world.LoadWithAccounts(objs, append(w.RecycledIDs(), gone), w.NextID(), w.Accounts())
	must(t, err)
	return nw
}

func TestGo(t *testing.T) {
	f := newFx(t)
	expect(t, f.do(t, f.fran, cmd{this: f.north, verb: "go", dobj: f.north}), mech.Done,
		r(f.room)+" less "+r(f.fran)+": Fran leaves north.",
		r(f.hall)+" less "+r(f.fran)+": Fran arrives from the south.")
	if f.loc(t, f.fran) != f.hall {
		t.Fatal("Fran did not go north")
	}
	// An exit that leads nowhere is broken: a fizzle, not a refusal.
	nowhere := f.create(t, 4, f.wiz, "crack", world.FlagExit, f.hall)
	expectFail(t, f.do(t, f.fran, cmd{this: nowhere, verb: "go", dobj: nowhere}), mech.VerdictEval, "this.destination is null, not an object")
}

func TestLookExamineInventory(t *testing.T) {
	f := newFx(t)
	expect(t, f.do(t, f.fran, cmd{this: f.room, verb: "look"}), mech.Done,
		r(f.fran)+": first room",
		r(f.fran)+": You see Wizard, Michelle, a brass lamp and an oak chest here.")
	f.set(t, f.room, "description", `"A bare room."`)
	expect(t, f.do(t, f.fran, cmd{this: f.room, verb: "look"}), mech.Done,
		r(f.fran)+": first room",
		r(f.fran)+": A bare room.",
		r(f.fran)+": You see Wizard, Michelle, a brass lamp and an oak chest here.")
	expect(t, f.do(t, f.fran, cmd{this: f.lamp, verb: "look"}), mech.Done,
		r(f.fran)+": You see nothing special about the brass lamp.")
	f.set(t, f.lamp, "description", `"A dented brass lamp."`)
	expect(t, f.do(t, f.fran, cmd{this: f.lamp, verb: "look"}), mech.Done,
		r(f.fran)+": A dented brass lamp.")
	expect(t, f.do(t, f.fran, cmd{this: f.lamp, verb: "examine"}), mech.Done,
		r(f.fran)+": brass lamp ("+r(f.lamp)+"), owned by Fran.",
		r(f.fran)+": A dented brass lamp.",
		r(f.fran)+": Contents: nothing.")
	expect(t, f.do(t, f.fran, cmd{this: f.fran, verb: "inventory"}), mech.Done,
		r(f.fran)+": You are carrying nothing.")
	f.do(t, f.fran, cmd{this: f.lamp, verb: "take"})
	expect(t, f.do(t, f.fran, cmd{this: f.fran, verb: "inventory"}), mech.Done,
		r(f.fran)+": You are carrying a brass lamp.")
}

// TestContentsOrder: contents stay in object-number order whatever the
// order of moves (§7.8, "Order of contents"; M1 rework item R3).
func TestContentsOrder(t *testing.T) {
	f := newFx(t)
	b := f.create(t, 5, f.fran, "b", 0, world.Nothing)
	a := f.create(t, 5, f.fran, "a", 0, world.Nothing)
	must(t, f.w.Move(a, f.fran))
	must(t, f.w.Move(b, f.fran))
	f.do(t, f.fran, cmd{this: f.lamp, verb: "take"})
	o, _ := f.w.Object(f.fran)
	if len(o.Contents) != 3 || o.Contents[0] != f.lamp || o.Contents[1] != b || o.Contents[2] != a {
		t.Errorf("contents %v, want [%v %v %v]", o.Contents, f.lamp, b, a)
	}
}
