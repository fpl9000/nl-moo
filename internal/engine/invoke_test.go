// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package engine

// Tests of Engine.Invoke (M5): the shipped mechanical commands run on the
// writer goroutine against the bootstrap world, commit with their events,
// and log every execution; a failure fizzles with a diagnostic.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/store"
	"github.com/fpl9000/nl-moo/internal/world"
)

// m5 is the world of these tests: the bootstrap world with Fran and
// Michelle in the first room, a brass lamp and an oak chest on the floor,
// and an exit north to a hall, with its way back.
type m5 struct {
	*fixture
	chest, hall, north, south world.ObjID
	ids                       int
}

func newM5(t *testing.T) *m5 {
	t.Helper()
	m := &m5{fixture: &fixture{}}
	m.fixture.mem = store.NewMemory()
	m.fixture.st = m.fixture.mem
	w := m.buildWorld(t)
	var err error
	// The lamp lies in the first room rather than in Fran's hands.
	must(t, w.Move(m.lamp, m.garden))
	m.chest, err = w.Create(6, m.michelle, "oak chest", 0)
	must(t, err)
	must(t, w.Move(m.chest, m.garden))
	m.hall, err = w.Create(3, 2, "Hall", world.FlagRoom)
	must(t, err)
	exit := func(name, alias string, from, to world.ObjID, leave, arrive string) world.ObjID {
		id, err := w.Create(4, 2, name, world.FlagExit)
		must(t, err)
		must(t, w.SetAliases(id, []string{alias}))
		must(t, w.Move(id, from))
		must(t, w.SetProp(id, "destination", world.JSONValue(fmt.Sprintf("%q", to.String()))))
		must(t, w.SetProp(id, "oleave_msg", world.JSONValue(fmt.Sprintf("%q", leave))))
		must(t, w.SetProp(id, "oarrive_msg", world.JSONValue(fmt.Sprintf("%q", arrive))))
		return id
	}
	m.north = exit("north", "n", m.garden, m.hall, "leaves north", "arrives from the south")
	m.south = exit("south", "s", m.hall, m.garden, "leaves south", "arrives from the north")

	tx := w.Delta(nil)
	tx.SavedBy = 2
	tx.Time = clock()()
	must(t, m.st.Commit(context.Background(), &tx))
	loaded, err := m.st.LoadWorld(context.Background())
	must(t, err)
	e, err := Start(loaded, Config{
		Store: m.st, Clock: clock(), CheckInvariants: true,
		Publish: func(ev []world.Event, _ *world.World) { m.events = append(m.events, ev) },
		Rand:    func() float64 { return 0.5 },
		NewID:   func() string { m.ids++; return fmt.Sprintf("x%03d", m.ids) },
	})
	must(t, err)
	t.Cleanup(e.Close)
	m.e = e
	return m
}

// cmd is a typed command: verb on this, with an optional direct object and
// preposition.
type cmd struct {
	this world.ObjID
	verb string
	dobj world.ObjID
	prep string
	iobj world.ObjID
}

// run invokes c as typed by player and returns the result.
func (m *m5) run(t *testing.T, player world.ObjID, c cmd) *InvokeResult {
	t.Helper()
	req := InvokeRequest{This: c.this, Method: c.verb, Caller: player, Dobj: world.Nothing, Iobj: world.Nothing,
		Typed: true, Actor: player}
	if c.dobj != 0 {
		req.Dobj = c.dobj
	}
	if c.iobj != 0 {
		req.Iobj = c.iobj
	}
	if c.prep != "" {
		req.Prep = &c.prep
	}
	res, err := m.e.Invoke(context.Background(), req)
	must(t, err)
	return res
}

// texts renders a commit's message events as "audience: text" lines, so a
// test can say who reads what.
func texts(t *testing.T, tx *world.CommittedTx) []string {
	t.Helper()
	var out []string
	if tx == nil {
		return nil
	}
	for _, ev := range tx.Events {
		switch ev.Kind {
		case EventMessage, EventSaid, EventEmoted, EventDiagnostic:
		default:
			continue
		}
		var p struct {
			Text    string   `json:"text"`
			Exclude []string `json:"exclude"`
		}
		must(t, json.Unmarshal(ev.Payload, &p))
		who := "room " + ev.Room.String()
		if ev.Recipient != world.Nothing {
			who = ev.Recipient.String()
		}
		if len(p.Exclude) > 0 {
			who += " less " + strings.Join(p.Exclude, ",")
		}
		out = append(out, fmt.Sprintf("%s %s: %s", ev.Kind, who, p.Text))
	}
	return out
}

func expectTexts(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("messages:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func (m *m5) location(t *testing.T, id world.ObjID) world.ObjID {
	t.Helper()
	o, ok := m.e.Snapshot().World.Object(id)
	if !ok {
		t.Fatalf("%v is gone", id)
	}
	return o.Location
}

// TestTakePutCloseWalk is M5's "done when": Fran takes the lamp, puts it in
// the chest, closes the chest and walks north, against the engine directly,
// with correct state and events, every execution logged, and the store
// holding exactly the published world.
func TestTakePutCloseWalk(t *testing.T) {
	m := newM5(t)
	fran, michelle, room := m.fran, m.michelle, m.garden
	r := func(id world.ObjID) string { return id.String() }

	res := m.run(t, fran, cmd{this: m.lamp, verb: "take"})
	if res.Status != mech.Done || m.location(t, m.lamp) != fran {
		t.Fatalf("take: %v, the lamp is in %v", res.Status, m.location(t, m.lamp))
	}
	expectTexts(t, texts(t, res.Tx),
		"message room "+r(room)+": Fran takes the brass lamp.",
		"message "+r(fran)+": You take the brass lamp.")
	if ev := res.Tx.Events[0]; ev.Kind != EventMoved || ev.Room != fran {
		t.Errorf("take's first event is %s in %v, want moved in Fran", ev.Kind, ev.Room)
	}

	res = m.run(t, fran, cmd{this: m.chest, verb: "open"})
	expectTexts(t, texts(t, res.Tx),
		"message room "+r(room)+": Fran opens the oak chest.",
		"message "+r(fran)+": You open the oak chest.",
		"message "+r(fran)+": Inside you see nothing.")

	res = m.run(t, fran, cmd{this: m.chest, verb: "put", dobj: m.lamp, prep: "in"})
	if res.Status != mech.Done || m.location(t, m.lamp) != m.chest {
		t.Fatalf("put: %v, the lamp is in %v", res.Status, m.location(t, m.lamp))
	}
	expectTexts(t, texts(t, res.Tx),
		"message room "+r(room)+": Fran puts the brass lamp in the oak chest.",
		"message "+r(fran)+": You put the brass lamp in the oak chest.")

	res = m.run(t, fran, cmd{this: m.chest, verb: "close"})
	if propValue(t, m.e.Snapshot().World, m.chest, "open") != "false" {
		t.Fatal("close: the chest is still open")
	}
	expectTexts(t, texts(t, res.Tx),
		"message room "+r(room)+": Fran closes the oak chest.",
		"message "+r(fran)+": You close the oak chest.")

	res = m.run(t, fran, cmd{this: m.north, verb: "go", dobj: m.north})
	if res.Status != mech.Done || m.location(t, fran) != m.hall {
		t.Fatalf("go: %v, Fran is in %v", res.Status, m.location(t, fran))
	}
	expectTexts(t, texts(t, res.Tx),
		"message room "+r(room)+" less "+r(fran)+": Fran leaves north.",
		"message room "+r(m.hall)+" less "+r(fran)+": Fran arrives from the south.")

	// Michelle, who stayed, sees the lamp nowhere and the chest closed.
	res = m.run(t, michelle, cmd{this: room, verb: "look"})
	expectTexts(t, texts(t, res.Tx),
		"message "+r(michelle)+": first room",
		"message "+r(michelle)+": You see Wizard and an oak chest here.")

	// Every execution was logged, as committed and mechanical (§5).
	for i := 1; i <= m.ids; i++ {
		id := fmt.Sprintf("x%03d", i)
		rec, err := m.st.Execution(context.Background(), id)
		if err != nil {
			continue // an invocation ID, not an execution
		}
		if rec.Model != ModelMechanical || rec.Verdict != mech.VerdictCommitted {
			t.Errorf("execution %s of %s: model %s verdict %s", id, rec.MethodName, rec.Model, rec.Verdict)
		}
	}
	m.checkStore(t)
}

// TestFizzleAndDiagnostic: a method that fails fizzles (§7.5): the typing
// player reads the object's fizzle_msg, which a child may override, the
// owner of the object whose method failed gets a diagnostic naming the
// failure (§7.4), nothing else changes, and the failed execution is logged.
func TestFizzleAndDiagnostic(t *testing.T) {
	m := newM5(t)
	r := func(id world.ObjID) string { return id.String() }
	m.do(t, func(w *world.World) (Change, error) {
		return Change{}, w.SetProp(m.north, "destination", world.JSONValue("null"))
	})

	res := m.run(t, m.fran, cmd{this: m.north, verb: "go", dobj: m.north})
	if res.Status != mech.Failed || m.location(t, m.fran) != m.garden {
		t.Fatalf("go: %v, Fran is in %v", res.Status, m.location(t, m.fran))
	}
	got := texts(t, res.Tx)
	if len(got) != 2 || got[0] != "message "+r(m.fran)+": Nothing seems to happen." ||
		!strings.HasPrefix(got[1], "diagnostic "+r(2)+": ") || !strings.Contains(got[1], "this.destination is null, not an object") {
		t.Errorf("events:\n  %s", strings.Join(got, "\n  "))
	}
	if len(res.ExecutionIDs) != 1 {
		t.Fatalf("%d executions logged, want 1", len(res.ExecutionIDs))
	}
	rec, err := m.st.Execution(context.Background(), res.ExecutionIDs[0])
	must(t, err)
	if rec.Model != ModelMechanical || rec.Verdict != mech.VerdictEval {
		t.Errorf("the failed execution was logged with model %s verdict %s", rec.Model, rec.Verdict)
	}

	// The exit overrides the fizzle message it inherits from #1.
	m.do(t, func(w *world.World) (Change, error) {
		return Change{}, w.SetProp(m.north, "fizzle_msg", world.JSONValue(`"{the(this)} sputters oddly."`))
	})
	res = m.run(t, m.fran, cmd{this: m.north, verb: "go", dobj: m.north})
	if got := texts(t, res.Tx); len(got) != 2 || got[0] != "message "+r(m.fran)+": The north sputters oddly." {
		t.Errorf("events:\n  %s", strings.Join(got, "\n  "))
	}
	m.checkStore(t)
}
