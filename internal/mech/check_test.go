// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package mech_test

// Tests of the save-time checks (§4.5, "Save-time checks"; §4.4 on RunsAs).

import (
	"fmt"
	"strings"
	"testing"

	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/world"
)

// check runs CheckMethod on a method of the lamp, owned by owner.
func (f *fx) check(owner world.PlayerID, name, sig, contract, rule string, perms world.MethodPerms) (*mech.Report, error) {
	return mech.CheckMethod(f.w, f.lamp, world.Method{Name: name, Signature: sig, Owner: owner, Perms: perms,
		Contract: world.JSONValue(contract), Rule: world.JSONValue(rule)})
}

func TestCheckRejects(t *testing.T) {
	f := newFx(t)
	ok := `{"v": 1, "cases": [], "else": {"result": "ok"}}`
	cases := []struct {
		name, owner, sig, contract, rule string
		perms                            world.MethodPerms
		want                             string
	}{
		{"unknown field", "fran", "this none none", `{}`, `{"v": 1, "cases": [], "Else": {"result": "ok"}}`, 0, `unknown field "Else"`},
		{"version", "fran", "this none none", `{}`, `{"v": 2, "cases": []}`, 0, "format version must be 1"},
		{"bad expression", "fran", "this none none", `{}`, `{"v": 1, "cases": [{"when": "this.lit ==", "result": "ok"}]}`, 0, "ends where a value is expected"},
		{"chained comparison", "fran", "this none none", `{}`, `{"v": 1, "cases": [{"when": "1 < 2 < 3", "result": "ok"}]}`, 0, "comparisons do not chain"},
		{"unknown function", "fran", "this none none", `{}`, `{"v": 1, "cases": [{"when": "frob(1)", "result": "ok"}]}`, 0, "unknown function frob()"},
		{"arity", "fran", "this none none", `{}`, `{"v": 1, "cases": [{"when": "valid()", "result": "ok"}]}`, 0, "valid() takes 1 arguments"},
		{"text function in a guard", "fran", "this none none", `{}`, `{"v": 1, "cases": [{"when": "the(this) == 'x'", "result": "ok"}]}`, 0, "text function the() may be used only"},
		{"five readers", "fran", "this none none", `{"messages": ["caller"]}`,
			`{"v": 1, "cases": [], "else": {"result": "ok", "messages": [{"scope": "caller", "text": "{you(this)} {you(caller)} {you(dobj)} {you(iobj)} {you(this.owner)}"}]}}`, 0, "names 5 objects"},
		{"move outside the contract", "fran", "this none none", `{"moves": [{"object": "this", "to": ["caller"]}]}`,
			`{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "move", "obj": "this", "to": "caller.location"}]}}`, 0, "no move of this to caller.location"},
		{"write outside the contract", "fran", "this none none", `{"writes": [{"object": "this", "prop": "lit", "type": "boolean"}]}`,
			`{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "set_prop", "obj": "this", "prop": "lit", "value": 3}]}}`, 0, "want type boolean"},
		{"scope outside the contract", "fran", "this none none", `{"messages": ["caller"]}`,
			`{"v": 1, "cases": [], "else": {"result": "ok", "messages": [{"scope": "caller.location", "text": "Hi."}]}}`, 0, "do not include caller.location"},
		{"prop_expr without dobj.*", "wiz", "any none none", `{"writes": [{"object": "dobj", "prop": "lit", "type": "any"}]}`,
			`{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "set_prop", "obj": "dobj", "prop_expr": "args.p", "value": 1}]}}`, 0, "allows no write to dobj.*"},
		{"refusal with effects", "fran", "this none none", `{"moves": [{"object": "this", "to": ["caller"]}]}`,
			`{"v": 1, "cases": [], "else": {"result": "refuse", "effects": [{"op": "move", "obj": "this", "to": "caller"}]}}`, 0, "a refusal has no effects"},
		{"missing return", "fran", "this none this", `{"returns": {"type": "number"}}`, ok, 0, "every ok outcome must have a return"},
		{"result outside then", "fran", "this none none", `{}`, `{"v": 1, "cases": [{"when": "result.status == 'ok'", "result": "ok"}]}`, 0, "result is bound only"},
		{"draws without random", "fran", "this none none", `{}`, `{"v": 1, "draws": 1, "cases": [], "else": {"result": "ok"}}`, 0, "must set random"},
		{"runs_as on a non-wizard's method", "fran", "this none none", `{"runs_as": "player"}`, ok, 0, "only a wizard-owned method"},
		{"runs_as with x set", "wiz", "this none none", `{"runs_as": "player"}`, ok, world.MethodExec, "keeps its x bit clear"},
		{"runs_as on a hook", "wiz", "system:on_enter", `{"runs_as": "player"}`, ok, 0, "system: signature cannot set"},
		{"accept with effects", "wiz", "system:accept", `{"moves": [{"object": "this", "to": ["caller"]}]}`,
			`{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "move", "obj": "this", "to": "caller"}]}}`, 0, "accept has no effects"},
		{"accept speaking to the room", "wiz", "system:accept", `{"messages": ["caller.location"]}`,
			`{"v": 1, "cases": [], "else": {"result": "ok", "messages": [{"scope": "caller.location", "text": "Hm."}]}}`, 0, "go only to caller"},
		{"create with an owner", "fran", "this none none", `{"creates": [{"parent": "$thing", "max": 1}]}`,
			`{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "create", "ref": "#new1", "parent": "$thing", "name": "x", "owner": "caller"}]}}`, 0, "only a wizard-owned method may give"},
		{"call to accept", "fran", "this none none", fmt.Sprintf(`{"calls": [{"object": "#%d", "method": "accept"}]}`, 6),
			`{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "call", "obj": "#6", "method": "accept"}]}}`, 0, "no call may reach one"},
		{"a cycle", "fran", "this none none", `{"calls": [{"object": "this", "method": "spin"}]}`,
			`{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "call", "obj": "this", "method": "spin"}]}}`, 0, "closes a cycle"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			owner := f.fran
			if c.owner == "wiz" {
				owner = f.wiz
			}
			_, err := f.check(owner, "spin", c.sig, c.contract, c.rule, c.perms)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %v, want one containing %q", err, c.want)
			}
		})
	}
}

// TestCheckFallbackReachingNL: a fallback rule whose calls reach an NL
// method is rejected (§4.5, "Calls"); a mechanical method reaching one is
// only warned about.
func TestCheckFallbackReachingNL(t *testing.T) {
	f := newFx(t)
	must(t, f.w.SetMethod(f.lamp, world.Method{Name: "wish", Signature: "this none this", Owner: f.fran, Body: "Grant a wish."}))
	contract := `{"calls": [{"object": "this", "method": "wish"}]}`
	rule := `{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "call", "obj": "this", "method": "wish"}]}}`
	_, err := mech.CheckMethod(f.w, f.lamp, world.Method{Name: "rub", Signature: "this none none", Owner: f.fran,
		Body: "Rub it.", Contract: world.JSONValue(contract), Rule: world.JSONValue(rule)})
	if err == nil || !strings.Contains(err.Error(), "a fallback rule may not reach a natural-language method") {
		t.Errorf("error %v", err)
	}
	rep, err := f.check(f.fran, "rub", "this none none", contract, rule, 0)
	must(t, err)
	if len(rep.Warnings) != 1 || !strings.Contains(rep.Warnings[0], "reach the natural-language method") {
		t.Errorf("warnings %q", rep.Warnings)
	}
}

// TestCheckWarnings: each of §4.5's four save-time warnings, and the
// warnings on calls of §4.4.
func TestCheckWarnings(t *testing.T) {
	f := newFx(t)
	bell := f.create(t, 5, f.michelle, "bell", 0, f.room)
	f.method(t, bell, f.michelle, "ring", "this none this", 0, `{}`, `{"v": 1, "cases": [], "else": {"result": "ok"}}`)
	cases := []struct {
		name, contract, rule string
		perms                world.MethodPerms
		want                 string
	}{
		{"refuse branch without may_refuse", fmt.Sprintf(`{"calls": [{"object": "#%d", "method": "ring"}]}`, bell),
			fmt.Sprintf(`{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "call", "obj": "#%d", "method": "ring",
			  "then": [{"when": "result.status == 'refuse'"}]}]}}`, bell), 0, "is not marked may_refuse"},
		{"fall-through", `{}`, `{"v": 1, "cases": [{"when": "this.lit", "result": "ok"}]}`, 0, "fall through to the default refusal"},
		{"typo", `{}`, `{"v": 1, "cases": [{"when": "this.lti", "result": "ok"}], "else": {"result": "ok"}}`, 0, `is this.lti a typo?`},
		{"silent move", `{"moves": [{"object": "this", "to": ["caller"]}], "messages": ["caller"]}`,
			`{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "move", "obj": "this", "to": "caller"}],
			  "messages": [{"scope": "caller", "text": "Got it."}]}}`, 0, "tells no one but the caller"},
		{"x on a command", `{}`, `{"v": 1, "cases": [], "else": {"result": "ok"}}`, world.MethodExec, "x bit set and a command signature"},
		{"a call the owner cannot make", fmt.Sprintf(`{"calls": [{"object": "#%d", "method": "ring"}]}`, bell),
			fmt.Sprintf(`{"v": 1, "cases": [], "else": {"result": "ok", "effects": [{"op": "call", "obj": "#%d", "method": "ring"}]}}`, bell), 0, "x bit of " + r(bell) + ":ring is clear"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rep, err := f.check(f.fran, "rub", "this none none", c.contract, c.rule, c.perms)
			must(t, err)
			found := false
			for _, w := range rep.Warnings {
				found = found || strings.Contains(w, c.want)
			}
			if !found {
				t.Errorf("warnings %q, want one containing %q", rep.Warnings, c.want)
			}
		})
	}
}

// TestComputedReads: a mechanical method's Reads are computed from its rule
// at save time (§4.5, "How the other Method fields apply").
func TestComputedReads(t *testing.T) {
	f := newFx(t)
	m, _, err := f.w.LookupMethod(5, "take")
	must(t, err)
	if got := strings.Join(m.Reads, " "); got != "caller.contents caller.location this.location this.takeable" {
		t.Errorf("take's Reads are %q", got)
	}
	m, _, err = f.w.LookupMethod(4, "go")
	must(t, err)
	if got := strings.Join(m.Reads, " "); got != "caller.location this.destination this.oarrive_msg this.oleave_msg" {
		t.Errorf("go's Reads are %q", got)
	}
}
