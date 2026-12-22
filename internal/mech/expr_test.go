// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package mech_test

// Tests of the expression language and the message templates (§4.5,
// "The expression language", "Functions", "Templates"), run through a
// probe method whose one message to the caller is the template under test.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/world"
)

// probe saves a wizard-owned method "probe" on the lamp whose only outcome
// tells the caller tmpl, runs it as Fran, and returns the result.
func (f *fx) probe(t *testing.T, tmpl string) *mech.Result {
	t.Helper()
	text, _ := json.Marshal(tmpl)
	f.method(t, f.lamp, f.wiz, "probe", "this none none", 0, `{"messages": ["caller"]}`,
		`{"v": 1, "cases": [], "else": {"result": "ok", "messages": [{"scope": "caller", "text": `+string(text)+`}]}}`)
	return f.do(t, f.fran, cmd{this: f.lamp, verb: "probe"})
}

func TestExpressions(t *testing.T) {
	f := newFx(t)
	f.set(t, f.lamp, "tags", `["old", "brass"]`)
	f.set(t, f.lamp, "data", `"[1, 2]"`)
	cases := []struct{ tmpl, want string }{
		{"{1 + 2 - 4}", "-1"},
		{"{0.5 + 0.25}", "0.75"},
		{"{'ab' + \"cd\"}", "abcd"},
		{"{1 < 2 && !(2 <= 1)}", "true"},
		{"{false || 3 == 3}", "true"},
		{"{'old' in this.tags}", "true"},
		{"{#14 in list(#14, #2)}", "true"},
		{"{len(this.tags)}", "2"},
		{"{len('hello')}", "5"},
		{"{min(3, -2)} {max(3, -2)}", "-2 3"},
		{"{split('a,b,,c', ',')}", ""}, // a list of strings is an error; see below
		{"{at(split('a, b', ','), 1)}", " b"},
		{"{trim(at(split('a, b', ','), 1))}", "b"},
		{"{lower('BrAsS')}", "brass"},
		{"{is_json('[1')} {is_json('[]')}", "false true"},
		{"{at(parse_json(this.data), 1)}", "2"},
		{"{dict('k', 7) == parse_json('{\"k\": 7}')}", "true"},
		{"{len(list(1, 'x', null))}", "3"},
		{"{id(this)}", "#18"},
		{"{match('brass')}", "The brass lamp"},
		{"{valid(#999)} {valid(this)}", "false true"},
		{"{has(this, 'takeable')} {has(this, 'nope')}", "true false"},
		{"{has_flag(caller, 'player')} {has_flag(this, 'player')}", "true false"},
		{"{inside(this, #14)}", "true"},
		{"{null}", "Nothing"},
		{"{this.owner}", "Fran"},
		{"{this.location.name}", "first room"},
		{"{$room}", "The generic room"},
	}
	for _, c := range cases {
		t.Run(c.tmpl, func(t *testing.T) {
			res := f.probe(t, c.tmpl)
			if c.want == "" {
				expectFail(t, res, "rejected:eval", "")
				return
			}
			expect(t, res, mech.Done, r(f.fran)+": "+c.want)
		})
	}
}

// TestExpressionErrors: there is no truthiness, no mixed arithmetic, and a
// wrong value fails the run with a detail that names its kinds (§4.5,
// "Runtime errors").
func TestExpressionErrors(t *testing.T) {
	f := newFx(t)
	cases := []struct{ tmpl, detail string }{
		{"{1 && true}", "needs a boolean"},
		{"{!'yes'}", "needs a boolean"},
		{"{1 + 'a'}", "needs"},
		{"{'a' < 'b'}", "needs"},
		{"{1 in 'abc'}", "must be a list"},
		{"{at(list(1), 5)}", ""},
		{"{this.nothing_here}", "nothing_here"},
		{"{parse_json('[1')}", ""},
		{"{dict(1, 2)}", ""},
	}
	for _, c := range cases {
		t.Run(c.tmpl, func(t *testing.T) {
			expectFail(t, f.probe(t, c.tmpl), "rejected:eval", c.detail)
		})
	}
}

// TestTemplates covers the text functions, articles, verb agreement and
// capitalization.
func TestTemplates(t *testing.T) {
	f := newFx(t)
	apple := f.create(t, 5, f.fran, "apple", 0, f.room)
	coins := f.create(t, 5, f.fran, "coins", 0, f.room)
	f.set(t, coins, "plural", "true")
	excalibur := f.create(t, 5, f.fran, "Excalibur", 0, f.room)
	f.set(t, excalibur, "proper", "true")
	hour := f.create(t, 5, f.fran, "hourglass", 0, f.room)
	f.set(t, hour, "article", `"an"`)
	robot := f.create(t, 5, f.fran, "robot", 0, f.room)
	f.set(t, robot, "pronouns", `{"subj": "xe", "obj": "xem", "poss": "xyr", "possp": "xyrs", "refl": "xemself"}`)
	evil := f.create(t, 5, f.fran, "bad\x1b[31mname", 0, f.room)

	cases := []struct{ tmpl, want string }{
		{"{the(this)} glows.", "The brass lamp glows."},
		{"{a(#" + itoa(apple) + ")} and {a(this)}.", "An apple and a brass lamp."},
		{"{a(#" + itoa(coins) + ")} {conj(#" + itoa(coins) + ", 'are')} here.", "Some coins are here."},
		{"{the(#" + itoa(coins) + ")} {conj(#" + itoa(coins) + ", 'shine')}.", "The coins shine."},
		{"{the(this)} {conj(this, 'push')}, {conj(this, 'carry')}, {conj(this, 'have')}.", "The brass lamp pushes, carries, has."},
		{"{the(#" + itoa(excalibur) + ")} {conj(#" + itoa(excalibur) + ", 'gleam')}.", "Excalibur gleams."},
		{"{a(#" + itoa(hour) + ")} sits there.", "An hourglass sits there."},
		{"{subj(#" + itoa(robot) + ")} hums. {poss(#" + itoa(robot) + ")} light, {possp(#" + itoa(robot) + ")}. {refl(#" + itoa(robot) + ")}.", "Xe hums. Xyr light, xyrs. Xemself."},
		{"{subj(this)} {conj(this, 'are')} lit.", "It is lit."},
		{"{subj(caller)} {conj(caller, 'are')} here.", "They are here."},
		{"ok. {the(#" + itoa(excalibur) + ")}, and {this.name}! yes? no", "Ok. Excalibur, and brass lamp! Yes? No"},
		{"{{literal}} braces", "{Literal} braces"},
		{"{the(#" + itoa(evil) + ")}", "The bad[31mname"},
	}
	for _, c := range cases {
		t.Run(c.tmpl, func(t *testing.T) {
			expect(t, f.probe(t, c.tmpl), mech.Done, r(f.fran)+": "+c.want)
		})
	}
}

// TestNamesList: names() joins a list of objects in English.
func TestNamesList(t *testing.T) {
	f := newFx(t)
	expect(t, f.probe(t, "{names(list(this))}."), mech.Done, r(f.fran)+": A brass lamp.")
	expect(t, f.probe(t, "{names(list(this, #"+itoa(f.chest)+"))}."), mech.Done, r(f.fran)+": A brass lamp and an oak chest.")
	expect(t, f.probe(t, "{names(list())}."), mech.Done, r(f.fran)+": Nothing.")
}

// TestYou: a template using you() is rendered for each reader it names, and
// once for everyone else (§4.5, "Templates").
func TestYou(t *testing.T) {
	f := newFx(t)
	f.method(t, f.lamp, f.wiz, "probe", "this none none", 0, `{"messages": ["caller.location"]}`,
		`{"v": 1, "cases": [], "else": {"result": "ok", "messages": [{"scope": "caller.location",
		  "text": "{you(caller)} {conj(caller, 'rub')} {your(caller)} lamp and {conj(caller, 'are')} pleased with {yourself(caller)}."}]}}`)
	res := f.do(t, f.fran, cmd{this: f.lamp, verb: "probe"})
	expect(t, res, mech.Done,
		r(f.room)+": Fran rubs Fran's lamp and is pleased with themselves.",
		r(f.fran)+"> You rub your lamp and are pleased with yourself.")
}

// TestTemplateParse: placeholders that do not parse, text functions out of
// place, and too many readers are rejected when the template is parsed.
func TestTemplateParse(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{"{1 +}", "ends where a value is expected"},
		{"{unclosed", "not closed"},
		{"stray }", "}"},
		{"{the(this) + 'x'}", "text function the()"},
		{"{len(the(this))}", "text function the()"},
		{strings.Repeat("x", 1001), "1000"},
	} {
		if _, err := mech.ParseTemplate(c.src); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%.30q: error %v, want one containing %q", c.src, err, c.want)
		}
	}
	if _, err := mech.ParseTemplate("{you(this)} {you(caller)} {your(dobj)} {yourself(iobj)} {you(this)}"); err != nil {
		t.Errorf("four distinct readers: %v", err)
	}
}

// TestParseRule: the rule document is strict JSON with limits.
func TestParseRule(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{`{"v": 1, "cases": [], "cases": []}`, "appears twice"},
		{`{"v": 1, "cases": [{"when": "true", "result": "maybe"}]}`, "maybe"},
		{`{"v": 1, "cases": [], "extra": 1}`, `unknown field "extra"`},
		{`{"v": 1, "cases": []} trailing`, ""},
		{`{"v": 1, "cases": [` + strings.Repeat(`{"when": "true", "result": "ok"},`, 32) + `{"when": "true", "result": "ok"}]}`, "32"},
	} {
		if _, err := mech.ParseRule([]byte(c.src)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%.40s: error %v, want one containing %q", c.src, err, c.want)
		}
	}
}

func itoa(id world.ObjID) string { return strings.TrimPrefix(id.String(), "#") }
