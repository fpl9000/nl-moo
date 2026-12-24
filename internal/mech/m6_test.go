// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package mech_test

// Tests of what M6 adds to the mechanical methods: taking things out of a
// container (remove on #6, match(s, where) and obj_expr on a move; §4.5,
// "Taking things out", plan B34) and the speech commands on #7 (§12.1;
// §7.3, "Speech").

import (
	"strings"
	"testing"

	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/world"
)

// fromChest is "take <phrase> from chest", as the parser would bind it when
// the phrase names nothing in reach: dobj #-1, iobj the chest.
func (f *fx) fromChest(phrase string) cmd {
	return cmd{this: f.chest, verb: "remove", iobj: f.chest, prep: "from",
		args: map[string]string{"verb": "take", "dobjstr": phrase, "prepstr": "from", "iobjstr": "chest",
			"argstr": phrase + " from chest", "from": "chest"}}
}

func TestRemove(t *testing.T) {
	f := newFx(t)
	// Put the lamp in the open chest.
	f.do(t, f.fran, cmd{this: f.lamp, verb: "take"})
	f.set(t, f.chest, "open", "true")
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "put", dobj: f.lamp, prep: "in"}), mech.Done)
	if f.loc(t, f.lamp) != f.chest {
		t.Fatal("the lamp is not in the chest")
	}

	// A phrase naming nothing inside it, and an empty phrase.
	expect(t, f.do(t, f.fran, f.fromChest("sword")), mech.Refused,
		r(f.fran)+": There is no sword in the oak chest.")
	// With an article the phrase reads as typed, never "There is no the
	// sword".
	expect(t, f.do(t, f.fran, f.fromChest("the sword")), mech.Refused,
		r(f.fran)+": The oak chest doesn't hold the sword.")
	expect(t, f.do(t, f.fran, f.fromChest("a")), mech.Refused,
		r(f.fran)+": There is no a in the oak chest.")
	expect(t, f.do(t, f.fran, f.fromChest("  ")), mech.Refused,
		r(f.fran)+": Take what from the oak chest?")

	// A closed container, and a locked one (which is closed too).
	f.set(t, f.chest, "open", "false")
	expect(t, f.do(t, f.fran, f.fromChest("lamp")), mech.Refused,
		r(f.fran)+": The oak chest is closed.")
	f.set(t, f.chest, "locked", "true")
	expect(t, f.do(t, f.fran, f.fromChest("lamp")), mech.Refused,
		r(f.fran)+": The oak chest is closed.")
	f.set(t, f.chest, "locked", "false")
	f.set(t, f.chest, "open", "true")

	// A container out of reach.
	must(t, f.w.Move(f.fran, f.hall))
	expect(t, f.do(t, f.fran, f.fromChest("lamp")), mech.Refused,
		r(f.fran)+": The oak chest is not here.")
	must(t, f.w.Move(f.fran, f.room))

	// Success, with an article, as "the brass lamp" from the open chest. The
	// method is wizard-owned, so the move skips Fran's accept (§4.3).
	expect(t, f.do(t, f.fran, f.fromChest("the brass lamp")), mech.Done,
		r(f.room)+": Fran takes the brass lamp from the oak chest.",
		r(f.fran)+"> You take the brass lamp from the oak chest.")
	if f.loc(t, f.lamp) != f.fran {
		t.Fatal("the lamp did not come out of the chest")
	}

	// A container in the caller's hands works too.
	f.do(t, f.fran, cmd{this: f.chest, verb: "put", dobj: f.lamp, prep: "in"})
	expect(t, f.do(t, f.fran, cmd{this: f.chest, verb: "take"}), mech.Done)
	expect(t, f.do(t, f.fran, f.fromChest("brass")), mech.Done)
	if f.loc(t, f.lamp) != f.fran {
		t.Fatal("the lamp did not come out of the carried chest")
	}

	m, _, err := f.w.LookupMethod(f.chest, "remove")
	must(t, err)
	if m.Signature != "any from this" || strings.Join(m.Aliases, ",") != "take,get" || m.Perms != world.MethodRead {
		t.Errorf("remove: signature %q, aliases %q, bits %q", m.Signature, m.Aliases, m.Perms)
	}
}

func TestMatchIn(t *testing.T) {
	f := newFx(t)
	coin := f.create(t, 5, f.fran, "gold coin", 0, f.chest)
	f.create(t, 5, f.fran, "golden coin", 0, f.chest)
	cases := []struct {
		phrase string
		where  world.ObjID
		want   world.ObjID
		ambig  bool
	}{
		{"gold coin", f.chest, coin, false},
		{"the gold coin", f.chest, coin, false},
		{"gold", f.chest, world.Nothing, true},  // a prefix of both names
		{"coin", f.chest, world.Nothing, false}, // a later word, not a prefix
		{"brass lamp", f.chest, world.Nothing, false},
		{"me", f.chest, world.Nothing, false},          // no special words
		{coin.String(), f.chest, world.Nothing, false}, // no object numbers
		{"brass lamp", f.room, f.lamp, false},
		{"gold coin", world.Nothing, world.Nothing, false},
	}
	for _, c := range cases {
		got := mech.MatchIn(f.w, c.where, c.phrase, nil)
		if got.Obj != c.want || got.Ambiguous() != c.ambig {
			t.Errorf("MatchIn(%v, %q) = %v (ambiguous %v), want %v (%v)", c.where, c.phrase, got.Obj, got.Ambiguous(), c.want, c.ambig)
		}
	}

	// The rule function: match(s, where) with a where that is not valid
	// gives #-1, and a where that is not an object is an evaluation error.
	rule := func(expr string) string {
		return `{"v": 1, "cases": [], "else": {"result": "ok", "messages": [{"scope": "caller", "text": "{` + expr + `}"}]}}`
	}
	f.method(t, f.lamp, f.wiz, "probe", "this none none", 0, `{"messages": ["caller"]}`, rule("id(match('gold coin', iobj))"))
	expect(t, f.do(t, f.fran, cmd{this: f.lamp, verb: "probe", iobj: f.chest}), mech.Done, r(f.fran)+": "+coin.String())
	expect(t, f.do(t, f.fran, cmd{this: f.lamp, verb: "probe"}), mech.Done, r(f.fran)+": #-1")
	f.method(t, f.lamp, f.wiz, "probe", "this none none", 0, `{"messages": ["caller"]}`, rule("id(match('gold', 3))"))
	expectFail(t, f.do(t, f.fran, cmd{this: f.lamp, verb: "probe"}), mech.VerdictEval, "match() needs an object")
}

func TestMoveObjExprCheck(t *testing.T) {
	f := newFx(t)
	rule := `{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "move", "obj_expr": "match(args.dobjstr, this)", "to": "caller"}], "messages": [{"scope": "caller.location", "text": "Done."}]}}`
	// A MoveRule for * whose destinations include the effect's to.
	if _, err := f.check(f.wiz, "pull", "any from this", `{"moves": [{"object": "*", "to": ["caller"]}], "messages": ["caller.location"]}`, rule, 0); err != nil {
		t.Errorf("a covered obj_expr move was rejected: %v", err)
	}
	// Without a * MoveRule, even one naming the right destination.
	for _, c := range []string{
		`{"moves": [{"object": "dobj", "to": ["caller"]}], "messages": ["caller.location"]}`,
		`{"moves": [{"object": "*", "to": ["caller.location"]}], "messages": ["caller.location"]}`,
		`{"messages": ["caller.location"]}`,
	} {
		_, err := f.check(f.wiz, "pull", "any from this", c, rule, 0)
		if err == nil || !strings.Contains(err.Error(), "obj_expr") {
			t.Errorf("contract %s: err %v, want a rejection naming obj_expr", c, err)
		}
	}
	// obj and obj_expr together, or neither, are malformed.
	both := strings.Replace(rule, `"obj_expr"`, `"obj": "dobj", "obj_expr"`, 1)
	if _, err := f.check(f.wiz, "pull", "any from this", `{"moves": [{"object": "*", "to": ["caller"]}]}`, both, 0); err == nil ||
		!strings.Contains(err.Error(), "exactly one of obj and obj_expr") {
		t.Errorf("obj and obj_expr together: %v", err)
	}
	// At run time a computed object that is not live fails the tree.
	f.method(t, f.chest, f.wiz, "pull", "any from this", 0, `{"moves": [{"object": "*", "to": ["caller"]}], "messages": ["caller.location"]}`, rule)
	res := f.do(t, f.fran, cmd{this: f.chest, verb: "pull", iobj: f.chest, args: map[string]string{"dobjstr": "nothing"}})
	expectFail(t, res, mech.VerdictEval, "must give a live object")
}

func TestSpeech(t *testing.T) {
	f := newFx(t)
	args := func(argstr string) map[string]string { return map[string]string{"argstr": argstr} }
	res := f.do(t, f.fran, cmd{this: f.fran, verb: "say", args: args("Hello there.")})
	expect(t, res, mech.Done,
		r(f.room)+`: Fran says, "Hello there."`,
		r(f.fran)+`> You say, "Hello there."`)
	m := res.Segments[0].Messages[0]
	if m.Kind != "say" || m.Words != "Hello there." || res.Segments[0].This != f.fran {
		t.Errorf("say: kind %q words %q speaker %v", m.Kind, m.Words, res.Segments[0].This)
	}
	expect(t, f.do(t, f.fran, cmd{this: f.fran, verb: "say", args: args("")}), mech.Refused, r(f.fran)+": Say what?")

	res = f.do(t, f.fran, cmd{this: f.fran, verb: "emote", args: args("grins.")})
	expect(t, res, mech.Done, r(f.room)+": Fran grins.")
	if m := res.Segments[0].Messages[0]; m.Kind != "emote" || m.Words != "grins." {
		t.Errorf("emote: kind %q words %q", m.Kind, m.Words)
	}

	wh := func(words string, iobj world.ObjID) cmd {
		return cmd{this: f.fran, verb: "whisper", iobj: iobj, prep: "to", args: map[string]string{"dobjstr": words}}
	}
	res = f.do(t, f.fran, wh("the chest is unlocked", f.michelle))
	expect(t, res, mech.Done,
		r(f.michelle)+`: Fran whispers, "the chest is unlocked"`,
		r(f.fran)+`: You whisper, "the chest is unlocked" to Michelle.`)
	for _, m := range res.Segments[0].Messages {
		if m.Kind != "" {
			t.Errorf("a whisper is speech: %+v", m)
		}
	}
	expect(t, f.do(t, f.fran, wh("hi", 0)), mech.Refused, r(f.fran)+": Whisper to whom?")
	expect(t, f.do(t, f.fran, wh("hi", f.fran)), mech.Refused, r(f.fran)+": You can't whisper to yourself.")
	expect(t, f.do(t, f.fran, wh("hi", f.chest)), mech.Refused, r(f.fran)+": The oak chest can't hear you.")
	expect(t, f.do(t, f.fran, wh("", f.michelle)), mech.Refused, r(f.fran)+": Whisper what?")
	must(t, f.w.Move(f.michelle, f.hall))
	expect(t, f.do(t, f.fran, wh("hi", f.michelle)), mech.Refused, r(f.fran)+": Michelle is not here.")
}

// TestHasFlagProgrammer: has_flag(x, "programmer") reads the Programmer
// flag that M6 adds (§4.1).
func TestHasFlagProgrammer(t *testing.T) {
	f := newFx(t)
	f.method(t, f.lamp, f.wiz, "probe", "this none none", 0, `{"messages": ["caller"]}`,
		`{"v": 1, "cases": [{"when": "has_flag(caller, 'programmer')", "result": "ok", "messages": [{"scope": "caller", "text": "yes"}]}], "else": {"result": "ok", "messages": [{"scope": "caller", "text": "no"}]}}`)
	expect(t, f.do(t, f.fran, cmd{this: f.lamp, verb: "probe"}), mech.Done, r(f.fran)+": No")
	o, _ := f.w.Object(f.fran)
	must(t, f.w.SetFlags(f.fran, o.Flags|world.FlagProgrammer))
	expect(t, f.do(t, f.fran, cmd{this: f.lamp, verb: "probe"}), mech.Done, r(f.fran)+": Yes")
}
