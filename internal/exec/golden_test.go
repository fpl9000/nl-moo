// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package exec_test

// Golden-file tests for prompt.go and the snapshot builder (plan M9): the
// exact bytes for a fixed world are compared with files in testdata/. Run
// "go test ./internal/exec -update" to rewrite them after a deliberate
// change, and read the diff: a change to the prompt's stable prefix costs
// money on every call (§15.3), and a change to the template's text is a new
// template version (prompt.go).

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpl9000/nl-moo/internal/contract"
	"github.com/fpl9000/nl-moo/internal/engine"
	"github.com/fpl9000/nl-moo/internal/exec"
	"github.com/fpl9000/nl-moo/internal/testkit"
	"github.com/fpl9000/nl-moo/internal/world"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

// golden compares got with testdata/name, or rewrites the file with -update.
func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		must(t, os.WriteFile(path, got, 0o644))
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to write it)", err)
	}
	// A Windows checkout may turn the file's line ends into CR LF; what
	// the code builds never holds a CR, so compare with LF line ends.
	want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
	if !bytes.Equal(got, want) {
		gl, wl := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
		for i := 0; i < len(gl) || i < len(wl); i++ {
			var g, w string
			if i < len(gl) {
				g = gl[i]
			}
			if i < len(wl) {
				w = wl[i]
			}
			if g != w {
				t.Fatalf("%s differs at line %d:\n got: %q\nwant: %q\n(run with -update if the change is deliberate)", path, i+1, g, w)
			}
		}
	}
}

// TestPromptGolden pins the lamp's whole prompt, and its key, byte for byte.
func TestPromptGolden(t *testing.T) {
	f := newFx(t, nil)
	f.interp.Then(testkit.Reply{Text: f.genieDoc()})
	f.rub()
	p := f.interp.Calls()[0].Prompt
	if p.Template != exec.TemplateNL1 || !p.System[0].CacheBreak || !p.User[0].CacheBreak || p.User[1].CacheBreak {
		t.Errorf("template %q, breaks %v %v %v", p.Template, p.System[0].CacheBreak, p.User[0].CacheBreak, p.User[1].CacheBreak)
	}
	golden(t, "prompt-lamp.golden", []byte(p.Text()+"\nkey(normal): "+p.Key(world.CareNormal)+"\n"))
}

// capsWorld is a room holding 25 things, each holding 5 more, plus a thing
// with a description longer than 4,000 characters and a property its
// reader may not read.
func capsWorld(t *testing.T) (*world.World, world.ObjID, world.ObjID) {
	f := newFx(t, nil)
	w := f.world().Fork()
	thing, _ := w.Object(f.lamp)
	room, err := w.Create(3, f.fran, "cluttered attic", world.FlagRoom)
	must(t, err)
	for i := 1; i <= 25; i++ {
		id, err := w.Create(thing.Parent, f.fran, fmt.Sprintf("crate %d", i), 0)
		must(t, err)
		must(t, w.Move(id, room))
		must(t, w.SetProp(id, "description", world.JSONValue(fmt.Sprintf(`"Crate number %d."`, i))))
		for j := 1; j <= 5; j++ {
			in, err := w.Create(thing.Parent, f.fran, fmt.Sprintf("widget %d.%d", i, j), 0)
			must(t, err)
			must(t, w.Move(in, id))
		}
	}
	scroll, err := w.Create(thing.Parent, f.fran, "long scroll", 0)
	must(t, err)
	must(t, w.Move(scroll, room))
	must(t, w.SetProp(scroll, "description", world.JSONValue(`"`+strings.Repeat("abcdefghij", 631)+`"`)))
	must(t, w.DefineProp(scroll, "secret", world.Property{Value: world.JSONValue(`"hidden"`), Owner: f.michelle}))
	return w, room, scroll
}

// TestSnapshotCapsGolden covers each cap of §7.8 and every kind of
// unresolvable selector.
func TestSnapshotCapsGolden(t *testing.T) {
	w, room, scroll := capsWorld(t)
	fran, _ := w.Object(20)
	snap, err := exec.BuildSnapshot(exec.SnapshotInput{
		World: w, Principal: fran.ID,
		Bindings: contract.Bindings{This: scroll, Caller: fran.ID, Dobj: scroll, Iobj: world.Nothing},
		Player:   fran.ID,
		Reads: []string{
			fmt.Sprintf("%v.contents", room),                        // a bare list: 20 of 26
			fmt.Sprintf("%v.contents[*:50].name", room),             // an explicit cap: all 26
			fmt.Sprintf("%v.contents[*].description", room),         // the default cap: 20
			fmt.Sprintf("%v.contents[*:30].contents[*].name", room), // 100 values in all
			"this.description",                                      // cut at 4,000 characters
			"this.secret",                                           // not readable
			"this.nosuch",                                           // no such property
			"iobj.name",                                             // through #-1
			"#9999.name",                                            // no such object
			"this.name.first",                                       // a step into a string
			"$thing.name",                                           // a $name, shown in names
		},
	})
	must(t, err)
	var out bytes.Buffer
	must(t, json.Indent(&out, snap, "", "  "))
	out.WriteByte('\n')
	golden(t, "snapshot-caps.golden", out.Bytes())
	s := out.String()
	for _, want := range []string{"...and 6 more objects", "...[2,310 more characters]", `"unresolved": "not readable"`,
		`"unresolved": "no such property"`, `"unresolved": "#-1"`, `"unresolved": "no such object"`,
		`"unresolved": "cannot read .first of a string"`, "a read selector shows at most 100 values", `"$thing": "#5"`} {
		if !strings.Contains(s, want) {
			t.Errorf("the snapshot lacks %q", want)
		}
	}
}

// TestSnapshotObjectCap: a snapshot describes at most 200 objects, and
// stops expanding lists past that (§7.8).
func TestSnapshotObjectCap(t *testing.T) {
	f := newFx(t, nil)
	w := f.world().Fork()
	lamp, _ := w.Object(f.lamp)
	var reads []string
	for b := 1; b <= 3; b++ {
		box, err := w.Create(lamp.Parent, f.fran, fmt.Sprintf("box %d", b), 0)
		must(t, err)
		for i := 1; i <= 90; i++ {
			id, err := w.Create(lamp.Parent, f.fran, fmt.Sprintf("pebble %d.%d", b, i), 0)
			must(t, err)
			must(t, w.Move(id, box))
		}
		reads = append(reads, fmt.Sprintf("%v.contents[*:100]", box))
	}
	snap, err := exec.BuildSnapshot(exec.SnapshotInput{
		World: w, Principal: f.fran,
		Bindings: contract.Bindings{This: f.lamp, Caller: f.fran, Dobj: world.Nothing, Iobj: world.Nothing},
		Reads:    reads,
	})
	must(t, err)
	var doc struct {
		Objects map[string]any `json:"objects"`
	}
	must(t, json.Unmarshal(snap, &doc))
	if len(doc.Objects) != exec.MaxSnapshotObjects {
		t.Errorf("%d objects", len(doc.Objects))
	}
	if !strings.Contains(string(snap), "a snapshot describes at most 200 objects") {
		t.Error("no marker for the full snapshot")
	}
}

// TestSnapshotRecordsReads: every intermediate value of a path is a read,
// and so are the contract's object selectors (§7.8).
func TestSnapshotRecordsReads(t *testing.T) {
	f := newFx(t, nil)
	snap := f.eng.Snapshot()
	rs := snap.NewReadSet()
	_, err := exec.BuildSnapshot(exec.SnapshotInput{World: snap.World, Principal: f.fran,
		Bindings: contract.Bindings{This: f.lamp, Caller: f.fran, Dobj: f.lamp, Iobj: world.Nothing},
		Contract: mustContract(t, `{"moves": [{"object": "this", "to": ["caller.location"]}]}`),
		Reads:    []string{"caller.location.description"}, Recorder: rs})
	must(t, err)
	keys := map[engine.StampKey]bool{}
	for _, k := range rs.Keys() {
		keys[k] = true
	}
	for _, want := range []engine.StampKey{{Obj: f.fran, Name: "location"}, {Obj: f.start, Name: "description"}, {Obj: f.lamp, Name: "name"}} {
		if !keys[want] {
			t.Errorf("the read set lacks %v; it has %v", want, rs.Keys())
		}
	}
}

func mustContract(t *testing.T, s string) *contract.EffectContract {
	c, err := contract.ParseContract([]byte(s))
	must(t, err)
	return c
}

// TestRebuildPrompt edits the lamp after a run and checks that the run's
// prompt can still be rebuilt byte for byte from its executions row (§5,
// "Rebuilding a past prompt").
func TestRebuildPrompt(t *testing.T) {
	f := newFx(t, nil)
	f.interp.Then(testkit.Reply{Text: f.genieDoc()})
	res := f.rub()
	sent := f.interp.Calls()[0].Prompt
	_, err := f.eng.Do(context.Background(), func(w *world.World) (engine.Change, error) {
		m, _, err := w.LookupMethod(f.lamp, "rub")
		if err != nil {
			return engine.Change{}, err
		}
		m.Body = "When rubbed, the lamp hums."
		return engine.Change{SavedBy: f.fran}, w.SetMethod(f.lamp, m)
	})
	must(t, err)

	ctx := context.Background()
	row := f.row(res.Runs[0].ID)
	m, err := f.st.MethodVersion(ctx, row.MethodObj, row.MethodName, row.MethodVer)
	must(t, err)
	snapshot, err := exec.LoadSnapshot(ctx, f.st, row.SnapshotRef)
	must(t, err)
	var in exec.Inputs
	must(t, json.Unmarshal(row.Inputs, &in))
	rebuilt, err := exec.BuildPrompt(row.PromptTmpl, exec.MethodForPrompt(row.MethodObj, m), snapshot, in)
	must(t, err)
	if rebuilt.Text() != sent.Text() || rebuilt.Key(m.Care) != sent.Key(world.CareNormal) {
		t.Errorf("the rebuilt prompt differs:\n%s\n---- sent ----\n%s", rebuilt.Text(), sent.Text())
	}
	if cur, _, _ := f.world().LookupMethod(f.lamp, "rub"); cur.Version != row.MethodVer+1 {
		t.Errorf("the edit made version %d", cur.Version)
	}
}
