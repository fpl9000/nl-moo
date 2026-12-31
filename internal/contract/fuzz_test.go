// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package contract

// Fuzz tests, run with Go's built-in fuzzing:
//
//	go test ./internal/contract -run '^$' -fuzz FuzzValidate -fuzztime 60s
//
// Without -fuzz, "go test" runs each fuzz function once on its seed corpus,
// so the seeds are ordinary regression tests in CI. With -fuzz, the engine
// mutates the seeds into new inputs and keeps any that reach new code; an
// input that fails is saved under testdata/fuzz/ so it becomes a seed.

import (
	"testing"

	"github.com/fpl9000/nl-moo/internal/world"
)

// fuzzSeeds are effects documents to start mutating from: valid documents
// that reach every op, and near misses.
var fuzzSeeds = []string{
	lampDoc,
	`{"result": "refuse", "reason": "locked", "messages": [{"scope": "caller", "text": "It's locked."}]}`,
	`{"result": "ok", "effects": [{"op": "create", "ref": "#new1", "parent": "$thing", "name": "coin"},
	   {"op": "move", "obj": "#new1", "to": "caller"},
	   {"op": "set_prop", "obj": "#new1", "prop": "description", "value": "A coin."},
	   {"op": "call", "obj": "this", "method": "m", "args": {"coin": "#new1"}}],
	  "messages": [{"scope": "caller.location", "kind": "say", "words": "Ta-da", "text": "Ta-da!", "personal": {"#88": "You say ta-da."}}]}`,
	`{"result": "ok", "effects": [{"op": "set_prop", "obj": "#3000", "prop": "open", "value": true},
	   {"op": "move", "obj": "#1023", "to": "#3000"}, {"op": "set_prop", "obj": "#0", "prop": "open", "value": "#6"}]}`,
	`{"result": "ok", "effects": [{"op": "set_prop", "obj": "#2077", "prop": "lit", "value": true},
	   {"op": "set_prop", "obj": "#1023", "prop": "secret", "value": 1},
	   {"op": "move", "obj": "caller", "to": "#412"}, {"op": "set_prop", "obj": "this", "prop": "quota", "value": 1}]}`,
	`{"result": "ok", "value": 3}`,
}

// FuzzParseEffectsDoc: the parser never panics, and whatever it accepts
// the validator can process without panicking.
func FuzzParseEffectsDoc(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add([]byte(s))
	}
	w := newWorld(f)
	c := mustContract(f, lampContract)
	f.Fuzz(func(t *testing.T, data []byte) {
		doc, err := ParseEffectsDoc(data)
		if err != nil {
			return
		}
		Validate(Input{State: w, Contract: c, Doc: doc, Principal: fran,
			Bindings: Bindings{This: lamp, Caller: fran, Dobj: world.Nothing, Iobj: world.Nothing}})
	})
}

// permissive allows every effect, so that the fuzzer's documents reach the
// permission and invariant checks instead of stopping at the contract.
// Validate does not apply save-time checks, so a non-wizard may hold it
// here.
const permissive = `{"writes": [{"object": "*", "prop": "*", "type": "any"}],
  "moves": [{"object": "*", "to": ["*"]}],
  "creates": [{"parent": "*", "max": 3}],
  "messages": ["*"],
  "calls": [{"object": "*", "method": "m"}]}`

// FuzzValidate checks the property the plan asks of M2's fuzzing: no
// document both fails a permission check and is accepted. Every accepted
// document's effects are re-checked against the world it produced with the
// permission functions of internal/world, independently of the validator,
// and the input world must be unchanged and every world consistent.
func FuzzValidate(f *testing.F) {
	for _, s := range fuzzSeeds {
		for who := range uint8(5) {
			f.Add([]byte(s), who)
		}
	}
	principals := []world.PlayerID{fran, michelle, bob, wiz, fran}
	f.Fuzz(func(t *testing.T, data []byte, who uint8) {
		doc, err := ParseEffectsDoc(data)
		if err != nil {
			return
		}
		w := newWorld(t)
		next := w.NextID()
		pr := principals[int(who)%len(principals)]
		acting := int(who)%len(principals) == 4 // fran, acting as the typing player
		c := mustContract(t, permissive)
		if acting {
			c.RunsAs = RunsAsPlayer
		}
		out := Validate(Input{State: w, Contract: c, Doc: doc, Principal: pr, ActingAsPlayer: acting,
			Quotas:   FixedQuota(6),
			Bindings: Bindings{This: lamp, Caller: fran, Dobj: chest, Iobj: world.Nothing}})

		if err := w.CheckInvariants(); err != nil || w.NextID() != next {
			t.Fatalf("the input world changed: %v", err)
		}
		if out.Verdict != Accepted {
			if out.Detail == "" {
				t.Fatalf("verdict %s without a detail", out.Verdict)
			}
			return
		}
		a := out.After
		if err := a.CheckInvariants(); err != nil {
			t.Fatalf("an accepted document broke an invariant: %v", err)
		}
		for i, e := range out.Effects {
			var err error
			switch e.Op {
			case OpSetProp:
				if e.Adds {
					err = a.CheckDefineProp(pr, e.Target)
				} else {
					err = a.CheckWriteProp(pr, e.Target, e.Prop)
				}
				if world.IsReadOnlyName(e.Prop) {
					t.Fatalf("effects[%d] wrote %s", i, e.Prop)
				}
			case OpMove:
				err = a.CheckMove(pr, e.Target)
			case OpCreate:
				err = a.CheckCreateChild(pr, e.Parent)
				if e.Owner != pr && !a.IsWizard(pr) {
					t.Fatalf("effects[%d]: a non-wizard gave %v to %v", i, e.NewID, e.Owner)
				}
			}
			if err != nil {
				t.Fatalf("accepted, but effects[%d] (%s) fails a permission check: %v", i, e.Op, err)
			}
		}
	})
}
