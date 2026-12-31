// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package mech_test

// Tests of call trees (§4.5 "Calls"; §8.6), accept (§4.3), RunsAs: player
// (§4.4), the limits (§4.5, "Limits") and the run-time enforcement of a
// rule's contract (§7.4: "one enforcement path").

import (
	"fmt"
	"strings"
	"testing"

	"github.com/fpl9000/nl-moo/internal/contract"
	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/world"
)

// machine sets up Fran's vending machine of §4.4: a machine whose buy calls
// the coin slot's debit, which has its x bit clear, and a soda inside the
// machine. debitRule and buyRule are the rules; slot is the coin slot.
func machine(t *testing.T, f *fx, debitContract, debitRule, buyContract, buyRule string) (mach, slot, soda world.ObjID) {
	t.Helper()
	mach = f.create(t, 5, f.fran, "vending machine", 0, f.room)
	slot = f.create(t, 5, f.fran, "coin slot", 0, mach)
	soda = f.create(t, 5, f.fran, "soda", 0, mach)
	f.set(t, slot, "coins", "0")
	f.set(t, mach, "ready", "false")
	f.method(t, slot, f.fran, "debit", "this none this", 0, debitContract, debitRule)
	f.method(t, mach, f.fran, "buy", "this none none", 0,
		strings.ReplaceAll(strings.ReplaceAll(buyContract, "SLOT", slot.String()), "SODA", soda.String()),
		strings.ReplaceAll(strings.ReplaceAll(buyRule, "SLOT", slot.String()), "SODA", soda.String()))
	return
}

const debitOK = `{"v": 1, "cases": [
  {"when": "this.location.ready != true", "result": "refuse", "reason": "not ready",
   "messages": [{"scope": "caller.location", "text": "The coin slot wants another coin."}]}],
 "else": {"result": "ok", "effects": [{"op": "set_prop", "obj": "this", "prop": "coins", "expr": "this.coins + 1"}],
   "return": "this.coins + 1"}}`

const debitContract = `{"writes": [{"object": "this", "prop": "coins", "type": "number"}],
  "messages": ["caller.location"], "returns": {"type": "number"}}`

const buyContract = `{"writes": [{"object": "this", "prop": "ready", "type": "boolean"}, {"object": "this", "prop": "paid", "type": "number"}],
  "moves": [{"object": "SODA", "to": ["caller"]}],
  "calls": [{"object": "SLOT", "method": "debit"}],
  "messages": ["caller", "caller.location"]}`

// TestCallSeesCallerEffects: the effects before a call are applied to the
// overlay, so the callee sees them; the caller's then branch sees the
// callee's effects and its returned value (§8.6, §7.3).
func TestCallSeesCallerEffects(t *testing.T) {
	f := newFx(t)
	mach, slot, soda := machine(t, f, debitContract, debitOK, buyContract, `{"v": 1, "cases": [], "else": {"result": "ok",
	  "effects": [
	    {"op": "set_prop", "obj": "this", "prop": "ready", "value": true},
	    {"op": "call", "obj": "SLOT", "method": "debit", "then": [
	      {"when": "result.status == 'ok' && result.value == 1 && SLOT.coins == 1",
	       "effects": [{"op": "move", "obj": "SODA", "to": "caller"},
	                   {"op": "set_prop", "obj": "this", "prop": "paid", "expr": "result.value"}],
	       "messages": [{"scope": "caller", "text": "A soda drops out."}]}]}],
	  "messages": [{"scope": "caller.location", "text": "{you(caller)} {conj(caller, 'buy')} a soda."}]}}`)
	res := f.do(t, f.fran, cmd{this: mach, verb: "buy"})
	expect(t, res, mech.Done,
		r(f.fran)+": A soda drops out.",
		r(f.room)+": Fran buys a soda.",
		r(f.fran)+"> You buy a soda.")
	if f.loc(t, soda) != f.fran || f.prop(t, slot, "coins") != "1" || f.prop(t, mach, "paid") != "1" {
		t.Errorf("soda in %v, coins %s, paid %s", f.loc(t, soda), f.prop(t, slot, "coins"), f.prop(t, mach, "paid"))
	}
	// Three executions in call order: the root, the callee, and Fran's
	// accept, which the move of the soda into her hands asked, because buy
	// is not wizard-owned (§4.3).
	if x := res.Executions; len(x) != 3 || x[1].Parent != 0 || x[1].Name != "debit" || x[2].Name != "accept" || x[2].This != f.fran {
		t.Errorf("executions %+v", x)
	}
	for _, x := range res.Executions {
		if x.Verdict != mech.VerdictCommitted {
			t.Errorf("%s: verdict %s", x.Name, x.Verdict)
		}
	}
}

// TestRefusalCancelsTree: by default a callee's refusal cancels the whole
// tree, nothing commits, and only the refusing callee's messages are
// delivered (§8.6).
func TestRefusalCancelsTree(t *testing.T) {
	f := newFx(t)
	mach, _, _ := machine(t, f, debitContract, debitOK, buyContract, `{"v": 1, "cases": [], "else": {"result": "ok",
	  "effects": [{"op": "set_prop", "obj": "this", "prop": "paid", "value": 7},
	              {"op": "call", "obj": "SLOT", "method": "debit"}],
	  "messages": [{"scope": "caller", "text": "You buy a soda."}]}}`)
	res := f.do(t, f.fran, cmd{this: mach, verb: "buy"})
	expect(t, res, mech.Refused, r(f.room)+": The coin slot wants another coin.")
	if res.Reason != "not ready" || res.After != nil {
		t.Errorf("reason %q, after %v", res.Reason, res.After)
	}
	if v := res.Executions; len(v) != 2 || v[0].Verdict != mech.VerdictCancelled || v[1].Verdict != mech.VerdictRefused {
		t.Errorf("executions %+v", v)
	}
	if _, _, err := f.w.LookupProp(mach, "paid"); err == nil {
		t.Error("the caller's write was committed")
	}
}

// TestMayRefuse: a call marked may_refuse lets the caller's then branch see
// the refusal, with a null value, and go on; the callee's messages are
// delivered and the caller's effects commit (§8.6).
func TestMayRefuse(t *testing.T) {
	f := newFx(t)
	contract := strings.Replace(buyContract, `"method": "debit"`, `"method": "debit", "may_refuse": true`, 1)
	mach, _, soda := machine(t, f, debitContract, debitOK, contract, `{"v": 1, "cases": [], "else": {"result": "ok",
	  "effects": [{"op": "call", "obj": "SLOT", "method": "debit", "then": [
	     {"when": "result.status == 'refuse' && result.value == null && result.reason == 'not ready'",
	      "effects": [{"op": "set_prop", "obj": "this", "prop": "paid", "value": 0}],
	      "messages": [{"scope": "caller", "text": "The machine hums."}]},
	     {"when": "true", "effects": [{"op": "move", "obj": "SODA", "to": "caller"}]}]}]}}`)
	res := f.do(t, f.fran, cmd{this: mach, verb: "buy"})
	expect(t, res, mech.Done,
		r(f.room)+": The coin slot wants another coin.",
		r(f.fran)+": The machine hums.")
	if f.prop(t, mach, "paid") != "0" || f.loc(t, soda) != mach {
		t.Error("the refusal branch did not run as it should")
	}
	if v := res.Executions; len(v) != 2 || v[0].Verdict != mech.VerdictCommitted || v[1].Verdict != mech.VerdictRefused {
		t.Errorf("executions %+v", v)
	}
}

// TestFailureNotCaught: a callee's failure cancels the tree even under
// may_refuse (§8.6, "Failures are never caught").
func TestFailureNotCaught(t *testing.T) {
	f := newFx(t)
	contract := strings.Replace(buyContract, `"method": "debit"`, `"method": "debit", "may_refuse": true`, 1)
	mach, _, _ := machine(t, f, debitContract, `{"v": 1, "cases": [{"when": "this.missing", "result": "ok"}]}`,
		contract, `{"v": 1, "cases": [], "else": {"result": "ok",
	  "effects": [{"op": "call", "obj": "SLOT", "method": "debit", "then": [{"when": "true", "messages": [{"scope": "caller", "text": "caught"}]}]}]}}`)
	res := f.do(t, f.fran, cmd{this: mach, verb: "buy"})
	expectFail(t, res, mech.VerdictEval, `has no property "missing"`)
	if res.Failure.Method != "debit" || res.Failure.Owner != f.fran {
		t.Errorf("failure %+v", res.Failure)
	}
}

// TestCallChecks: the x bit, checked against the calling method's owner
// (allowed for the callee's owner and a wizard, rejected for anyone else),
// no call to a system: method, and no call to a method the target does not
// have (§4.4, "Who may call a method"; §7.4, step 3).
func TestCallChecks(t *testing.T) {
	f := newFx(t)
	bell := f.create(t, 5, f.michelle, "bell", 0, f.room)
	f.method(t, bell, f.michelle, "ring", "this none this", 0, `{"messages": ["caller.location"]}`,
		`{"v": 1, "cases": [], "else": {"result": "ok", "messages": [{"scope": "caller.location", "text": "Ding."}]}}`)
	callRing := func(owner world.PlayerID, method string) *mech.Result {
		rope := f.create(t, 5, owner, "rope", 0, f.room)
		f.method(t, rope, owner, "pull", "this none none", 0,
			fmt.Sprintf(`{"calls": [{"object": "%v", "method": "%s"}]}`, bell, method),
			fmt.Sprintf(`{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "call", "obj": "%v", "method": "%s"}]}}`, bell, method))
		return f.do(t, f.fran, cmd{this: rope, verb: "pull"})
	}
	// Fran's code may not call Michelle's ring, whose x bit is clear.
	expectFail(t, callRing(f.fran, "ring"), string(contract.RejectedPerms), "the x bit of "+r(bell)+":ring is clear")
	// Michelle's code and a wizard's may.
	expect(t, callRing(f.michelle, "ring"), mech.Done, r(f.room)+": Ding.")
	expect(t, callRing(f.wiz, "ring"), mech.Done, r(f.room)+": Ding.")
	// With x set, anyone's code may.
	f.method(t, bell, f.michelle, "ring", "this none this", world.MethodExec, `{"messages": ["caller.location"]}`,
		`{"v": 1, "cases": [], "else": {"result": "ok", "messages": [{"scope": "caller.location", "text": "Ding."}]}}`)
	expect(t, callRing(f.fran, "ring"), mech.Done, r(f.room)+": Ding.")
	// No call reaches accept or a hook, wizard or not.
	expectFail(t, callRing(f.wiz, "accept"), string(contract.RejectedPerms), "no call may reach a method with a system: signature")
	// A call to a method the target does not have fails the same way.
	expectFail(t, callRing(f.wiz, "chime"), string(contract.RejectedPerms), `has no method named "chime"`)
}

// TestExecutionLimit: a call tree may run at most 64 executions (§4.5,
// "Limits").
func TestExecutionLimit(t *testing.T) {
	f := newFx(t)
	echo := f.create(t, 5, f.fran, "echo", 0, f.room)
	f.method(t, echo, f.fran, "shout", "this none none", 0, `{"calls": [{"object": "this", "method": "shout"}]}`,
		`{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "call", "obj": "this", "method": "shout"}]}}`)
	res := f.do(t, f.fran, cmd{this: echo, verb: "shout"})
	expectFail(t, res, mech.VerdictLimit, "more than 64 executions")
	if len(res.Executions) != 65 {
		t.Errorf("%d executions logged", len(res.Executions))
	}
}

// TestWorkLimit: the work limit counts every 64 characters of a string read
// or built (§4.5, "Functions" and "Limits").
func TestWorkLimit(t *testing.T) {
	f := newFx(t)
	f.set(t, f.lamp, "big", fmt.Sprintf("%q", strings.Repeat("x", 512*1024)))
	f.method(t, f.lamp, f.fran, "weigh", "this none none", 0, `{"messages": ["caller"]}`,
		`{"v": 1, "cases": [{"when": "len(this.big + this.big + this.big + this.big + this.big + this.big) > 0", "result": "ok"}]}`)
	expectFail(t, f.do(t, f.fran, cmd{this: f.lamp, verb: "weigh"}), mech.VerdictLimit, "more than 100000 steps")
}

// TestOutOfContractRejected: a rule whose effect its contract does not
// allow is rejected at run time; the test saves it without the save-time
// checks, which would have refused it (§4.5, "Save-time checks").
func TestOutOfContractRejected(t *testing.T) {
	f := newFx(t)
	f.method(t, f.lamp, f.fran, "grab", "this none none", 0, `{"messages": ["caller"]}`,
		`{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "move", "obj": "this", "to": "caller"}]}}`)
	res := f.do(t, f.fran, cmd{this: f.lamp, verb: "grab"})
	expectFail(t, res, string(contract.RejectedContract), "the contract allows no move")
	if f.loc(t, f.lamp) != f.room {
		t.Error("the lamp moved")
	}
}

// TestAccept: a destination's accept runs before a move by a method that is
// not wizard-owned (§4.3): the generic container accepts while open, the
// root object refuses everything, and a wizard-owned method skips the check.
func TestAccept(t *testing.T) {
	f := newFx(t)
	// Fran's own method moves her lamp into a destination named in args.
	f.method(t, f.lamp, f.fran, "stash", "this none none", 0,
		`{"moves": [{"object": "this", "to": ["args.into"]}], "messages": ["caller", "caller.location"]}`,
		`{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "move", "obj": "this", "to": "args.into"}],
		  "messages": [{"scope": "caller", "text": "Stashed."}]}}`)
	// It is called as code would call it, so args.into is an object
	// rather than the words a player typed.
	stash := func(into world.ObjID) *mech.Result {
		return f.do(t, f.fran, cmd{this: f.lamp, verb: "stash", args: map[string]string{"into": into.String()}, notTyped: true})
	}
	// The closed chest refuses, with its own message to the caller.
	res := stash(f.chest)
	expect(t, res, mech.Refused, r(f.fran)+": The oak chest is closed.")
	if res.Reason != "closed" {
		t.Errorf("reason %q", res.Reason)
	}
	// A plain thing refuses with the default message.
	rock := f.create(t, 5, f.fran, "rock", 0, f.room)
	expect(t, stash(rock), mech.Refused, r(f.fran)+": You can't put that there.")
	// Open, the chest accepts; a room accepts.
	f.set(t, f.chest, "open", "true")
	expect(t, stash(f.chest), mech.Done, r(f.fran)+": Stashed.")
	expect(t, stash(f.hall), mech.Done, r(f.fran)+": Stashed.")

	// A wizard-owned method that moves into a closed chest is not asked
	// at all when code calls it (a typed one is: TestAcceptTypedCommand).
	f.set(t, f.chest, "open", "false")
	f.method(t, f.lamp, f.wiz, "stash", "this none none", 0,
		`{"moves": [{"object": "this", "to": ["args.into"]}], "messages": ["caller", "caller.location"]}`,
		`{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "move", "obj": "this", "to": "args.into"}],
		  "messages": [{"scope": "caller", "text": "Stashed."}]}}`)
	expect(t, stash(f.chest), mech.Done, r(f.fran)+": Stashed.")
	if f.loc(t, f.lamp) != f.chest {
		t.Error("the wizard's move did not happen")
	}
}

// TestAcceptTypedCommand: a wizard-owned command that a player who is not
// a wizard typed asks the destination's accept, as the shipped go, take,
// drop, give, put and remove must for a lock to work (§4.3, "Refusing a
// move"; nl-moo issue 85). A wizard who types it skips the check, and so
// does the same method run as code runs it.
func TestAcceptTypedCommand(t *testing.T) {
	f := newFx(t)
	f.method(t, f.chest, f.wiz, "stuff", "any in this", 0,
		`{"moves": [{"object": "dobj", "to": ["this"]}], "messages": ["caller"]}`,
		`{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "move", "obj": "dobj", "to": "this"}],
		  "messages": [{"scope": "caller", "text": "Stuffed."}]}}`)
	stuff := func(player world.ObjID, typed bool) *mech.Result {
		return f.do(t, player, cmd{this: f.chest, verb: "stuff", dobj: f.lamp, prep: "in", notTyped: !typed})
	}
	// The chest is closed, so its accept refuses Fran's typed command,
	// and the accept run is logged as the method's callee.
	res := stuff(f.fran, true)
	expect(t, res, mech.Refused, r(f.fran)+": The oak chest is closed.")
	if x := res.Executions; len(x) != 2 || x[1].Name != "accept" || x[1].Parent != 0 {
		t.Errorf("executions %+v", x)
	}
	if f.loc(t, f.lamp) != f.room {
		t.Fatal("the lamp moved")
	}
	// Not typed, the wizard's method skips accept, as before.
	expect(t, stuff(f.fran, false), mech.Done, r(f.fran)+": Stuffed.")
	must(t, f.w.Move(f.lamp, f.room))
	// A wizard who types it skips accept too.
	expect(t, stuff(f.wiz, true), mech.Done, r(f.wiz)+": Stuffed.")
	must(t, f.w.Move(f.lamp, f.room))
	// Open, the chest accepts Fran's typed command.
	f.set(t, f.chest, "open", "true")
	expect(t, stuff(f.fran, true), mech.Done, r(f.fran)+": Stuffed.")
	if f.loc(t, f.lamp) != f.chest {
		t.Error("the lamp is not in the chest")
	}
}

// lockRule is the worked example of a locked room in design §4.3: it
// admits the players on its admitted list, and things that someone already
// inside puts down, and refuses everything else.
const lockRule = `{"v": 1, "cases": [
  {"when": "!has_flag(event.object, 'player') && valid(event.from) && event.from.location == this", "result": "ok"},
  {"when": "event.object in this.admitted", "result": "ok"}],
 "else": {"result": "refuse", "messages": [{"scope": "caller", "text": "The vault is locked."}]}}`

// TestLockExample runs design §4.3's locked room: a player not on the list
// is refused at the exit, a listed player walks in and can drop things
// there, a thing cannot be put in from outside, and a wizard walks in
// regardless (§4.3, "A typed command asks").
func TestLockExample(t *testing.T) {
	f := newFx(t)
	f.set(t, f.hall, "admitted", `["`+f.michelle.String()+`"]`)
	f.method(t, f.hall, f.wiz, "accept", "system:accept", 0, `{"messages": ["caller"]}`, lockRule)
	walk := func(p world.ObjID) *mech.Result { return f.do(t, p, cmd{this: f.north, verb: "go"}) }

	// Fran is not on the list.
	expect(t, walk(f.fran), mech.Refused, r(f.fran)+": The vault is locked.")
	if f.loc(t, f.fran) != f.room {
		t.Fatal("Fran got in")
	}
	// Fran's own method cannot put her lamp in from outside either.
	f.method(t, f.lamp, f.fran, "stash", "this none none", 0,
		`{"moves": [{"object": "this", "to": ["args.into"]}], "messages": ["caller"]}`,
		`{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "move", "obj": "this", "to": "args.into"}],
		  "messages": [{"scope": "caller", "text": "Stashed."}]}}`)
	expect(t, f.do(t, f.fran, cmd{this: f.lamp, verb: "stash", args: map[string]string{"into": f.hall.String()}, notTyped: true}),
		mech.Refused, r(f.fran)+": The vault is locked.")

	// Michelle is on the list, and can put down what she carries inside.
	if res := walk(f.michelle); res.Status != mech.Done || f.loc(t, f.michelle) != f.hall {
		t.Fatalf("Michelle's walk: %v, she is in %v", res.Status, f.loc(t, f.michelle))
	}
	must(t, f.w.Move(f.lamp, f.michelle))
	if res := f.do(t, f.michelle, cmd{this: f.lamp, verb: "drop"}); res.Status != mech.Done || f.loc(t, f.lamp) != f.hall {
		t.Fatalf("Michelle's drop: %v, the lamp is in %v", res.Status, f.loc(t, f.lamp))
	}

	// A wizard walks in, though not on the list.
	if res := walk(f.wiz); res.Status != mech.Done || f.loc(t, f.wiz) != f.hall {
		t.Fatalf("the wizard's walk: %v", res.Status)
	}
}

// paint is a wizard-owned command on #7 that acts as the typing player
// (§4.4): it sets a property named in args on dobj, and can make a thing.
const paintContract = `{"runs_as": "player", "writes": [{"object": "dobj", "prop": "*", "type": "any"}],
  "creates": [{"parent": "$thing", "max": 1}], "moves": [{"object": "created", "to": ["caller", "dobj"]}],
  "messages": ["caller"]}`

const paintRule = `{"v": 1, "cases": [
  {"when": "args.what == 'make'", "result": "ok",
   "effects": [{"op": "create", "ref": "#new1", "parent": "$thing", "name": "can of paint"},
               {"op": "move", "obj": "#new1", "to": "caller"}],
   "messages": [{"scope": "caller", "text": "You make {a(#new1)}."}]},
  {"when": "args.what == 'hide'", "result": "ok",
   "effects": [{"op": "create", "ref": "#new1", "parent": "$thing", "name": "can of paint"},
               {"op": "move", "obj": "#new1", "to": "dobj"}],
   "messages": [{"scope": "caller", "text": "Hidden."}]}],
 "else": {"result": "ok",
   "effects": [{"op": "set_prop", "obj": "dobj", "prop_expr": "args.what", "expr": "args.colour"}],
   "messages": [{"scope": "caller", "text": "Painted."}]}}`

func TestRunsAsPlayer(t *testing.T) {
	f := newFx(t)
	f.method(t, 7, f.wiz, "@paint", "any none none", 0, paintContract, paintRule)
	paint := func(player, dobj world.ObjID, what, colour string) *mech.Result {
		return f.do(t, player, cmd{this: player, verb: "@paint", dobj: dobj, args: map[string]string{"what": what, "colour": colour}})
	}
	// A write the player may make, on their own lamp.
	expect(t, paint(f.fran, f.lamp, "colour", "red"), mech.Done, r(f.fran)+": Painted.")
	if f.prop(t, f.lamp, "colour") != `"red"` {
		t.Error("the lamp was not painted")
	}
	// One they may not make: a refusal that names it, and no diagnostic.
	res := paint(f.fran, f.chest, "colour", "red")
	expect(t, res, mech.Refused, r(f.fran)+": You may not add colour to the oak chest.")
	f.set(t, f.chest, "colour", `"oak"`)
	expect(t, paint(f.fran, f.chest, "colour", "red"), mech.Refused, r(f.fran)+": You may not change the colour of the oak chest.")
	// A computed write to an engine field is rejected, whoever asks.
	expectFail(t, paint(f.fran, f.lamp, "location", "#14"), string(contract.RejectedContract), "location cannot be written by any method")
	// A create uses the player's quota, and the player owns what it makes.
	res = paint(f.fran, f.lamp, "make", "")
	expect(t, res, mech.Done, r(f.fran)+": You make a can of paint.")
	o, _ := f.w.Object(f.w.NextID() - 1)
	if o.Owner != f.fran || o.Location != f.fran {
		t.Errorf("the new object is owned by %v and in %v", o.Owner, o.Location)
	}
	must(t, f.w.SetAccount(f.fran, world.Account{PwHash: "x", Quota: f.w.OwnedCount(f.fran)}))
	expect(t, paint(f.fran, f.lamp, "make", ""), mech.Refused, r(f.fran)+": You have no quota left.")
	must(t, f.w.SetAccount(f.fran, world.Account{PwHash: "x", Quota: 20}))
	// A move into a closed chest asks accept, though the method is a
	// wizard's, because it acts as the player.
	expect(t, paint(f.fran, f.chest, "hide", ""), mech.Refused, r(f.fran)+": The oak chest is closed.")
	// A wizard who types it skips accept, as a wizard's move does (§4.3;
	// §9.3, "@move").
	expect(t, paint(f.wiz, f.chest, "hide", ""), mech.Done, r(f.wiz)+": Hidden.")
	// Not typed, it may not act as the player.
	res = f.do(t, f.fran, cmd{this: f.fran, verb: "@paint", dobj: f.lamp, args: map[string]string{"what": "colour", "colour": "blue"}, notTyped: true})
	expectFail(t, res, string(contract.RejectedContract), "acts as the typing player")
	// An invocation is rejected once its owner is no longer a wizard.
	must(t, f.w.SetFlags(f.wiz, world.FlagPlayer))
	expectFail(t, paint(f.fran, f.lamp, "colour", "green"), string(contract.RejectedPerms), "no longer a wizard")
}

// TestRunsAsCalls: a method acting as the typing player may be called only
// by another such method, which it then acts for too (§4.4).
func TestRunsAsCalls(t *testing.T) {
	f := newFx(t)
	f.method(t, 7, f.wiz, "@paint", "any none none", 0, paintContract, paintRule)
	call := func(name, runsAs string) {
		f.method(t, 7, f.wiz, name, "any none none", 0,
			fmt.Sprintf(`{"runs_as": %q, "calls": [{"object": "this", "method": "@paint"}]}`, runsAs),
			`{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "call", "obj": "this", "method": "@paint",
			  "args": {"dobj": "dobj", "what": "'colour'", "colour": "'teal'"}}]}}`)
	}
	call("@brush", "player")
	expect(t, f.do(t, f.fran, cmd{this: f.fran, verb: "@brush", dobj: f.lamp}), mech.Done, r(f.fran)+": Painted.")
	if f.prop(t, f.lamp, "colour") != `"teal"` {
		t.Error("the callee did not paint the lamp")
	}
	// The callee still acts as Fran, so Michelle's chest is out of reach.
	expect(t, f.do(t, f.fran, cmd{this: f.fran, verb: "@brush", dobj: f.chest}), mech.Refused,
		r(f.fran)+": You may not add colour to the oak chest.")
	// An ordinary method may not call it, even a wizard's.
	call("@roller", "owner")
	expectFail(t, f.do(t, f.fran, cmd{this: f.fran, verb: "@roller", dobj: f.lamp}), string(contract.RejectedPerms),
		"only a method acting as that player may call it")
}

// TestComputedNames: match() finds an object out of reach by number only in
// a method acting as the typing player; parse_json of bad text is an
// evaluation error (§4.5, "Functions").
func TestComputedNames(t *testing.T) {
	f := newFx(t)
	far := f.create(t, 5, f.fran, "far thing", 0, f.hall)
	rule := `{"v": 1, "cases": [{"when": "valid(match(args.target))", "result": "ok",
	   "messages": [{"scope": "caller", "text": "Found {match(args.target)}."}]}],
	 "else": {"result": "refuse", "messages": [{"scope": "caller", "text": "Not found."}]}}`
	f.method(t, 7, f.wiz, "@find", "any none none", 0, `{"runs_as": "player", "messages": ["caller"]}`, rule)
	f.method(t, 7, f.wiz, "seek", "any none none", 0, `{"messages": ["caller"]}`, rule)
	find := func(verb, target string) *mech.Result {
		return f.do(t, f.fran, cmd{this: f.fran, verb: verb, args: map[string]string{"target": target}})
	}
	expect(t, find("@find", far.String()), mech.Done, r(f.fran)+": Found the far thing.")
	expect(t, find("seek", far.String()), mech.Refused, r(f.fran)+": Not found.")
	expect(t, find("seek", "the brass"), mech.Done, r(f.fran)+": Found the brass lamp.")
	expect(t, find("seek", "$player_start"), mech.Done, r(f.fran)+": Found the first room.")
	f.method(t, f.lamp, f.fran, "decode", "this none none", 0, `{"messages": ["caller"]}`,
		`{"v": 1, "cases": [{"when": "parse_json('{oops') == null", "result": "ok"}]}`)
	expectFail(t, f.do(t, f.fran, cmd{this: f.lamp, verb: "decode"}), mech.VerdictEval, "not one JSON value")
}

// TestDefaultRefusal: a rule none of whose guards is true and with no else
// refuses with "You can't do that." (§4.5, "Evaluation").
func TestDefaultRefusal(t *testing.T) {
	f := newFx(t)
	f.method(t, f.lamp, f.fran, "rub", "this none none", 0, `{"messages": ["caller"]}`,
		`{"v": 1, "cases": [{"when": "false", "result": "ok"}]}`)
	expect(t, f.do(t, f.fran, cmd{this: f.lamp, verb: "rub"}), mech.Refused, r(f.fran)+": You can't do that.")
}

// TestNeedsInference: a tree that reaches a natural-language method is
// abandoned, with nothing logged (§4.5, "Calls").
func TestNeedsInference(t *testing.T) {
	f := newFx(t)
	must(t, f.w.SetMethod(f.lamp, world.Method{Name: "wish", Signature: "this none this", Owner: f.fran, Body: "Grant a wish."}))
	f.method(t, f.lamp, f.fran, "rub", "this none none", 0, `{"calls": [{"object": "this", "method": "wish"}]}`,
		`{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "call", "obj": "this", "method": "wish"}]}}`)
	res := f.do(t, f.fran, cmd{this: f.lamp, verb: "rub"})
	if res.Status != mech.NeedsInference || len(res.Executions) != 0 {
		t.Errorf("status %v, %d executions", res.Status, len(res.Executions))
	}
}
