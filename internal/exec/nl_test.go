// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package exec_test

// The tests of M9: the brass lamp of design §7.1, run end to end through
// the orchestrator with a scripted interpreter, down every verdict path the
// plan lists.

import (
	"context"
	"encoding/json"
	_ "errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fpl9000/nl-moo/internal/bootstrap"
	"github.com/fpl9000/nl-moo/internal/contract"
	"github.com/fpl9000/nl-moo/internal/engine"
	"github.com/fpl9000/nl-moo/internal/exec"
	_ "github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/session"
	"github.com/fpl9000/nl-moo/internal/store"
	"github.com/fpl9000/nl-moo/internal/testkit"
	"github.com/fpl9000/nl-moo/internal/world"
)

// lampBody is the body of §7.1, with the genie's number filled in.
const lampBody = "When someone rubs the lamp: if `this.genie_present` is true, narrate the genie (%v) billowing out of the spout in purple smoke, set `this.genie_present` to false, set `this.description` to \"A brass lamp, its surface now cold and tarnished.\", and move %v into the rubber's location. If `this.genie_present` is false, tell the rubber the lamp merely feels cold, and mention faint scratches near the spout if they examine closely. Never produce the genie twice."

// lampContract is the contract of §7.1.
const lampContract = `{
  "writes":   [ { "object": "this", "prop": "genie_present", "type": "boolean" },
                { "object": "this", "prop": "description",   "type": "string" } ],
  "moves":    [ { "object": "%v", "to": ["caller.location"] } ],
  "messages": [ "caller", "caller.location" ],
  "calls":    [],
  "random":   false
}`

// fx is a world with the lamp: Fran holds it in the first room, where
// Michelle stands too, and the genie waits nowhere.
type fx struct {
	t                  *testing.T
	eng                *engine.Engine
	st                 store.Store
	interp             *testkit.Scripted
	o                  *exec.Orchestrator
	fran, michelle     world.ObjID
	lamp, genie, start world.ObjID
	garden             world.ObjID

	mu     sync.Mutex
	events []world.Event
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// newFx builds the fixture. edit, if set, changes the world before the
// engine starts.
func newFx(t *testing.T, edit func(f *fx, w *world.World)) *fx {
	t.Helper()
	w, err := bootstrap.Build("plain$x", contract.DefaultQuota)
	must(t, err)
	demo, err := bootstrap.AddDemo(w)
	must(t, err)
	f := &fx{t: t, start: bootstrap.PlayerStart, garden: demo.Garden}
	f.fran, err = session.NewPlayer(w, "Fran", "plain$x", 20)
	must(t, err)
	f.michelle, err = session.NewPlayer(w, "Michelle", "plain$x", 20)
	must(t, err)
	must(t, w.SetFlags(f.michelle, world.FlagPlayer)) // keep the flags as they are
	thing, err := bootstrap.SystemName(w, "thing")
	must(t, err)
	f.genie, err = w.Create(thing, f.fran, "genie", 0)
	must(t, err)
	must(t, w.SetProp(f.genie, "proper", world.JSONValue("false")))
	f.lamp, err = w.Create(thing, f.fran, "brass lamp", 0)
	must(t, err)
	must(t, w.SetAliases(f.lamp, []string{"lamp"}))
	must(t, w.Move(f.lamp, f.fran))
	must(t, w.SetProp(f.lamp, "description", world.JSONValue(`"A gleaming brass lamp."`)))
	must(t, w.DefineProp(f.lamp, "genie_present", world.Property{Value: world.JSONValue("true"), Owner: f.fran, Perms: world.PropRead}))
	must(t, w.SetMethod(f.lamp, world.Method{
		Name: "rub", Signature: "this none none", Owner: f.fran, Perms: world.MethodExec | world.MethodRead,
		Body:     fmt.Sprintf(lampBody, f.genie, f.genie),
		Contract: world.JSONValue(fmt.Sprintf(lampContract, f.genie)),
		Care:     world.CareNormal,
		Reads:    []string{"this.genie_present", "this.description", "caller.name", "caller.location"},
		Budget:   4,
	}))
	if edit != nil {
		edit(f, w)
	}
	st, err := store.OpenMemory(context.Background())
	must(t, err)
	t.Cleanup(func() { st.Close() })
	tx := w.Delta(nil)
	tx.SavedBy = bootstrap.FirstPlayer
	tx.Time = time.Unix(0, 0)
	must(t, st.Commit(context.Background(), &tx))
	f.st = st
	n := 0
	f.eng, err = engine.Start(w, engine.Config{Store: st, CheckInvariants: true,
		Clock: func() time.Time { return time.Unix(1000, 0).UTC() },
		Rand:  func() float64 { return 0.25 },
		NewID: func() string { n++; return fmt.Sprintf("id-%03d", n) },
		Publish: func(evs []world.Event, _ *world.World) {
			f.mu.Lock()
			f.events = append(f.events, evs...)
			f.mu.Unlock()
		}})
	must(t, err)
	t.Cleanup(f.eng.Close)
	f.interp = testkit.NewScripted()
	f.o = &exec.Orchestrator{Engine: f.eng, Interp: f.interp, Store: st}
	return f
}

// rub runs "rub lamp" as Fran typed it.
func (f *fx) rub() *exec.Result {
	f.t.Helper()
	return f.run(f.lamp, "rub", f.fran)
}

func (f *fx) run(this world.ObjID, method string, caller world.ObjID) *exec.Result {
	f.t.Helper()
	args := map[string]json.RawMessage{"verb": json.RawMessage(`"rub"`), "argstr": json.RawMessage(`"lamp"`),
		"dobjstr": json.RawMessage(`"lamp"`), "prepstr": json.RawMessage(`""`), "iobjstr": json.RawMessage(`""`)}
	res, err := f.o.Run(context.Background(), exec.Request{This: this, Method: method, Caller: caller,
		Dobj: this, Iobj: world.Nothing, Args: args, Typed: true, Actor: caller})
	must(f.t, err)
	return res
}

func (f *fx) world() *world.World { return f.eng.Snapshot().World }

// prop reads a property's JSON from the current world.
func (f *fx) prop(id world.ObjID, name string) string {
	p, _, err := f.world().LookupProp(id, name)
	must(f.t, err)
	return string(p.Value)
}

// heard returns the text of every message event a player received or
// heard in their room, in order.
func (f *fx) heard(p world.ObjID) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := f.world()
	o, _ := w.Object(p)
	var out []string
	for _, e := range f.events {
		var pl struct {
			Text     string   `json:"text"`
			Exclude  []string `json:"exclude"`
			Personal []string `json:"personal"`
		}
		_ = json.Unmarshal(e.Payload, &pl)
		if pl.Text == "" {
			continue
		}
		switch {
		case e.Recipient == p:
			out = append(out, e.Kind+": "+pl.Text)
		case e.Recipient == world.Nothing && e.Room != world.Nothing && e.Room == o.Location:
			skip := false
			for _, x := range append(pl.Exclude, pl.Personal...) {
				if x == p.String() {
					skip = true
				}
			}
			if !skip {
				out = append(out, e.Kind+": "+pl.Text)
			}
		}
	}
	return out
}

// execs reads back the rows of an invocation's NL runs.
func (f *fx) row(id string) store.Execution {
	f.t.Helper()
	r, err := f.st.Execution(context.Background(), id)
	must(f.t, err)
	return r
}

// genieDoc is the answer that summons the genie.
func (f *fx) genieDoc() string {
	return fmt.Sprintf(`{
  "effects": [
    {"op": "set_prop", "obj": "this", "prop": "genie_present", "value": false},
    {"op": "set_prop", "obj": "this", "prop": "description", "value": "A brass lamp, its surface now cold and tarnished."},
    {"op": "move", "obj": "%v", "to": "caller.location"}
  ],
  "messages": [
    {"scope": "caller", "text": "The metal grows warm under your palm. Purple smoke pours from the spout..."},
    {"scope": "caller.location", "text": "Purple smoke erupts from Fran's lamp, coalescing into a towering genie!", "exclude": ["caller"]}
  ],
  "result": "ok",
  "reason": null
}`, f.genie)
}

// TestLampCommits is the done-when of M9 at the orchestrator's level: the
// genie appears, both players read their lines, and an executions row
// records the run.
func TestLampCommits(t *testing.T) {
	f := newFx(t, nil)
	f.interp.Then(testkit.Reply{Text: f.genieDoc(), Model: "claude-sonnet-5-6", Usage: exec.Usage{InputTokens: 900, OutputTokens: 200}})
	res := f.rub()
	if res.Outcome != exec.Committed {
		t.Fatalf("outcome %v (%s)", res.Outcome, res.Detail)
	}
	if got := f.prop(f.lamp, "genie_present"); got != "false" {
		t.Errorf("genie_present = %s", got)
	}
	if g, _ := f.world().Object(f.genie); g.Location != f.start {
		t.Errorf("the genie is in %v, not %v", g.Location, f.start)
	}
	fran := strings.Join(f.heard(f.fran), "\n")
	if !strings.Contains(fran, "The metal grows warm") || strings.Contains(fran, "erupts") {
		t.Errorf("Fran heard:\n%s", fran)
	}
	mich := strings.Join(f.heard(f.michelle), "\n")
	if !strings.Contains(mich, "Purple smoke erupts from Fran's lamp") || strings.Contains(mich, "metal grows warm") {
		t.Errorf("Michelle heard:\n%s", mich)
	}
	if len(res.Runs) != 1 {
		t.Fatalf("%d runs", len(res.Runs))
	}
	row := f.row(res.Runs[0].ID)
	if row.Verdict != "committed" || row.Model != "claude-sonnet-5-6" || row.SnapshotRef == "" || row.PromptTmpl != exec.TemplateNL1 {
		t.Errorf("row %+v", row)
	}
	if row.InTokens == nil || *row.InTokens != 900 {
		t.Errorf("in_tokens %v", row.InTokens)
	}
	if !strings.Contains(row.Effects, `"to":"#14"`) {
		t.Errorf("effects %s", row.Effects)
	}
	// The room's accept ran for the genie's move and was logged under the
	// NL execution.
	calls := f.interp.Calls()
	if len(calls) != 1 || calls[0].Tier != world.CareNormal || calls[0].Priority != exec.PriorityInteractive {
		t.Errorf("calls %+v", calls)
	}
}
