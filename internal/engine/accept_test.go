// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package engine

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/world"
)

// TestEngineAccept: a transaction closure that asks a destination's accept
// for a move of the engine's own, such as the trip home (§4.3, "Refusing a
// move"; nl-moo issue 86), returns the runner in Change.Accept, and Do logs
// each run as a root execution of one invocation, sending the owner of a
// failed accept method its diagnostic.
func TestEngineAccept(t *testing.T) {
	m := newM5(t)
	idAt := func(n int) string { return fmt.Sprintf("x%03d", n) }
	// The hall refuses everyone, and the chest's accept fails, reading a
	// property that does not exist.
	m.do(t, func(w *world.World) (Change, error) {
		if err := w.SetMethod(m.hall, world.Method{Name: "accept", Signature: "system:accept", Owner: 2,
			Contract: world.JSONValue(`{"messages": ["caller"]}`),
			Rule:     world.JSONValue(`{"v": 1, "cases": [], "else": {"result": "refuse"}}`)}); err != nil {
			return Change{}, err
		}
		return Change{SavedBy: 2}, w.SetMethod(m.chest, world.Method{Name: "accept", Signature: "system:accept", Owner: m.michelle,
			Contract: world.JSONValue(`{"messages": ["caller"]}`),
			Rule:     world.JSONValue(`{"v": 1, "cases": [{"when": "this.nope", "result": "refuse"}], "else": {"result": "ok"}}`)})
	})
	before := m.ids
	var hall, chest, garden bool
	res := m.do(t, func(w *world.World) (Change, error) {
		acc := m.e.NewAcceptor(w)
		hall = acc.Admits(w, m.fran, m.hall)
		chest = acc.Admits(w, m.fran, m.chest)
		garden = acc.Admits(w, m.fran, m.garden)
		return Change{Accept: acc}, nil
	})
	if hall || chest || !garden {
		t.Fatalf("admitted: hall %v, chest %v, first room %v", hall, chest, garden)
	}
	// The failed accept's owner, Michelle, gets a diagnostic.
	got := texts(t, res.Tx)
	if len(got) != 1 || !strings.HasPrefix(got[0], "diagnostic "+m.michelle.String()+": accept on oak chest") {
		t.Errorf("events %q", got)
	}
	// One invocation ID, then three root executions: refused, failed,
	// committed.
	want := []string{mech.VerdictRefused, "", mech.VerdictCommitted}
	if m.ids-before != 1+len(want) {
		t.Fatalf("%d IDs drawn, want %d", m.ids-before, 1+len(want))
	}
	for i, v := range want {
		id := idAt(before + 2 + i)
		rec, err := m.st.Execution(context.Background(), id)
		if err != nil {
			t.Fatalf("execution %s: %v", id, err)
		}
		if rec.MethodName != "accept" || rec.Parent != "" || rec.Invocation != idAt(before+1) || (v != "" && rec.Verdict != v) {
			t.Errorf("execution %s: %+v", id, rec)
		}
		if v == "" && (rec.Verdict == mech.VerdictCommitted || rec.Verdict == mech.VerdictRefused) {
			t.Errorf("the failed accept was logged as %s", rec.Verdict)
		}
	}
	m.checkStore(t)
}
