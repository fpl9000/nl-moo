// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package contract

import (
	"strings"
	"testing"
)

// TestParseContract covers the strict reading of a contract.
func TestParseContract(t *testing.T) {
	c := mustContract(t, `{
	  "writes":   [ {"prop": "this.discount", "type": "number", "range": [0, 0.1], "tolerance": 0.02},
	                {"prop": "this.mood", "type": "string", "compare": "exact"} ],
	  "moves":    [ {"object": "created", "to": ["caller", "caller.location"]} ],
	  "creates":  [ {"parent": "$thing", "max": 2} ],
	  "messages": [ "caller" ],
	  "calls":    [ {"object": "#2078", "method": "debit", "may_refuse": true},
	                {"object": "this", "method": "jingle"} ],
	  "returns":  {"type": "number", "range": [1, 100]},
	  "random":   true,
	  "proposes": false,
	  "runs_as":  "player"
	}`)
	switch {
	case len(c.Writes) != 2 || c.Writes[0].Range == nil || c.Writes[0].Range[1] != 0.1 || *c.Writes[0].Tolerance != 0.02:
		t.Errorf("writes: %+v", c.Writes)
	case c.Writes[1].Compare != CompareExact:
		t.Errorf("compare: %+v", c.Writes[1])
	case len(c.Moves) != 1 || len(c.Moves[0].To) != 2 || c.Moves[0].Object.Root != RootCreated:
		t.Errorf("moves: %+v", c.Moves)
	case len(c.Creates) != 1 || c.Creates[0].Max != 2:
		t.Errorf("creates: %+v", c.Creates)
	case len(c.Calls) != 2 || !c.Calls[0].MayRefuse || c.Calls[1].MayRefuse:
		t.Errorf("calls: %+v", c.Calls)
	case c.Returns == nil || c.Returns.Type != TypeNumber:
		t.Errorf("returns: %+v", c.Returns)
	case !c.Random || c.Proposes || c.RunsAs != RunsAsPlayer:
		t.Errorf("flags: %+v", c)
	}

	// The empty contract.
	for _, s := range []string{``, `null`, `{}`} {
		c, err := ParseContract([]byte(s))
		if err != nil || c.RunsAs != RunsAsOwner || len(c.Writes) != 0 {
			t.Errorf("ParseContract(%q) = %+v, %v", s, c, err)
		}
	}

	bad := []struct{ name, json, errHas string }{
		{"unknown field", `{"writez": []}`, `unknown field "writez"`},
		{"wrong case", `{"Writes": []}`, `unknown field "Writes"`},
		{"old calls_may_fail", `{"calls_may_fail": true}`, "calls_may_fail"},
		{"duplicate key", `{"random": true, "random": false}`, "twice"},
		{"trailing data", `{} {}`, "single"},
		{"not an object", `[]`, "JSON object"},
		{"write without type", `{"writes": [{"prop": "this.x"}]}`, `"type"`},
		{"unknown type", `{"writes": [{"prop": "this.x", "type": "integer"}]}`, "unknown type"},
		{"bad property selector", `{"writes": [{"prop": "this", "type": "any"}]}`, "property selector"},
		{"range on a string", `{"writes": [{"prop": "this.x", "type": "string", "range": [0, 1]}]}`, "only to type number"},
		{"range upside down", `{"writes": [{"prop": "this.x", "type": "number", "range": [2, 1]}]}`, "above"},
		{"range of three", `{"writes": [{"prop": "this.x", "type": "number", "range": [0, 1, 2]}]}`, "[low, high]"},
		{"negative tolerance", `{"writes": [{"prop": "this.x", "type": "number", "tolerance": -1}]}`, "tolerance"},
		{"tolerance on a string", `{"writes": [{"prop": "this.x", "type": "string", "tolerance": 1}]}`, "tolerance"},
		{"compare on a number", `{"writes": [{"prop": "this.x", "type": "number", "compare": "exact"}]}`, "compare"},
		{"compare loosely", `{"writes": [{"prop": "this.x", "type": "string", "compare": "loose"}]}`, "compare"},
		{"move without to", `{"moves": [{"object": "this"}]}`, `"to"`},
		{"move to nowhere listed", `{"moves": [{"object": "this", "to": []}]}`, "destination"},
		{"fan-out in a move", `{"moves": [{"object": "this.contents[*]", "to": ["caller"]}]}`, "fan out"},
		{"create max 0", `{"creates": [{"parent": "this", "max": 0}]}`, "at least 1"},
		{"create max 1.5", `{"creates": [{"parent": "this", "max": 1.5}]}`, "whole number"},
		{"create without max", `{"creates": [{"parent": "this"}]}`, `"max"`},
		{"message not a string", `{"messages": [12]}`, "want a string"},
		{"call without method", `{"calls": [{"object": "this"}]}`, `"method"`},
		{"call with blank method", `{"calls": [{"object": "this", "method": " x"}]}`, "method name"},
		{"may_refuse not boolean", `{"calls": [{"object": "this", "method": "x", "may_refuse": "yes"}]}`, "true or false"},
		{"runs_as unknown", `{"runs_as": "wizard"}`, "runs_as"},
		{"random not boolean", `{"random": 1}`, "true or false"},
		{"returns without type", `{"returns": {}}`, `"type"`},
		{"returns prop", `{"returns": {"type": "any", "prop": "this.x"}}`, `unknown field "prop"`},
	}
	for _, b := range bad {
		t.Run(b.name, func(t *testing.T) {
			_, err := ParseContract([]byte(b.json))
			if err == nil || !strings.Contains(err.Error(), b.errHas) {
				t.Fatalf("err = %v, want one containing %q", err, b.errHas)
			}
		})
	}
}

// TestContractCheck covers the save-time checks a contract fails on its
// own: wildcards and proposes for non-wizards, roots in the wrong place, and
// writes to the server's read-only names.
func TestContractCheck(t *testing.T) {
	plain := SaveContext{}
	wizard := SaveContext{WizardOwned: true}
	hook := SaveContext{Hook: true}
	cases := []struct {
		name     string
		contract string
		ctx      SaveContext
		errHas   string // "" for a contract that passes
	}{
		{"the lamp", lampContract, plain, ""},
		{"proposes, not a wizard", `{"proposes": true}`, plain, "proposes"},
		{"proposes, wizard", `{"proposes": true}`, wizard, ""},
		{"wildcard move, not a wizard", `{"moves": [{"object": "*", "to": ["*"]}]}`, plain, "wildcard"},
		{"wildcard move, wizard", `{"moves": [{"object": "*", "to": ["*"]}]}`, wizard, ""},
		{"wildcard message, not a wizard", `{"messages": ["*"]}`, plain, "wildcard"},
		{"property wildcard, not a wizard", `{"writes": [{"prop": "dobj.*", "type": "any"}]}`, plain, "wildcard"},
		{"property wildcard, wizard", `{"writes": [{"prop": "dobj.*", "type": "string"}]}`, wizard, ""},
		{"double wildcard, wizard", `{"runs_as": "player", "writes": [{"prop": "*.*", "type": "any"}]}`, wizard, ""},
		{"writes quota", `{"writes": [{"prop": "caller.quota", "type": "number"}]}`, wizard, "kept by the server"},
		{"writes location", `{"writes": [{"prop": "this.location", "type": "object"}]}`, wizard, "kept by the server"},
		{"writes name", `{"writes": [{"prop": "this.name", "type": "string"}]}`, plain, ""},
		{"writes flags", `{"writes": [{"prop": "this.flags", "type": "list"}]}`, plain, ""},
		{"placeholder in a contract", `{"moves": [{"object": "#new1", "to": ["caller"]}]}`, plain, "placeholder"},
		{"created with steps", `{"messages": ["created.owner"]}`, plain, "created takes no steps"},
		{"dobj in a hook", `{"messages": ["dobj"]}`, hook, "hook"},
		{"event in a command", `{"messages": ["event.object"]}`, plain, "event"},
		{"event in a hook", `{"messages": ["event.object"]}`, hook, ""},
		{"too long", `{"messages": ["this.a.b.c.d.e.f.g.h.i"]}`, plain, "at most 8"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := mustContract(t, c.contract).Check(c.ctx)
			switch {
			case c.errHas == "" && err != nil:
				t.Fatalf("Check = %v", err)
			case c.errHas != "" && (err == nil || !strings.Contains(err.Error(), c.errHas)):
				t.Fatalf("Check = %v, want an error containing %q", err, c.errHas)
			}
		})
	}
}
