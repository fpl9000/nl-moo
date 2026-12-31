// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package contract

import (
	"fmt"
	"strings"
	"testing"

	"github.com/fpl9000/nl-moo/internal/world"
)

// TestLampAccepted is the plan's "done when" for M2: the validator accepts
// the §7.3 lamp document under the §7.1 contract, and the world it returns
// has the effects applied while the input world is untouched.
func TestLampAccepted(t *testing.T) {
	w := newWorld(t)
	out := Validate(lampInput(t, w, lampContract, lampDoc))
	expectVerdict(t, out, Accepted, "")
	if got := propValue(t, out.After, lamp, "genie_present"); got != "false" {
		t.Errorf("after: genie_present = %s", got)
	}
	if g, _ := out.After.Object(genie); g.Location != garden {
		t.Errorf("after: genie in %v", g.Location)
	}
	// The input world is unchanged (Validate is pure).
	if got := propValue(t, w, lamp, "genie_present"); got != "true" {
		t.Errorf("input changed: genie_present = %s", got)
	}
	if g, _ := w.Object(genie); g.Location != world.Nothing {
		t.Errorf("input changed: genie in %v", g.Location)
	}
	if err := w.CheckInvariants(); err != nil {
		t.Error(err)
	}
	if err := out.After.CheckInvariants(); err != nil {
		t.Error(err)
	}
	if len(out.Effects) != 3 || out.Effects[2].Target != genie || out.Effects[2].Dest != garden {
		t.Errorf("resolved effects: %+v", out.Effects)
	}
	if len(out.Messages) != 2 || out.Messages[1].ScopeID != garden || out.Messages[1].ExcludeIDs[0] != fran {
		t.Errorf("resolved messages: %+v", out.Messages)
	}
	// Validating twice gives the same verdict (no hidden state).
	expectVerdict(t, Validate(lampInput(t, w, lampContract, lampDoc)), Accepted, "")
}

// TestLampMisreading is §7.1's named regression: the interpreter, confused
// by "the rubber's location", moves the player into the genie instead of
// the genie into the player's room. The move is not in the envelope, so the
// whole document is rejected and nothing changes.
func TestLampMisreading(t *testing.T) {
	w := newWorld(t)
	doc := strings.Replace(lampDoc, `{ "op": "move", "obj": "#412", "to": "#77" }`,
		`{ "op": "move", "obj": "#88", "to": "#412" }`, 1)
	out := Validate(lampInput(t, w, lampContract, doc))
	expectVerdict(t, out, RejectedContract, "allows no move of #88 to #412")
	if out.After != nil || len(out.Effects) != 0 {
		t.Error("a rejected document must carry no effects")
	}
}

// TestLampMutations checks the plan's "rejects every mutation of it that
// leaves the contract": every object, property, destination and scope of
// the lamp document is replaced by each alternative, and the result is
// accepted exactly when the replacement names what the original named.
func TestLampMutations(t *testing.T) {
	w := newWorld(t)
	objects := []string{"#0", "#2", "#5", "#77", "#78", "#88", "#89", "#412", "#1023", "#2077", "#3000",
		"this", "caller", "caller.location", "this.location", "$thing"}
	// What each alternative resolves to for this invocation.
	resolvesTo := map[string]string{"this": "#1023", "caller": "#88", "caller.location": "#77", "this.location": "#88", "$thing": "#5"}
	same := func(a, b string) bool {
		if r, ok := resolvesTo[a]; ok {
			a = r
		}
		if r, ok := resolvesTo[b]; ok {
			b = r
		}
		return a == b
	}
	slots := []struct {
		effect, field, orig string
	}{
		{`{ "op": "set_prop", "obj": "#1023", "prop": "genie_present", "value": false }`, "obj", "#1023"},
		{`{ "op": "move", "obj": "#412", "to": "#77" }`, "obj", "#412"},
		{`{ "op": "move", "obj": "#412", "to": "#77" }`, "to", "#77"},
	}
	for _, s := range slots {
		for _, alt := range objects {
			mutated := strings.Replace(s.effect, fmt.Sprintf(`"%s": "%s"`, s.field, s.orig), fmt.Sprintf(`"%s": "%s"`, s.field, alt), 1)
			doc := strings.Replace(lampDoc, s.effect, mutated, 1)
			out := Validate(lampInput(t, w, lampContract, doc))
			if want := same(alt, s.orig); (out.Verdict == Accepted) != want {
				t.Errorf("%s %s -> %s: verdict %s (%s), want accepted = %v", s.effect, s.field, alt, out.Verdict, out.Detail, want)
			}
		}
	}
	// Scopes: only caller and caller.location (and what they resolve to).
	for _, alt := range objects {
		doc := strings.Replace(lampDoc, `"scope": "caller", "text"`, fmt.Sprintf(`"scope": "%s", "text"`, alt), 1)
		out := Validate(lampInput(t, w, lampContract, doc))
		want := same(alt, "caller") || same(alt, "caller.location")
		if (out.Verdict == Accepted) != want {
			t.Errorf("scope -> %s: verdict %s (%s), want accepted = %v", alt, out.Verdict, out.Detail, want)
		}
	}
	// Properties and values.
	for _, m := range []struct{ from, to string }{
		{`"prop": "genie_present", "value": false`, `"prop": "lit", "value": false`},
		{`"prop": "genie_present", "value": false`, `"prop": "genie_present", "value": "no"`},
		{`"prop": "genie_present", "value": false`, `"prop": "genie_present", "value": null`},
		{`"prop": "genie_present", "value": false`, `"prop": "gold", "value": 5`},
		{`"prop": "description",`, `"prop": "genie_present",`},
	} {
		doc := strings.Replace(lampDoc, m.from, m.to, 1)
		expectVerdict(t, Validate(lampInput(t, w, lampContract, doc)), RejectedContract, "")
	}
	// Effects the contract never mentions.
	for _, extra := range []string{
		`{ "op": "create", "ref": "#new1", "parent": "$thing", "name": "wish" }`,
		`{ "op": "call", "obj": "#412", "method": "grant" }`,
		`{ "op": "move", "obj": "#1023", "to": "#77" }`,
	} {
		doc := strings.Replace(lampDoc, `"effects": [`, `"effects": [`+extra+`,`, 1)
		expectVerdict(t, Validate(lampInput(t, w, lampContract, doc)), RejectedContract, "")
	}
	// A value with no Returns.
	doc := strings.Replace(lampDoc, `"reason": null`, `"reason": null, "value": true`, 1)
	expectVerdict(t, Validate(lampInput(t, w, lampContract, doc)), RejectedContract, "declares no return value")
}

// vcase is one row of a table of validations.
type vcase struct {
	name      string
	contract  string
	doc       string
	principal world.PlayerID // default fran
	acting    bool           // RunsAs: player
	b         *Bindings      // default this=lamp, caller=fran
	quota     int            // default 20
	want      Verdict
	detail    string // substring of Detail or Refusal
}

func runCases(t *testing.T, cases []vcase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			in := lampInput(t, w, c.contract, c.doc)
			if c.principal != 0 {
				in.Principal = c.principal
			}
			in.ActingAsPlayer = c.acting
			if c.b != nil {
				in.Bindings = *c.b
			}
			in.Quotas = FixedQuota(20)
			if c.quota != 0 {
				in.Quotas = FixedQuota(c.quota)
			}
			out := Validate(in)
			expectVerdict(t, out, c.want, c.detail)
			if out.Verdict == Accepted {
				if err := out.After.CheckInvariants(); err != nil {
					t.Errorf("After breaks an invariant: %v", err)
				}
			}
			if out.Verdict == Refused && out.Refusal == "" {
				t.Error("a refusal needs a message for the player")
			}
			if out.Verdict.IsRejection() && out.Detail == "" {
				t.Error("a rejection needs a diagnostic")
			}
			if err := w.CheckInvariants(); err != nil {
				t.Errorf("the input world changed: %v", err)
			}
		})
	}
}

// doc1 wraps one effect in an ok document.
func doc1(effect string) string { return `{"result": "ok", "effects": [` + effect + `]}` }

// TestRejectionClasses covers each rejection class the plan lists for M2.
func TestRejectionClasses(t *testing.T) {
	writeAny := `{"writes": [{"object": "this", "prop": "gold", "type": "any"}, {"object": "this", "prop": "genie_present", "type": "any"},
	              {"object": "this", "prop": "lit", "type": "any"}, {"object": "this", "prop": "note", "type": "any"},
	              {"object": "this", "prop": "proper", "type": "any"}, {"object": "this", "prop": "name", "type": "any"},
	              {"object": "this", "prop": "aliases", "type": "any"}, {"object": "this", "prop": "home", "type": "any"},
	              {"object": "this", "prop": "secret", "type": "any"}, {"object": "this", "prop": "discount", "type": "number", "range": [0, 0.1]}],
	             "moves": [{"object": "this", "to": ["this", "#88", "#3000", "#412"]},
	                       {"object": "caller", "to": ["#412", "#78", "#5"]}]}`
	runCases(t, []vcase{
		{name: "out-of-contract write", contract: lampContract,
			doc: doc1(`{"op": "set_prop", "obj": "this", "prop": "gold", "value": 6}`), want: RejectedContract, detail: "allows no write to #1023.gold"},
		{name: "out-of-range value", contract: writeAny,
			doc: doc1(`{"op": "set_prop", "obj": "this", "prop": "discount", "value": 9}`), want: RejectedContract, detail: "outside the range"},
		{name: "in range, and adds the property", contract: writeAny,
			doc: doc1(`{"op": "set_prop", "obj": "this", "prop": "discount", "value": 0.05}`), want: Accepted},
		{name: "wrong type for the contract", contract: lampContract,
			doc: doc1(`{"op": "set_prop", "obj": "this", "prop": "genie_present", "value": "yes"}`), want: RejectedContract, detail: "want type boolean"},
		{name: "wrong type for the property", contract: writeAny,
			doc: doc1(`{"op": "set_prop", "obj": "this", "prop": "genie_present", "value": "yes"}`), want: RejectedInvariant, detail: "is a boolean property"},
		{name: "null may be written to any property", contract: writeAny,
			doc: doc1(`{"op": "set_prop", "obj": "this", "prop": "genie_present", "value": null}`), want: Accepted},
		{name: "a property defined with null takes its first type", contract: writeAny,
			doc: doc1(`{"op": "set_prop", "obj": "this", "prop": "note", "value": [1, 2]}`), want: Accepted},
		{name: "and keeps it", contract: writeAny,
			doc: `{"result": "ok", "effects": [{"op": "set_prop", "obj": "this", "prop": "note", "value": [1, 2]},
			      {"op": "set_prop", "obj": "this", "prop": "note", "value": "hi"}]}`, want: RejectedInvariant, detail: "is a list property"},
		{name: "clearing to null keeps the type", contract: writeAny,
			doc: `{"result": "ok", "effects": [{"op": "set_prop", "obj": "this", "prop": "genie_present", "value": null},
			      {"op": "set_prop", "obj": "this", "prop": "genie_present", "value": "yes"}]}`, want: RejectedInvariant, detail: "is a boolean property"},
		{name: "schema violation", contract: writeAny,
			doc: doc1(`{"op": "set_prop", "obj": "this", "prop": "gold", "value": -3}`), want: RejectedInvariant, detail: "schema"},
		{name: "schema satisfied", contract: writeAny,
			doc: doc1(`{"op": "set_prop", "obj": "this", "prop": "gold", "value": 300}`), want: Accepted},
		{name: "built-in property type", contract: writeAny,
			doc: doc1(`{"op": "set_prop", "obj": "this", "prop": "proper", "value": "yes"}`), want: RejectedInvariant, detail: "true or false"},
		{name: "empty name", contract: writeAny,
			doc: doc1(`{"op": "set_prop", "obj": "this", "prop": "name", "value": ""}`), want: RejectedInvariant, detail: "non-empty string"},
		{name: "rename", contract: writeAny,
			doc: doc1(`{"op": "set_prop", "obj": "this", "prop": "name", "value": "old lamp"}`), want: Accepted},
		{name: "aliases must be strings", contract: writeAny,
			doc: doc1(`{"op": "set_prop", "obj": "this", "prop": "aliases", "value": ["lamp", 3]}`), want: RejectedInvariant, detail: "list of strings"},
		{name: "home must be an object", contract: writeAny,
			doc: doc1(`{"op": "set_prop", "obj": "this", "prop": "home", "value": "the Garden"}`), want: RejectedInvariant, detail: "object number"},
		{name: "reference to a recycled object", contract: writeAny,
			doc: doc1(`{"op": "set_prop", "obj": "this", "prop": "note", "value": "#500"}`), want: RejectedInvariant, detail: "recycled"},
		{name: "move to an unpermitted destination", contract: lampContract,
			doc: doc1(`{"op": "move", "obj": "#412", "to": "#78"}`), want: RejectedContract, detail: "allows no move of #412 to #78"},
		{name: "contract claims more than the owner may do", contract: writeAny,
			doc: doc1(`{"op": "set_prop", "obj": "this", "prop": "secret", "value": "plugh"}`), want: RejectedPerms, detail: "may not write #1023.secret"},
		{name: "moving someone else's object", contract: writeAny, principal: michelle,
			doc: doc1(`{"op": "move", "obj": "this", "to": "#3000"}`), want: RejectedPerms, detail: "may not move #1023"},
		{name: "containment cycle", contract: writeAny,
			doc: doc1(`{"op": "move", "obj": "this", "to": "this"}`), want: RejectedInvariant, detail: "inside itself"},
		{name: "player into a thing", contract: writeAny, principal: wiz,
			doc: doc1(`{"op": "move", "obj": "caller", "to": "#412"}`), want: RejectedInvariant, detail: "neither a room nor a vehicle"},
		{name: "player to another room", contract: writeAny, principal: wiz,
			doc: doc1(`{"op": "move", "obj": "caller", "to": "#78"}`), want: Accepted},
		{name: "unresolvable target", contract: writeAny,
			doc: doc1(`{"op": "set_prop", "obj": "dobj", "prop": "gold", "value": 1}`), want: RejectedContract, detail: "#-1"},
		{name: "target that does not exist", contract: writeAny,
			doc: doc1(`{"op": "set_prop", "obj": "#9999", "prop": "gold", "value": 1}`), want: RejectedContract, detail: "does not exist"},
		{name: "speech to one player", contract: `{"messages": ["caller", "caller.location"]}`,
			doc: `{"result": "ok", "messages": [{"scope": "caller", "text": "x", "kind": "say", "words": "hi"}]}`, want: RejectedContract, detail: "speech is said in a place"},
		{name: "speech in a room", contract: `{"messages": ["caller", "caller.location"]}`,
			doc: `{"result": "ok", "messages": [{"scope": "caller.location", "text": "x", "kind": "say", "words": "hi"}]}`, want: Accepted},
		{name: "message out of contract", contract: `{"messages": ["caller"]}`,
			doc: `{"result": "ok", "messages": [{"scope": "#89", "text": "psst"}]}`, want: RejectedContract, detail: "no message to #89"},
		{name: "personal text for a listener", contract: `{"messages": ["caller.location"]}`,
			doc: `{"result": "ok", "messages": [{"scope": "caller.location", "text": "Fran waves.", "personal": {"#88": "You wave.", "#89": "Fran waves at you."}}]}`, want: Accepted},
		{name: "personal text for someone elsewhere", contract: `{"messages": ["caller.location"]}`,
			doc: `{"result": "ok", "messages": [{"scope": "caller.location", "text": "x", "personal": {"#90": "y"}}]}`, want: RejectedContract, detail: "does not hear"},
		{name: "personal text for someone excluded", contract: `{"messages": ["caller.location"]}`,
			doc: `{"result": "ok", "messages": [{"scope": "caller.location", "text": "x", "exclude": ["caller"], "personal": {"#88": "y"}}]}`, want: RejectedContract, detail: "does not hear"},
		{name: "personal text for a private message", contract: `{"messages": ["caller"]}`,
			doc: `{"result": "ok", "messages": [{"scope": "caller", "text": "x", "personal": {"#89": "y"}}]}`, want: RejectedContract, detail: "does not hear"},
		{name: "a refusal still checks its messages", contract: `{"messages": ["caller"]}`,
			doc: `{"result": "refuse", "reason": "locked", "messages": [{"scope": "caller.location", "text": "x"}]}`, want: RejectedContract},
		{name: "a refusal", contract: `{"messages": ["caller"]}`,
			doc: `{"result": "refuse", "reason": "locked", "messages": [{"scope": "caller", "text": "It's locked."}]}`, want: Accepted},
		{name: "message to nobody is dropped", contract: `{"messages": ["caller"]}`,
			b:   &Bindings{This: lamp, Caller: world.Nothing, Dobj: world.Nothing, Iobj: world.Nothing, Event: map[string]jsonRaw{}},
			doc: `{"result": "ok", "messages": [{"scope": "caller", "text": "Welcome."}]}`, want: Accepted},
		{name: "a message through nobody is an error", contract: `{"messages": ["caller.location"]}`,
			b:   &Bindings{This: lamp, Caller: world.Nothing, Dobj: world.Nothing, Iobj: world.Nothing},
			doc: `{"result": "ok", "messages": [{"scope": "caller.location", "text": "x"}]}`, want: RejectedContract, detail: "through #-1"},
		{name: "acting as the player without runs_as", contract: lampContract, acting: true,
			doc: lampDoc, want: RejectedContract, detail: "runs_as"},
		{name: "runs_as without acting as the player", contract: `{"runs_as": "player"}`,
			doc: `{"result": "ok"}`, want: RejectedContract, detail: "runs_as"},
	})
}

// TestReturnValues covers §7.3, "Return values".
func TestReturnValues(t *testing.T) {
	ret := `{"returns": {"type": "number", "range": [1, 100]}}`
	runCases(t, []vcase{
		{name: "value in range", contract: ret, doc: `{"result": "ok", "value": 42}`, want: Accepted},
		{name: "value out of range", contract: ret, doc: `{"result": "ok", "value": 101}`, want: RejectedContract, detail: "outside"},
		{name: "value of the wrong type", contract: ret, doc: `{"result": "ok", "value": "42"}`, want: RejectedContract, detail: "want type number"},
		{name: "ok without a value", contract: ret, doc: `{"result": "ok"}`, want: RejectedContract, detail: "must carry one"},
		{name: "a refusal needs no value", contract: ret, doc: `{"result": "refuse"}`, want: Accepted},
		{name: "a value without Returns", contract: `{}`, doc: `{"result": "ok", "value": 1}`, want: RejectedContract, detail: "no return value"},
		{name: "a structured value", contract: `{"returns": {"type": "map"}}`, doc: `{"result": "ok", "value": {"paid": false, "short": 3}}`, want: Accepted},
		{name: "an object value", contract: `{"returns": {"type": "object"}}`, doc: `{"result": "ok", "value": "#412"}`, want: Accepted},
		{name: "not an object value", contract: `{"returns": {"type": "object"}}`, doc: `{"result": "ok", "value": "genie"}`, want: RejectedContract, detail: "object number"},
	})

	// A method may hand back an object it just created, by its placeholder.
	w := newWorld(t)
	out := Validate(lampInput(t, w, `{"returns": {"type": "object"}, "creates": [{"parent": "$thing", "max": 1}]}`,
		`{"result": "ok", "value": "#new1", "effects": [{"op": "create", "ref": "#new1", "parent": "$thing", "name": "coin"}]}`))
	expectVerdict(t, out, Accepted, "")
	if want := `"` + out.Created["#new1"].String() + `"`; string(out.Value) != want {
		t.Errorf("Value = %s, want %s", out.Value, want)
	}
}

// TestSystemObjectAndQuota covers R4 and R5: no one but a wizard writes a
// property of #0, whatever its bits, and no one writes quota.
func TestSystemObjectAndQuota(t *testing.T) {
	c := `{"writes": [{"object": "#0", "prop": "open", "type": "any"}, {"object": "#0", "prop": "fresh", "type": "any"},
	                  {"object": "caller", "prop": "quota", "type": "number"}, {"object": "*", "prop": "quota", "type": "any"}]}`
	runCases(t, []vcase{
		{name: "non-wizard writes #0 despite its w bit", contract: c,
			doc: doc1(`{"op": "set_prop", "obj": "#0", "prop": "open", "value": "#6"}`), want: RejectedPerms, detail: "system object"},
		{name: "non-wizard adds a #0 property", contract: c,
			doc: doc1(`{"op": "set_prop", "obj": "#0", "prop": "fresh", "value": "#6"}`), want: RejectedPerms, detail: "system object"},
		{name: "wizard writes #0", contract: c, principal: wiz,
			doc: doc1(`{"op": "set_prop", "obj": "#0", "prop": "open", "value": "#6"}`), want: Accepted},
		{name: "acting as a non-wizard player, #0 is a refusal", contract: `{"runs_as": "player", "writes": [{"object": "*", "prop": "*", "type": "any"}]}`, acting: true,
			doc: doc1(`{"op": "set_prop", "obj": "#0", "prop": "open", "value": "#6"}`), want: Refused, detail: "You may not change the open of the system object."},
		{name: "quota, even for a wizard", contract: c, principal: wiz,
			doc: doc1(`{"op": "set_prop", "obj": "caller", "prop": "quota", "value": 99}`), want: RejectedContract, detail: "kept by the server"},
		{name: "location, whatever a wildcard says", contract: `{"writes": [{"object": "*", "prop": "*", "type": "any"}]}`, principal: wiz,
			doc: doc1(`{"op": "set_prop", "obj": "this", "prop": "location", "value": "#77"}`), want: RejectedContract, detail: "kept by the server"},
	})
}

// TestOneDefinitionPerName covers §4.2, "Keeping one definition per name":
// adding a property that a descendant already defines is rejected with a
// diagnostic naming the descendant, while the same write to an object that
// inherits the property is an own value and passes.
func TestOneDefinitionPerName(t *testing.T) {
	brassB := &Bindings{This: brass, Caller: fran, Dobj: world.Nothing, Iobj: world.Nothing}
	dentedB := &Bindings{This: dented, Caller: fran, Dobj: world.Nothing, Iobj: world.Nothing}
	c := `{"writes": [{"object": "this", "prop": "lit", "type": "boolean"}]}`
	runCases(t, []vcase{
		{name: "adding lit to the brass lamp", contract: c, b: brassB,
			doc:  doc1(`{"op": "set_prop", "obj": "this", "prop": "lit", "value": true}`),
			want: RejectedInvariant, detail: "#2077.lit was not added: the cracked lamp (#2081), a descendant of the brass lamp (#2077), already defines lit"},
		{name: "a sibling's own definition is no conflict", contract: c, b: dentedB,
			doc: doc1(`{"op": "set_prop", "obj": "this", "prop": "lit", "value": true}`), want: Accepted},
		{name: "as the typing player, still a rejection", contract: `{"runs_as": "player", "writes": [{"object": "dobj", "prop": "*", "type": "any"}]}`,
			acting: true, b: &Bindings{This: fran, Caller: fran, Dobj: brass, Iobj: world.Nothing},
			doc:  doc1(`{"op": "set_prop", "obj": "dobj", "prop": "lit", "value": true}`),
			want: RejectedInvariant, detail: "already defines lit"},
	})

	// The cracked lamp inherits nothing called lit from above, but a child
	// of the cracked lamp inherits it: a write there is an own value.
	w := newWorld(t)
	kid, err := w.Create(cracked, michelle, "chipped lamp", 0)
	if err != nil {
		t.Fatal(err)
	}
	in := Input{State: w, Contract: mustContract(t, c), Doc: mustDoc(t, doc1(`{"op": "set_prop", "obj": "this", "prop": "lit", "value": true}`)),
		Bindings: Bindings{This: kid, Caller: michelle, Dobj: world.Nothing, Iobj: world.Nothing}, Principal: michelle}
	out := Validate(in)
	expectVerdict(t, out, Accepted, "")
	if out.Effects[0].Adds {
		t.Error("a write to an inherited property is an own value, not an addition")
	}
	if o, _ := out.After.Object(kid); string(o.Props["lit"].Value) != "true" {
		t.Errorf("own value = %s", o.Props["lit"].Value)
	}
}

// TestRunsAsPlayer covers §4.4, "Acting as the typing player": a wizard's
// command with a wildcard contract may attempt any write, and succeeds only
// where the typing player may write; where the player may not, it is a
// refusal with a message for the player, not a rejection.
func TestRunsAsPlayer(t *testing.T) {
	describe := `{"runs_as": "player", "writes": [{"object": "dobj", "prop": "description", "type": "string"}], "messages": ["caller"]}`
	set := `{"runs_as": "player", "writes": [{"object": "*", "prop": "*", "type": "any"}], "messages": ["caller"]}`
	at := func(dobj world.ObjID) *Bindings {
		return &Bindings{This: fran, Caller: fran, Dobj: dobj, Iobj: world.Nothing}
	}
	desc := doc1(`{"op": "set_prop", "obj": "dobj", "prop": "description", "value": "Shiny."}`)
	runCases(t, []vcase{
		// The method is the wizard's, but it acts as Fran.
		{name: "describe your own lamp", contract: describe, principal: fran, acting: true, b: at(lamp), doc: desc, want: Accepted},
		{name: "describe Michelle's chest", contract: describe, principal: fran, acting: true, b: at(chest), doc: desc,
			want: Refused, detail: "You may not change the description of the chest."},
		{name: "the same write as the wizard owner", contract: `{"writes": [{"object": "dobj", "prop": "description", "type": "string"}]}`,
			principal: wiz, b: at(chest), doc: desc, want: Accepted},
		{name: "a non-acting method is rejected, not refused", contract: `{"writes": [{"object": "dobj", "prop": "description", "type": "string"}]}`,
			principal: fran, b: at(chest), doc: desc, want: RejectedPerms},
		{name: "@set on your own object", contract: set, principal: fran, acting: true, b: at(world.Nothing),
			doc: doc1(`{"op": "set_prop", "obj": "#1023", "prop": "title", "value": "the Lamp"}`), want: Accepted},
		{name: "@set adding to someone else's object", contract: set, principal: fran, acting: true, b: at(world.Nothing),
			doc: doc1(`{"op": "set_prop", "obj": "#3000", "prop": "title", "value": "x"}`), want: Refused, detail: "You may not add title to the chest."},
		{name: "@set on Michelle's unreadable secret", contract: set, principal: fran, acting: true, b: at(world.Nothing),
			doc: doc1(`{"op": "set_prop", "obj": "#1023", "prop": "secret", "value": "x"}`), want: Refused, detail: "You may not change the secret of the lamp."},
		{name: "a contract failure is still a rejection", contract: describe, principal: fran, acting: true, b: at(lamp),
			doc: doc1(`{"op": "set_prop", "obj": "dobj", "prop": "gold", "value": 1}`), want: RejectedContract},
		{name: "an invariant failure is still a rejection", contract: set, principal: fran, acting: true, b: at(world.Nothing),
			doc: doc1(`{"op": "set_prop", "obj": "#1023", "prop": "gold", "value": -1}`), want: RejectedInvariant},
		{name: "a parse-level failure of the speech rules is still a rejection", contract: set, principal: fran, acting: true, b: at(world.Nothing),
			doc: `{"result": "ok", "messages": [{"scope": "caller", "text": "x", "kind": "say", "words": "x"}]}`, want: RejectedContract},
	})
}

// TestCreate covers §7.3, "Creating objects", and its four checks (the
// fourth, care, is a save-time check of M7's @program).
func TestCreate(t *testing.T) {
	dispenser := `{"creates": [{"parent": "$thing", "max": 2}],
	               "moves": [{"object": "created", "to": ["caller"]}],
	               "writes": [{"object": "created", "prop": "description", "type": "string"}, {"object": "this", "prop": "last", "type": "any"}],
	               "messages": ["caller", "created"]}`
	coin := `{"op": "create", "ref": "#new1", "parent": "$thing", "name": "silver coin"}`
	runCases(t, []vcase{
		{name: "create, describe and hand over", contract: dispenser,
			doc: `{"result": "ok", "effects": [` + coin + `,
			       {"op": "set_prop", "obj": "#new1", "prop": "description", "value": "A silver coin."},
			       {"op": "move", "obj": "#new1", "to": "caller"},
			       {"op": "set_prop", "obj": "this", "prop": "last", "value": "#new1"}],
			      "messages": [{"scope": "caller", "text": "Clink."}]}`, want: Accepted},
		{name: "a parent the contract does not name", contract: dispenser,
			doc: doc1(`{"op": "create", "ref": "#new1", "parent": "$container", "name": "box"}`), want: RejectedContract, detail: "no child of #6"},
		{name: "more than max", contract: dispenser,
			doc: `{"result": "ok", "effects": [` + coin + `,
			       {"op": "create", "ref": "#new2", "parent": "$thing", "name": "b"},
			       {"op": "create", "ref": "#new3", "parent": "$thing", "name": "c"}]}`, want: RejectedContract, detail: "no more children"},
		{name: "a parent that is not fertile", contract: `{"creates": [{"parent": "#3000", "max": 1}]}`,
			doc: doc1(`{"op": "create", "ref": "#new1", "parent": "#3000", "name": "x"}`), want: RejectedPerms, detail: "create children of #3000"},
		{name: "beyond the quota", contract: dispenser, quota: 5, // Fran owns 4 objects
			doc:  `{"result": "ok", "effects": [` + coin + `, {"op": "create", "ref": "#new2", "parent": "$thing", "name": "b"}]}`,
			want: RejectedPerms, detail: "quota of 5"},
		{name: "within the quota", contract: dispenser, quota: 6,
			doc: `{"result": "ok", "effects": [` + coin + `, {"op": "create", "ref": "#new2", "parent": "$thing", "name": "b"}]}`, want: Accepted},
		{name: "beyond the quota, acting as the player", contract: `{"runs_as": "player", "creates": [{"parent": "dobj", "max": 1}]}`,
			acting: true, quota: 4, b: &Bindings{This: fran, Caller: fran, Dobj: thing, Iobj: world.Nothing},
			doc: doc1(`{"op": "create", "ref": "#new1", "parent": "dobj", "name": "x"}`), want: Refused, detail: "You have no quota left."},
		{name: "a wizard has no quota", contract: dispenser, principal: wiz, quota: 1,
			doc: doc1(coin), want: Accepted},
		{name: "another owner, not a wizard", contract: dispenser,
			doc: doc1(`{"op": "create", "ref": "#new1", "parent": "$thing", "name": "x", "owner": "#89"}`), want: RejectedPerms, detail: "another owner"},
		{name: "another owner, wizard", contract: dispenser, principal: wiz,
			doc: `{"result": "ok", "effects": [{"op": "create", "ref": "#new1", "parent": "$thing", "name": "x", "owner": "caller"},
			      {"op": "move", "obj": "#new1", "to": "caller"}]}`, want: Accepted},
		{name: "another owner who is out of quota", contract: dispenser, principal: wiz, quota: 1,
			doc: doc1(`{"op": "create", "ref": "#new1", "parent": "$thing", "name": "x", "owner": "caller"}`), want: RejectedPerms, detail: "quota"},
		{name: "an owner that is not a player", contract: dispenser, principal: wiz,
			doc: doc1(`{"op": "create", "ref": "#new1", "parent": "$thing", "name": "x", "owner": "#412"}`), want: RejectedContract, detail: "not a player"},
		{name: "created does not cover an old object", contract: dispenser,
			doc: doc1(`{"op": "move", "obj": "#412", "to": "caller"}`), want: RejectedContract},
		{name: "a placeholder is a parent", contract: `{"creates": [{"parent": "$thing", "max": 1}, {"parent": "created", "max": 1}]}`,
			doc: `{"result": "ok", "effects": [` + coin + `, {"op": "create", "ref": "#new2", "parent": "#new1", "name": "y"}]}`, want: Accepted},
	})

	// The new objects' numbers, owners and places.
	w := newWorld(t)
	in := lampInput(t, w, dispenser, `{"result": "ok", "effects": [`+coin+`,
	       {"op": "move", "obj": "#new1", "to": "caller"},
	       {"op": "set_prop", "obj": "this", "prop": "last", "value": "#new1"}]}`)
	out := Validate(in)
	expectVerdict(t, out, Accepted, "")
	id := out.Created["#new1"]
	if id != w.NextID() {
		t.Errorf("#new1 = %v, want the next number %v", id, w.NextID())
	}
	o, ok := out.After.Object(id)
	if !ok || o.Owner != fran || o.Parent != thing || o.Location != fran || o.Name != "silver coin" {
		t.Errorf("new object %+v", o)
	}
	if got := propValue(t, out.After, lamp, "last"); got != `"`+id.String()+`"` {
		t.Errorf("the placeholder in the value became %s", got)
	}
	if w.IsLive(id) {
		t.Error("the input world gained the object")
	}
}

// TestSequencePoints covers §4.5, "Evaluation": plain effects and messages
// resolve against the state at the most recent sequence point, so they do
// not see each other, while a call is a sequence point.
func TestSequencePoints(t *testing.T) {
	c := `{"moves": [{"object": "caller", "to": ["#78", "#77"]}],
	       "messages": ["caller.location"],
	       "calls": [{"object": "this", "method": "Chime"}]}`
	// Wizard-owned, so that moving the caller is allowed.
	cases := []struct {
		name string
		doc  string
		want world.ObjID // where caller.location resolved for the message
	}{
		{"without a call, the message sees the room being left",
			`{"result": "ok", "effects": [{"op": "move", "obj": "caller", "to": "#78"}],
			  "messages": [{"scope": "caller.location", "text": "Fran leaves."}]}`, garden},
		{"after a call, the message sees the state the call left",
			`{"result": "ok", "effects": [{"op": "move", "obj": "caller", "to": "#78"}, {"op": "call", "obj": "this", "method": "chime"}],
			  "messages": [{"scope": "caller.location", "text": "Fran arrives."}]}`, cellar},
	}
	for _, cc := range cases {
		t.Run(cc.name, func(t *testing.T) {
			w := newWorld(t)
			in := lampInput(t, w, c, cc.doc)
			in.Principal = wiz
			out := Validate(in)
			expectVerdict(t, out, Accepted, "")
			if got := out.Messages[0].ScopeID; got != cc.want {
				t.Errorf("caller.location resolved to %v, want %v", got, cc.want)
			}
		})
	}
	// Effects after a call resolve against the new state: caller.location
	// as a destination now means the Cellar, which the contract allows.
	runCases(t, []vcase{
		{name: "call matched without regard to case", contract: c, principal: wiz,
			doc: doc1(`{"op": "call", "obj": "this", "method": "CHIME", "args": {"tune": "#new1"}}`), want: Accepted},
		{name: "call not in the contract", contract: c, principal: wiz,
			doc: doc1(`{"op": "call", "obj": "#412", "method": "chime"}`), want: RejectedContract, detail: "no call to #412:chime"},
	})
}

// TestValidateText covers step 1 through ValidateText.
func TestValidateText(t *testing.T) {
	w := newWorld(t)
	in := lampInput(t, w, lampContract, lampDoc)
	out := ValidateText(in, []byte("Sure! Here is the document:\n```json\n"+lampDoc+"\n```\n"))
	expectVerdict(t, out, Accepted, "")
	expectVerdict(t, ValidateText(in, []byte(`{"result": "ok", "effects": [{"op": "teleport"}]}`)), RejectedParse, "unknown op")
	expectVerdict(t, ValidateText(in, []byte(`I would rather not.`)), RejectedParse, "no JSON")
}

// TestQuotaFromAccounts: with no QuotaSource given, the create check reads
// the quota from the world's players table (§4.1, §5), which M3 supplies.
func TestQuotaFromAccounts(t *testing.T) {
	dispenser := `{"creates": [{"parent": "$thing", "max": 3}], "moves": [{"object": "created", "to": ["caller"]}]}`
	coin := `{"op": "create", "ref": "#new1", "parent": "$thing", "name": "silver coin"}`
	doc := `{"result": "ok", "effects": [` + coin + `]}`

	w := newWorld(t)
	out := Validate(lampInput(t, w, dispenser, doc))
	expectVerdict(t, out, Accepted, "")

	// Fran's quota is exactly what she owns now: no room for one more.
	w = newWorld(t)
	if err := w.SetAccount(fran, world.Account{PwHash: "h", Quota: w.OwnedCount(fran)}); err != nil {
		t.Fatal(err)
	}
	out = Validate(lampInput(t, w, dispenser, doc))
	expectVerdict(t, out, RejectedPerms, "quota of")
}

// TestNameAndAliasesApplied checks that writes to the built-in name and
// aliases are applied to Outcome.After, which the engine commits (M4).
func TestNameAndAliasesApplied(t *testing.T) {
	w := newWorld(t)
	out := Validate(lampInput(t, w, `{"writes": [{"object": "this", "prop": "name", "type": "any"}, {"object": "this", "prop": "aliases", "type": "any"}]}`,
		`{"result": "ok", "effects": [
		    {"op": "set_prop", "obj": "this", "prop": "name", "value": "old lamp"},
		    {"op": "set_prop", "obj": "this", "prop": "aliases", "value": ["lamp", "relic"]}]}`))
	expectVerdict(t, out, Accepted, "")
	o, _ := out.After.Object(lamp)
	if o.Name != "old lamp" || len(o.Aliases) != 2 || o.Aliases[1] != "relic" {
		t.Errorf("after: name %q, aliases %q", o.Name, o.Aliases)
	}
	if orig, _ := w.Object(lamp); orig.Name != "lamp" {
		t.Errorf("the input world changed: %q", orig.Name)
	}
}
