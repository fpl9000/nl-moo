// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package exec

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fpl9000/nl-moo/internal/store"
	"github.com/fpl9000/nl-moo/internal/world"
)

// stores returns the two stores every test runs against: the in-memory
// fake and an in-memory SQLite database, so the rows written are the rows
// the real table holds.
func stores(t *testing.T) map[string]store.Store {
	t.Helper()
	sq, err := store.OpenMemory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sq.Close() })
	return map[string]store.Store{"memory": store.NewMemory(), "sqlite": sq}
}

func TestCanonicalJSON(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`{"b":1,"a":2}`, `{"a":2,"b":1}`},
		{" { \"z\" : [ 3 , {\"y\":1,\"x\":2} ] } ", `{"z":[3,{"x":2,"y":1}]}`},
		// Numbers are kept exactly as written, even ones a float64 would
		// change.
		{`[1.0, 12345678901234567890, -0, 1e3]`, `[1.0,12345678901234567890,-0,1e3]`},
		// No HTML escaping, and unicode is kept as UTF-8.
		{`{"s":"<a & b> \u00e9"}`, `{"s":"<a & b> é"}`},
		{`"plain"`, `"plain"`},
	} {
		got, err := CanonicalJSON([]byte(c.in))
		if err != nil || string(got) != c.want {
			t.Errorf("CanonicalJSON(%s) = %s, %v; want %s", c.in, got, err, c.want)
		}
	}
	for _, bad := range []string{`{"a":1,"a":2}`, `{"a":1} {}`, `{`, ``} {
		if _, err := CanonicalJSON([]byte(bad)); err == nil {
			t.Errorf("CanonicalJSON(%q) accepted", bad)
		}
	}
	// Key order and spacing do not change the hash; a value does.
	a, _ := CanonicalJSON([]byte(`{"x":1,"y":[1,2]}`))
	b, _ := CanonicalJSON([]byte("{\n  \"y\": [1, 2],\n  \"x\": 1\n}"))
	c, _ := CanonicalJSON([]byte(`{"x":2,"y":[1,2]}`))
	if SnapshotHash(a) != SnapshotHash(b) || SnapshotHash(a) == SnapshotHash(c) {
		t.Error("hash does not follow canonical form")
	}
	if len(SnapshotHash(a)) != 64 {
		t.Errorf("hash %q is not 64 hex digits", SnapshotHash(a))
	}
}

func TestCompressRoundTrip(t *testing.T) {
	body := []byte(strings.Repeat(`{"name":"brass lamp","description":"A dented lamp."}`, 50))
	packed := CompressSnapshot(body)
	if len(packed) >= len(body) {
		t.Errorf("compressed %d bytes to %d", len(body), len(packed))
	}
	back, err := DecompressSnapshot(packed)
	if err != nil || string(back) != string(body) {
		t.Fatalf("round trip: %v", err)
	}
	if _, err := DecompressSnapshot([]byte("not zstd")); err == nil {
		t.Error("decompressed garbage")
	}
}

// nlRun is a complete NLRun for the logging tests.
func nlRun() NLRun {
	caller := world.ObjID(88)
	r := NLRun{
		ID: "11111111-1111-4111-8111-111111111111", Invocation: "22222222-2222-4222-8222-222222222222",
		Time:     time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC),
		Method:   MethodRef{Obj: 17, Name: "rub", Version: 3},
		Template: "executor-1",
		Snapshot: json.RawMessage(`{"this":{"id":"#17","name":"brass lamp"},"caller":{"id":"#88","name":"Fran"}}`),
		Inputs: Inputs{This: 17, Player: &caller, Caller: 88, Dobj: 17, Iobj: world.Nothing, Prep: "",
			Args: map[string]any{"for": "a wish"}, ActingAs: &caller, Draws: []float64{0.7134},
			Methods: []MethodRef{{Obj: 17, Name: "rub", Version: 3}, {Obj: 5, Name: "glow", Version: 1}}},
		Effects: `[{"op":"set_prop","obj":"#17","prop":"lit","value":true}]`,
		Verdict: "committed",
	}
	r.FromCompletion(Completion{Text: `{"result":"ok"}`, Model: "claude-sonnet-5-6", StopReason: "end_turn",
		Usage:   Usage{InputTokens: 100, CacheReadTokens: 2000, CacheWriteTokens: 50, OutputTokens: 80},
		Latency: 2345 * time.Millisecond})
	return r
}

func TestLogNL(t *testing.T) {
	ctx := context.Background()
	for name, st := range stores(t) {
		t.Run(name, func(t *testing.T) {
			r := nlRun()
			rec, err := LogNL(ctx, st, r)
			if err != nil {
				t.Fatal(err)
			}
			got, err := st.Execution(ctx, r.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Model != "claude-sonnet-5-6" || got.PromptTmpl != "executor-1" || got.Verdict != "committed" ||
				got.MethodObj != 17 || got.MethodName != "rub" || got.MethodVer != 3 ||
				got.RawOutput != `{"result":"ok"}` || got.SnapshotRef != rec.SnapshotRef {
				t.Errorf("row %+v", got)
			}
			// in_tokens counts every prompt token, cached or not.
			if got.InTokens == nil || *got.InTokens != 2150 || got.OutTokens == nil || *got.OutTokens != 80 ||
				got.LatencyMS == nil || *got.LatencyMS != 2345 {
				t.Errorf("tokens/latency %v %v %v", got.InTokens, got.OutTokens, got.LatencyMS)
			}
			// The inputs hold the bindings, arguments, draws and method
			// versions, under the mechanical rows' keys.
			var in map[string]any
			if err := json.Unmarshal(got.Inputs, &in); err != nil {
				t.Fatal(err)
			}
			if in["this"] != 17.0 || in["player"] != 88.0 || in["acting_as"] != 88.0 || in["iobj"] != -1.0 ||
				in["args"].(map[string]any)["for"] != "a wish" || in["draws"].([]any)[0] != 0.7134 {
				t.Errorf("inputs %s", got.Inputs)
			}
			methods := in["methods"].([]any)
			if len(methods) != 2 || methods[1].(map[string]any)["name"] != "glow" {
				t.Errorf("methods %v", methods)
			}

			// The snapshot is stored once, canonical, compressed, and reads
			// back under the row's hash.
			body, err := LoadSnapshot(ctx, st, got.SnapshotRef)
			if err != nil {
				t.Fatal(err)
			}
			want, _ := CanonicalJSON(r.Snapshot)
			if string(body) != string(want) {
				t.Errorf("snapshot %s, want %s", body, want)
			}
			raw, _ := st.Snapshot(ctx, got.SnapshotRef)
			if string(raw) == string(want) {
				t.Error("the stored snapshot is not compressed")
			}

			// A second execution that saw the same state, written in another
			// key order, shares the snapshot.
			r2 := nlRun()
			r2.ID = "33333333-3333-4333-8333-333333333333"
			r2.Snapshot = json.RawMessage(`{"caller":{"name":"Fran","id":"#88"},"this":{"name":"brass lamp","id":"#17"}}`)
			rec2, err := LogNL(ctx, st, r2)
			if err != nil || rec2.SnapshotRef != rec.SnapshotRef {
				t.Errorf("second row: %v, %s vs %s", err, rec2.SnapshotRef, rec.SnapshotRef)
			}
		})
	}
}

// A run with no answer (a timeout, say) leaves the token columns NULL and
// records the error as its raw output.
func TestLogNLWithoutCompletion(t *testing.T) {
	ctx := context.Background()
	st := store.NewMemory()
	r := nlRun()
	r.Usage, r.Latency = nil, nil
	r.Model, r.RawOutput, r.Effects, r.Verdict = "claude-sonnet-5-6", "context deadline exceeded", "", "fizzled"
	r.Inputs.Args, r.Inputs.Methods = nil, nil
	if _, err := LogNL(ctx, st, r); err != nil {
		t.Fatal(err)
	}
	got, _ := st.Execution(ctx, r.ID)
	if got.InTokens != nil || got.OutTokens != nil || got.LatencyMS != nil || got.Effects != "[]" {
		t.Errorf("row %+v", got)
	}
	if !strings.Contains(string(got.Inputs), `"args":{}`) || !strings.Contains(string(got.Inputs), `"methods":[]`) {
		t.Errorf("inputs %s", got.Inputs)
	}
}

func TestLogNLRefusesIncompleteRows(t *testing.T) {
	ctx := context.Background()
	for _, spoil := range []func(*NLRun){
		func(r *NLRun) { r.ID = "" },
		func(r *NLRun) { r.Method.Name = "" },
		func(r *NLRun) { r.Model = "" },
		func(r *NLRun) { r.Template = "" },
		func(r *NLRun) { r.Verdict = "" },
		func(r *NLRun) { r.Snapshot = nil },
		func(r *NLRun) { r.Snapshot = json.RawMessage(`{"a":1,"a":2}`) },
	} {
		st := store.NewMemory()
		r := nlRun()
		spoil(&r)
		if _, err := LogNL(ctx, st, r); err == nil {
			t.Errorf("logged %+v", r)
		}
		if _, err := st.Execution(ctx, nlRun().ID); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("a refused run left a row: %v", err)
		}
	}
}

// A snapshot row whose body no longer matches its hash is reported.
func TestLoadSnapshotChecksTheHash(t *testing.T) {
	ctx := context.Background()
	st := store.NewMemory()
	hash := SnapshotHash([]byte(`{"a":1}`))
	if err := st.PutSnapshot(ctx, hash, CompressSnapshot([]byte(`{"a":2}`))); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSnapshot(ctx, st, hash); err == nil {
		t.Error("a damaged snapshot loaded")
	}
}

func TestPromptKeyAndValidate(t *testing.T) {
	p := SealedPrompt{
		Template: "t1",
		System:   []Block{{Text: "You interpret devices.", CacheBreak: true}},
		User:     []Block{{Text: "rub the lamp"}},
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	k := p.Key(world.CareNormal)
	if len(k) != 64 {
		t.Fatalf("key %q", k)
	}
	// The template name, the cache marks and an explicit default cap do
	// not change the key...
	same := p
	same.Template, same.System = "t2", []Block{{Text: "You interpret devices."}}
	same.MaxTokens = DefaultMaxTokens
	if same.Key(world.CareNormal) != k {
		t.Error("key changed with the template, cache marks or default cap")
	}
	// ...but the tier, any text, the part a block is in, and the cap do.
	moved := SealedPrompt{User: []Block{{Text: "You interpret devices."}, {Text: "rub the lamp"}}}
	capped := p
	capped.MaxTokens = 100
	for name, other := range map[string]string{
		"tier":  p.Key(world.CareHigh),
		"text":  SealedPrompt{System: p.System, User: []Block{{Text: "rub the lamp!"}}}.Key(world.CareNormal),
		"moved": moved.Key(world.CareNormal),
		"cap":   capped.Key(world.CareNormal),
	} {
		if other == k {
			t.Errorf("key did not change with the %s", name)
		}
	}
	// Splitting text between blocks differently changes the key too, since
	// the blocks are sent as they are.
	split := SealedPrompt{System: p.System, User: []Block{{Text: "rub the "}, {Text: "lamp"}}}
	if split.Key(world.CareNormal) == k {
		t.Error("key ignores block boundaries")
	}

	for name, bad := range map[string]SealedPrompt{
		"no user text": {System: p.System},
		"empty block":  {User: []Block{{Text: ""}}},
		"negative cap": {User: p.User, MaxTokens: -1},
		"five breaks": {System: []Block{{Text: "a", CacheBreak: true}, {Text: "b", CacheBreak: true}, {Text: "c", CacheBreak: true}},
			User: []Block{{Text: "d", CacheBreak: true}, {Text: "e", CacheBreak: true}}},
	} {
		if bad.Validate() == nil {
			t.Errorf("%s: validated", name)
		}
	}
	if !strings.Contains(p.Text(), "[system]\nYou interpret devices.\n[user]\nrub the lamp\n") {
		t.Errorf("Text = %q", p.Text())
	}
}

func TestPriorityContext(t *testing.T) {
	ctx := context.Background()
	if PriorityFrom(ctx) != PriorityInteractive {
		t.Error("default priority")
	}
	if PriorityFrom(WithPriority(ctx, PriorityLint)) != PriorityLint {
		t.Error("priority lost")
	}
	if PriorityBackground.String() != "background" || Priority(9).String() != "priority(9)" {
		t.Error("names")
	}
}
