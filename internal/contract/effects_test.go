// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package contract

import (
	"errors"
	"strings"
	"testing"
)

// TestParseEffectsDoc covers step 1 of §7.4.
func TestParseEffectsDoc(t *testing.T) {
	d := mustDoc(t, lampDoc)
	if len(d.Effects) != 3 || len(d.Messages) != 2 || d.Result != ResultOK || d.Reason != nil || d.Value != nil {
		t.Fatalf("parsed %+v", d)
	}
	if e := d.Effects[0]; e.Op != OpSetProp || e.Obj != "#1023" || e.Prop != "genie_present" || string(e.Value) != "false" {
		t.Errorf("effects[0] = %+v", e)
	}
	if m := d.Messages[1]; m.Scope != "caller.location" || len(m.Exclude) != 1 || m.Kind != "" {
		t.Errorf("messages[1] = %+v", m)
	}

	good := []string{
		`{"result": "refuse", "reason": "It's locked.", "messages": [{"scope": "caller", "text": "It's locked."}]}`,
		`{"result": "ok", "effects": [{"op": "set_prop", "obj": "this", "prop": "note", "value": null}]}`,
		`{"result": "ok", "value": {"paid": false, "short": 3}}`,
		`{"result": "ok", "effects": [
		   {"op": "create", "ref": "#new1", "parent": "$thing", "name": "silver coin"},
		   {"op": "create", "ref": "#new2", "parent": "#new1", "name": "copper coin", "owner": "caller"},
		   {"op": "move", "obj": "#new2", "to": "caller"},
		   {"op": "call", "obj": "#2078", "method": "debit", "args": {"amount": 5, "coin": "#new1"}}],
		  "messages": [{"scope": "#new1", "text": "Clink."}]}`,
		`{"result": "ok", "messages": [{"scope": "caller.location", "kind": "say", "words": "Hello there.",
		   "text": "Fran says, \"Hello there.\"", "personal": {"#88": "You say, \"Hello there.\""}}]}`,
		`{"result": "ok", "messages": [{"scope": "caller.location", "kind": "emote", "words": "", "text": "Fran waves."}]}`,
	}
	for i, g := range good {
		if _, err := ParseEffectsDoc([]byte(g)); err != nil {
			t.Errorf("good[%d]: %v", i, err)
		}
	}

	bad := []struct{ name, json, errHas string }{
		{"not JSON", `{"result": "ok"`, "single valid JSON"},
		{"two documents", `{"result": "ok"} {"result": "ok"}`, "single valid JSON"},
		{"duplicate key", `{"result": "ok", "result": "refuse"}`, "twice"},
		{"nested duplicate key", `{"result": "ok", "value": {"a": 1, "a": 2}}`, "twice"},
		{"unknown field", `{"result": "ok", "commentary": "hi"}`, `unknown field "commentary"`},
		{"wrong case", `{"Result": "ok"}`, `unknown field "Result"`},
		{"no result", `{"effects": []}`, `"result"`},
		{"bad result", `{"result": "maybe"}`, "result"},
		{"reason not a string", `{"result": "refuse", "reason": 3}`, "reason"},
		{"refusal with effects", `{"result": "refuse", "effects": [{"op": "move", "obj": "this", "to": "caller"}]}`, "no effects"},
		{"refusal with a value", `{"result": "refuse", "value": 1}`, "no value"},
		{"effects not a list", `{"result": "ok", "effects": {}}`, "list"},
		{"effect not an object", `{"result": "ok", "effects": [1]}`, "JSON object"},
		{"effect without op", `{"result": "ok", "effects": [{"obj": "this"}]}`, `"op"`},
		{"unknown op", `{"result": "ok", "effects": [{"op": "teleport"}]}`, "unknown op"},
		{"propose", `{"result": "ok", "effects": [{"op": "propose"}]}`, "M14"},
		{"op in the wrong case", `{"result": "ok", "effects": [{"op": "set_prop", "OBJ": "this", "prop": "x", "value": 1}]}`, "OBJ"},
		{"set_prop with to", `{"result": "ok", "effects": [{"op": "set_prop", "obj": "this", "prop": "x", "value": 1, "to": "caller"}]}`, `unknown field "to"`},
		{"set_prop without value", `{"result": "ok", "effects": [{"op": "set_prop", "obj": "this", "prop": "x"}]}`, `"value"`},
		{"set_prop with a bad name", `{"result": "ok", "effects": [{"op": "set_prop", "obj": "this", "prop": "x.y", "value": 1}]}`, "property name"},
		{"set_prop with a wildcard name", `{"result": "ok", "effects": [{"op": "set_prop", "obj": "this", "prop": "*", "value": 1}]}`, "property name"},
		{"set_prop with rule fields", `{"result": "ok", "effects": [{"op": "set_prop", "obj": "this", "prop": "x", "expr": "1"}]}`, `unknown field "expr"`},
		{"move without to", `{"result": "ok", "effects": [{"op": "move", "obj": "this"}]}`, `"to"`},
		{"move with then", `{"result": "ok", "effects": [{"op": "move", "obj": "this", "to": "caller", "then": []}]}`, `unknown field "then"`},
		{"wildcard in an effect", `{"result": "ok", "effects": [{"op": "move", "obj": "*", "to": "caller"}]}`, "only in a contract"},
		{"created in an effect", `{"result": "ok", "effects": [{"op": "move", "obj": "created", "to": "caller"}]}`, "only in a contract"},
		{"bad selector", `{"result": "ok", "effects": [{"op": "move", "obj": "the lamp", "to": "caller"}]}`, "unknown root"},
		{"create without name", `{"result": "ok", "effects": [{"op": "create", "ref": "#new1", "parent": "$thing"}]}`, `"name"`},
		{"create with a blank name", `{"result": "ok", "effects": [{"op": "create", "ref": "#new1", "parent": "$thing", "name": "  "}]}`, "name"},
		{"create with a long name", `{"result": "ok", "effects": [{"op": "create", "ref": "#new1", "parent": "$thing", "name": "` + strings.Repeat("x", 101) + `"}]}`, "name"},
		{"create with a bad ref", `{"result": "ok", "effects": [{"op": "create", "ref": "#5", "parent": "$thing", "name": "x"}]}`, "placeholder"},
		{"create twice", `{"result": "ok", "effects": [
		   {"op": "create", "ref": "#new1", "parent": "$thing", "name": "x"},
		   {"op": "create", "ref": "#new1", "parent": "$thing", "name": "y"}]}`, "twice"},
		{"placeholder before its create", `{"result": "ok", "effects": [
		   {"op": "move", "obj": "#new1", "to": "caller"},
		   {"op": "create", "ref": "#new1", "parent": "$thing", "name": "x"}]}`, "before the create"},
		{"placeholder never created", `{"result": "ok", "messages": [{"scope": "#new1", "text": "x"}]}`, "not defined"},
		{"call with bad args", `{"result": "ok", "effects": [{"op": "call", "obj": "this", "method": "m", "args": [1]}]}`, "named arguments"},
		{"call with a bad arg name", `{"result": "ok", "effects": [{"op": "call", "obj": "this", "method": "m", "args": {"a b": 1}}]}`, "argument name"},
		{"message without scope", `{"result": "ok", "messages": [{"text": "hi"}]}`, `"scope"`},
		{"message without text", `{"result": "ok", "messages": [{"scope": "caller"}]}`, `"text"`},
		{"personal key", `{"result": "ok", "messages": [{"scope": "caller", "text": "a", "personal": {"Fran": "b"}}]}`, "object number"},
		{"personal value", `{"result": "ok", "messages": [{"scope": "caller", "text": "a", "personal": {"#88": 1}}]}`, "not a string"},
		{"kind without words", `{"result": "ok", "messages": [{"scope": "caller.location", "text": "a", "kind": "say"}]}`, "must carry words"},
		{"words without kind", `{"result": "ok", "messages": [{"scope": "caller.location", "text": "a", "words": "hi"}]}`, "belongs only to speech"},
		{"other kind", `{"result": "ok", "messages": [{"scope": "caller.location", "text": "a", "kind": "shout", "words": "hi"}]}`, "shout"},
		{"empty kind", `{"result": "ok", "messages": [{"scope": "caller.location", "text": "a", "kind": "", "words": "hi"}]}`, "kind"},
		{"words not a string", `{"result": "ok", "messages": [{"scope": "caller.location", "text": "a", "kind": "say", "words": 3}]}`, "string"},
	}
	for _, b := range bad {
		t.Run(b.name, func(t *testing.T) {
			_, err := ParseEffectsDoc([]byte(b.json))
			if err == nil || !strings.Contains(err.Error(), b.errHas) {
				t.Fatalf("err = %v, want one containing %q", err, b.errHas)
			}
			if !errors.Is(err, errParse) {
				t.Errorf("%v is not a parse error", err)
			}
		})
	}
}

// TestCheckSpeech covers the speech rule shared with M5's MessageTmpl.
func TestCheckSpeech(t *testing.T) {
	cases := []struct {
		kind              string
		hasKind, hasWords bool
		ok                bool
	}{
		{"", false, false, true},
		{"say", true, true, true},
		{"emote", true, true, true},
		{"say", true, false, false},
		{"", false, true, false},
		{"whisper", true, true, false},
		{"", true, true, false},
	}
	for _, c := range cases {
		if err := CheckSpeech(c.kind, c.hasKind, c.hasWords); (err == nil) != c.ok {
			t.Errorf("CheckSpeech(%+v) = %v", c, err)
		}
	}
}

// TestExtractJSON covers finding the document in interpreter output.
func TestExtractJSON(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{`{"result":"ok"}`, `{"result":"ok"}`, true},
		{"  \n{\"result\":\"ok\"}\n", `{"result":"ok"}`, true},
		{"Here you go:\n```json\n{\"result\":\"ok\"}\n```\nEnjoy.", `{"result":"ok"}`, true},
		{"```\n{\"result\":\"ok\"}\n```", `{"result":"ok"}`, true},
		{"```json\n{}\n```\n```json\n{}\n```", "", false},
		{"I cannot do that.", "", false},
	}
	for _, c := range cases {
		got, err := ExtractJSON([]byte(c.in))
		if (err == nil) != c.ok || (c.ok && string(got) != c.want) {
			t.Errorf("ExtractJSON(%q) = %q, %v", c.in, got, err)
		}
	}
}
