// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package contract

// Shared test fixtures. The world uses the object numbers of the design's
// examples (§7.1, §7.3, §4.2), built with world.Load so the numbers can be
// chosen:
//
//	#0     system object, $thing = #5, $container = #6, $nothing = #-1
//	#1     root object, defines description, proper and fizzle_msg
//	#2     Wizard, a wizard player, in the Garden
//	#5     generic thing ($thing), fertile
//	#6     generic container ($container), fertile, a child of #5
//	#77    the Garden, a room owned by the wizard
//	#78    the Cellar, another room
//	#88    Fran, a player, in the Garden
//	#89    Michelle, a player, in the Garden
//	#90    Bob, a player, in the Cellar
//	#412   the genie, Fran's, nowhere
//	#1023  the lamp, Fran's, carried by Fran: genie_present, gold (with a
//	       schema), Michelle's secret (no bits), and its own description
//	       and proper, as the c bit copies them
//	#2077  the brass lamp, Fran's, fertile
//	#2081  the cracked lamp, Michelle's, a child of #2077, defines lit
//	#2082  the dented lamp, Fran's, a child of #2077
//	#3000  Michelle's chest, a child of #6, in the Garden
//	#500   recycled

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fpl9000/nl-moo/internal/world"
)

const (
	sysObj   world.ObjID = 0
	root     world.ObjID = 1
	wiz      world.ObjID = 2
	thing    world.ObjID = 5
	cont     world.ObjID = 6
	garden   world.ObjID = 77
	cellar   world.ObjID = 78
	fran     world.ObjID = 88
	michelle world.ObjID = 89
	bob      world.ObjID = 90
	genie    world.ObjID = 412
	lamp     world.ObjID = 1023
	brass    world.ObjID = 2077
	cracked  world.ObjID = 2081
	dented   world.ObjID = 2082
	chest    world.ObjID = 3000
	gone     world.ObjID = 500
)

// p builds a property's definition, whose type is fixed by its value unless
// that is null (§4.2, "A property's type").
func p(owner world.PlayerID, perms world.PropPerms, value string) world.Property {
	pr := world.Property{Value: world.JSONValue(value), Owner: owner, Perms: perms}
	if k := world.ValueKind(pr.Value); k != world.KindNull {
		pr.Type = k
	}
	return pr
}

// own builds an object's own value for a property defined on an ancestor,
// which records no type of its own.
func own(owner world.PlayerID, perms world.PropPerms, value string) world.Property {
	return world.Property{Value: world.JSONValue(value), Owner: owner, Perms: perms}
}

const rc = world.PropRead | world.PropCopy

// newWorld builds the fixture world.
func newWorld(t testing.TB) *world.World {
	t.Helper()
	obj := func(id, parent world.ObjID, owner world.PlayerID, name string, loc world.ObjID, flags world.ObjFlags, props map[string]world.Property) *world.Object {
		if props == nil {
			props = map[string]world.Property{}
		}
		return &world.Object{ID: id, Parent: parent, Owner: owner, Name: name, Location: loc, Flags: flags, Props: props}
	}
	objs := []*world.Object{
		obj(sysObj, root, wiz, "system object", world.Nothing, 0, map[string]world.Property{
			"thing":     p(wiz, world.PropRead, `"#5"`),
			"container": p(wiz, world.PropRead, `"#6"`),
			"nothing":   p(wiz, world.PropRead, `"#-1"`),
			"open":      p(wiz, world.PropRead|world.PropWrite, `"#5"`),
			// #0 may hold any type of value (§12.1, decided Dec 23,
			// 2026), but a $name must still name an object.
			"welcome_msg": p(wiz, world.PropRead, `"Welcome!"`),
			"settings":    p(wiz, world.PropRead, `{"k":"#78"}`),
		}),
		obj(root, world.Nothing, wiz, "root object", world.Nothing, world.FlagFertile, map[string]world.Property{
			"description": p(wiz, rc, `""`),
			"proper":      p(wiz, rc, `false`),
			"fizzle_msg":  p(wiz, rc, `"Nothing seems to happen."`),
		}),
		obj(wiz, root, wiz, "Wizard", garden, world.FlagPlayer|world.FlagWizard, nil),
		obj(thing, root, wiz, "generic thing", world.Nothing, world.FlagFertile, nil),
		obj(cont, thing, wiz, "generic container", world.Nothing, world.FlagFertile, nil),
		obj(garden, root, wiz, "Garden", world.Nothing, world.FlagRoom, nil),
		obj(cellar, root, wiz, "Cellar", world.Nothing, world.FlagRoom, nil),
		obj(fran, root, fran, "Fran", garden, world.FlagPlayer, map[string]world.Property{"proper": own(fran, rc, `true`)}),
		obj(michelle, root, michelle, "Michelle", garden, world.FlagPlayer, map[string]world.Property{"proper": own(michelle, rc, `true`)}),
		obj(bob, root, bob, "Bob", cellar, world.FlagPlayer, map[string]world.Property{"proper": own(bob, rc, `true`)}),
		obj(genie, thing, fran, "genie", world.Nothing, 0, nil),
		obj(lamp, thing, fran, "lamp", fran, 0, map[string]world.Property{
			"genie_present": p(fran, world.PropRead, `true`),
			"gold": {Value: world.JSONValue(`5`), Owner: fran, Perms: world.PropRead, Type: world.KindNumber,
				Schema: world.JSONValue(`{"type":"integer","minimum":0}`)},
			"secret": p(michelle, 0, `"xyzzy"`),
			// The values that the c bit copied from #1 when the lamp was
			// created, owned by the lamp's owner (§4.2).
			"description": own(fran, rc, `"A brass lamp."`),
			"proper":      own(fran, rc, `false`),
			"note":        p(fran, world.PropRead, `null`),
		}),
		obj(brass, thing, fran, "brass lamp", world.Nothing, world.FlagFertile, nil),
		obj(cracked, brass, michelle, "cracked lamp", world.Nothing, 0, map[string]world.Property{"lit": p(michelle, rc, `false`)}),
		obj(dented, brass, fran, "dented lamp", world.Nothing, 0, nil),
		obj(chest, cont, michelle, "chest", garden, 0, nil),
	}
	// Each player has a players row (§5) with the default quota, which the
	// validator's create check reads when a test supplies no QuotaSource.
	accounts := map[world.PlayerID]world.Account{}
	for _, id := range []world.ObjID{wiz, fran, michelle, bob} {
		accounts[id] = world.Account{PwHash: "not a real hash", Quota: DefaultQuota}
	}
	w, err := world.LoadWithAccounts(objs, []world.ObjID{gone}, 3001, accounts)
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	// The lamp has a method chime for the tests of calls, which since M5
	// check that the callee exists (§7.4, step 3). It is Fran's, so her
	// methods may call it whatever its x bit.
	err = w.SetMethod(lamp, world.Method{Name: "chime", Signature: "this none this", Owner: fran,
		Rule: world.JSONValue(`{"v": 1, "cases": []}`)})
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	return w
}

// lampContract is the brass lamp's contract from §7.1.
const lampContract = `{
  "writes":   [ { "object": "this", "prop": "genie_present", "type": "boolean" },
                { "object": "this", "prop": "description",   "type": "string" } ],
  "moves":    [ { "object": "#412", "to": ["caller.location"] } ],
  "messages": [ "caller", "caller.location" ],
  "calls":    [],
  "random":   false
}`

// lampDoc is the effects document of §7.3 for rubbing the lamp.
const lampDoc = `{
  "effects": [
    { "op": "set_prop", "obj": "#1023", "prop": "genie_present", "value": false },
    { "op": "set_prop", "obj": "#1023", "prop": "description",
      "value": "A brass lamp, its surface now cold and tarnished." },
    { "op": "move", "obj": "#412", "to": "#77" }
  ],
  "messages": [
    { "scope": "caller", "text": "You rub the lamp. The metal grows warm..." },
    { "scope": "caller.location",
      "text": "Purple smoke erupts from Fran's lamp, coalescing into a towering genie!",
      "exclude": ["caller"] }
  ],
  "result": "ok",
  "reason": null
}`

// mustContract parses a contract or fails the test.
func mustContract(t testing.TB, s string) *EffectContract {
	t.Helper()
	c, err := ParseContract([]byte(s))
	if err != nil {
		t.Fatalf("ParseContract(%s): %v", s, err)
	}
	return c
}

// mustDoc parses an effects document or fails the test.
func mustDoc(t testing.TB, s string) *EffectsDoc {
	t.Helper()
	d, err := ParseEffectsDoc([]byte(s))
	if err != nil {
		t.Fatalf("ParseEffectsDoc(%s): %v", s, err)
	}
	return d
}

// lampInput is the Input for Fran rubbing the lamp: the lamp's method is
// Fran's, so Fran is the principal.
func lampInput(t testing.TB, w *world.World, contract, doc string) Input {
	t.Helper()
	return Input{
		State:     w,
		Contract:  mustContract(t, contract),
		Doc:       mustDoc(t, doc),
		Bindings:  Bindings{This: lamp, Caller: fran, Dobj: world.Nothing, Iobj: world.Nothing},
		Principal: fran,
	}
}

// expectVerdict fails the test unless out has the verdict and, when
// detail is not empty, a Detail or Refusal containing it.
func expectVerdict(t *testing.T, out *Outcome, want Verdict, detail string) {
	t.Helper()
	if out.Verdict != want {
		t.Fatalf("verdict %s (%s), want %s", out.Verdict, out.Detail, want)
	}
	if detail != "" && !strings.Contains(out.Detail, detail) && !strings.Contains(out.Refusal, detail) {
		t.Fatalf("detail %q / refusal %q does not contain %q", out.Detail, out.Refusal, detail)
	}
}

// propValue reads a property's value from a world as a string.
func propValue(t *testing.T, w *world.World, obj world.ObjID, name string) string {
	t.Helper()
	pr, _, err := w.LookupProp(obj, name)
	if err != nil {
		t.Fatalf("LookupProp(%v, %s): %v", obj, name, err)
	}
	return string(pr.Value)
}

// jsonRaw shortens json.RawMessage in test tables.
type jsonRaw = json.RawMessage
