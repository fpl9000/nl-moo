// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/fpl9000/nl-moo/internal/contract"
	"github.com/fpl9000/nl-moo/internal/world"
)

// Tests of CommitEffects: steps 5 and 6 of §7.4.

// rubDoc lights the lamp, summons the genie into the caller's room and
// tells the caller and the room.
func (f *fixture) rubDoc() string {
	return fmt.Sprintf(`{"result": "ok", "effects": [
	    {"op": "set_prop", "obj": "this", "prop": "lit", "value": true},
	    {"op": "set_prop", "obj": "this", "prop": "secret", "value": "used"},
	    {"op": "move", "obj": "#%d", "to": "caller.location"}],
	  "messages": [
	    {"scope": "caller", "text": "You rub the lamp."},
	    {"scope": "caller.location", "text": "Fran rubs a lamp.", "exclude": ["caller"],
	     "personal": {"#%d": "Fran winks at you."}},
	    {"scope": "caller.location", "text": "Fran says, \"Hello.\"", "kind": "say", "words": "Hello."}]}`,
		f.genie, f.michelle)
}

// TestCommitEffectsFresh checks a document committed against an unchanged
// world, and the events it emits (§10).
func TestCommitEffectsFresh(t *testing.T) {
	f := newFixture(t)
	res := f.commitDoc(t, nil, f.rubDoc(), func(rs *ReadSet) {
		rs.Field(f.fran, FieldLocation)
		rs.Prop(f.lamp, "lit")
	})
	if res.Status != StatusCommitted || res.Revalidated() || len(res.Stale) != 0 {
		t.Fatalf("status %v, stale %v: %s", res.Status, res.Stale, res.Outcome.Detail)
	}
	w := f.e.Snapshot().World
	if propValue(t, w, f.lamp, "lit") != "true" {
		t.Error("the lamp is not lit")
	}
	if g, _ := w.Object(f.genie); g.Location != f.garden {
		t.Errorf("the genie is in %v", g.Location)
	}
	f.checkStore(t)

	type row struct {
		kind            string
		room, recipient world.ObjID
	}
	var got []row
	for _, e := range res.Tx.Events {
		got = append(got, row{e.Kind, e.Room, e.Recipient})
		if e.Actor != f.fran || e.Seq == 0 {
			t.Errorf("%s event: actor %v, seq %d", e.Kind, e.Actor, e.Seq)
		}
	}
	want := []row{
		{EventPropSet, f.fran, world.Nothing}, // lit is readable; secret is not, so it emits nothing
		{EventMoved, f.garden, world.Nothing},
		{EventMessage, world.Nothing, f.fran},
		{EventMessage, f.garden, world.Nothing},
		{EventMessage, world.Nothing, f.michelle}, // the personal text's own row
		{EventSaid, f.garden, world.Nothing},
	}
	if !slices.Equal(got, want) {
		t.Errorf("events\n got %v\nwant %v", got, want)
	}
	var moved, room, said map[string]any
	must(t, json.Unmarshal(res.Tx.Events[1].Payload, &moved))
	must(t, json.Unmarshal(res.Tx.Events[3].Payload, &room))
	must(t, json.Unmarshal(res.Tx.Events[5].Payload, &said))
	if moved["from"] != "#-1" || moved["to"] != f.garden.String() || moved["by"] != f.lamp.String() {
		t.Errorf("moved payload %v", moved)
	}
	if fmt.Sprint(room["exclude"]) != fmt.Sprintf("[%v]", f.fran) || fmt.Sprint(room["personal"]) != fmt.Sprintf("[%v]", f.michelle) {
		t.Errorf("room message payload %v", room)
	}
	if said["speaker"] != f.lamp.String() || said["words"] != "Hello." || said["kind"] != "say" {
		t.Errorf("said payload %v", said)
	}
}

// TestCommitEffectsRejectedAtSnapshot checks that a document the validator
// rejects against its snapshot never reaches the writer.
func TestCommitEffectsRejectedAtSnapshot(t *testing.T) {
	f := newFixture(t)
	before := f.e.Snapshot()
	res := f.commitDoc(t, nil, fmt.Sprintf(`{"result": "ok", "effects": [
	    {"op": "move", "obj": "#%d", "to": "#%d"}]}`, f.genie, f.cellar), nil)
	if res.Status != StatusRejected || res.Outcome.Verdict != contract.RejectedContract || f.e.Snapshot() != before {
		t.Errorf("status %v, verdict %v", res.Status, res.Outcome.Verdict)
	}
}

// TestCommitEffectsRefusal checks that a refusal, which changes nothing,
// still delivers its messages, as events.
func TestCommitEffectsRefusal(t *testing.T) {
	f := newFixture(t)
	res := f.commitDoc(t, nil, `{"result": "refuse", "reason": "It is stuck.",
	    "messages": [{"scope": "caller", "text": "The lamp will not budge."}]}`, nil)
	if res.Status != StatusCommitted || len(res.Tx.Objects) != 0 || len(res.Tx.Events) != 1 {
		t.Fatalf("status %v, tx %+v", res.Status, res.Tx)
	}
}

// TestRevalidateFirst checks §6's cheap path: a stale read of something the
// document does not act on is re-validated, and the document is committed
// unchanged, with the other transaction's change kept.
func TestRevalidateFirst(t *testing.T) {
	f := newFixture(t)
	snap := f.e.Snapshot()
	rs := snap.NewReadSet()
	rs.Prop(f.garden, "description")
	rs.Prop(f.lamp, "lit")
	f.do(t, func(w *world.World) (Change, error) {
		return Change{}, w.SetProp(f.garden, "description", world.JSONValue(`"A garden at dusk."`))
	})
	res, err := f.e.CommitEffects(context.Background(), EffectsRequest{
		Input: f.lampInput(t, `{"result": "ok", "effects": [{"op": "set_prop", "obj": "this", "prop": "lit", "value": true}]}`),
		Reads: rs, Actor: f.fran,
	})
	must(t, err)
	if res.Status != StatusCommitted || !res.Revalidated() || !slices.Equal(res.Stale, []StampKey{{f.garden, "description"}}) {
		t.Fatalf("status %v, stale %v: %s", res.Status, res.Stale, res.Reason)
	}
	w := f.e.Snapshot().World
	if propValue(t, w, f.lamp, "lit") != "true" || propValue(t, w, f.garden, "description") != `"A garden at dusk."` {
		t.Error("a change was lost")
	}
	f.checkStore(t)
}

// TestMaterialConflicts checks the cases §6 sends back for a second
// inference: the lamp the method read was taken, and the caller moved so
// that the document now means another room.
func TestMaterialConflicts(t *testing.T) {
	cases := []struct {
		name   string
		record func(f *fixture, rs *ReadSet)
		meddle func(f *fixture) TxFunc
		doc    func(f *fixture) string
		reason string
	}{
		{
			name:   "a read of the object the document acts on",
			record: func(f *fixture, rs *ReadSet) { rs.Field(f.lamp, FieldLocation) },
			meddle: func(f *fixture) TxFunc {
				return func(w *world.World) (Change, error) { return Change{}, w.Move(f.lamp, f.michelle) }
			},
			doc: func(f *fixture) string {
				return `{"result": "ok", "effects": [{"op": "set_prop", "obj": "this", "prop": "lit", "value": true}]}`
			},
			reason: "acts on",
		},
		{
			name:   "a document that now means another room",
			record: func(f *fixture, rs *ReadSet) {}, // the read set missed it: the safety net catches it
			meddle: func(f *fixture) TxFunc {
				return func(w *world.World) (Change, error) { return Change{}, w.Move(f.fran, f.cellar) }
			},
			doc: func(f *fixture) string {
				return fmt.Sprintf(`{"result": "ok", "effects": [{"op": "move", "obj": "#%d", "to": "caller.location"}]}`, f.genie)
			},
			reason: "different objects",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			snap := f.e.Snapshot()
			rs := snap.NewReadSet()
			c.record(f, rs)
			f.do(t, c.meddle(f))
			before := f.e.Snapshot()
			res, err := f.e.CommitEffects(context.Background(), EffectsRequest{Input: f.lampInput(t, c.doc(f)), Reads: rs, Actor: f.fran})
			must(t, err)
			if res.Status != StatusStale || !strings.Contains(res.Reason, c.reason) || f.e.Snapshot() != before {
				t.Errorf("status %v, reason %q", res.Status, res.Reason)
			}
		})
	}
}

// TestStaleAndFailing checks that a document which passed against its
// snapshot but fails against the current world is stale when its reads
// changed, and a plain rejection when they did not. Here the failure is the
// quota, which no stamp covers, used up meanwhile.
func TestStaleAndFailing(t *testing.T) {
	for _, recorded := range []bool{true, false} {
		f := newFixture(t)
		rs := f.e.Snapshot().NewReadSet()
		if recorded {
			rs.Prop(f.lamp, "lit")
		}
		f.do(t, func(w *world.World) (Change, error) {
			a, _ := w.Account(f.fran)
			a.Quota = w.OwnedCount(f.fran)
			if err := w.SetAccount(f.fran, a); err != nil {
				return Change{}, err
			}
			return Change{}, w.SetProp(f.lamp, "lit", world.JSONValue(`true`))
		})
		res, err := f.e.CommitEffects(context.Background(), EffectsRequest{
			Input: f.lampInput(t, `{"result": "ok", "effects": [{"op": "create", "ref": "#new1", "parent": "$thing", "name": "wish"}]}`),
			Reads: rs, Actor: f.fran,
		})
		must(t, err)
		want := StatusRejected
		if recorded {
			want = StatusStale
		}
		if res.Status != want {
			t.Errorf("recorded %v: status %v, want %v (%s %s)", recorded, res.Status, want, res.Reason, res.Outcome.Detail)
		}
	}
}

// TestQuotaRecountAtCommit checks §7.3's check 3 at commit: two documents
// that each create an object when one unit of quota is left were both
// valid against the same snapshot, but only one commits.
func TestQuotaRecountAtCommit(t *testing.T) {
	f := newFixture(t)
	f.do(t, func(w *world.World) (Change, error) {
		a, _ := w.Account(f.fran)
		a.Quota = w.OwnedCount(f.fran) + 1
		return Change{}, w.SetAccount(f.fran, a)
	})
	snap := f.e.Snapshot()
	doc := `{"result": "ok", "effects": [{"op": "create", "ref": "#new1", "parent": "$thing", "name": "wish"}]}`
	results := make([]*EffectsResult, 2)
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := f.e.CommitEffects(context.Background(), EffectsRequest{Input: f.lampInput(t, doc), Reads: snap.NewReadSet(), Actor: f.fran})
			if err != nil {
				t.Error(err)
				return
			}
			results[i] = res
		}()
	}
	wg.Wait()
	committed, rejected := 0, 0
	for _, r := range results {
		switch {
		case r == nil:
		case r.Status == StatusCommitted:
			committed++
			if id := r.Outcome.Created["#new1"]; !f.e.Snapshot().World.IsLive(id) {
				t.Errorf("the committed wish %v is not live", id)
			}
		case r.Status == StatusRejected && r.Outcome.Verdict == contract.RejectedPerms && strings.Contains(r.Outcome.Detail, "quota"):
			rejected++
		default:
			t.Errorf("status %v: %s", r.Status, r.Outcome.Detail)
		}
	}
	if committed != 1 || rejected != 1 {
		t.Errorf("%d committed, %d rejected", committed, rejected)
	}
	if n, q := f.e.Snapshot().World.OwnedCount(f.fran), mustQuota(t, f.e.Snapshot().World, f.fran); n != q {
		t.Errorf("Fran owns %d objects with a quota of %d", n, q)
	}
	f.checkStore(t)
}

func mustQuota(t *testing.T, w *world.World, p world.PlayerID) int {
	t.Helper()
	q, err := w.Quota(p)
	must(t, err)
	return q
}

// TestDefinitionRecheckAtCommit checks §4.2's rule at commit: a set_prop
// that adds a property is rejected when another transaction has meanwhile
// defined the name on a descendant of its object.
func TestDefinitionRecheckAtCommit(t *testing.T) {
	f := newFixture(t)
	var small world.ObjID
	f.do(t, func(w *world.World) (Change, error) {
		var err error
		small, err = w.Create(f.lamp, f.fran, "small lamp", 0)
		return Change{}, err
	})
	snap := f.e.Snapshot()
	f.do(t, func(w *world.World) (Change, error) {
		return Change{}, w.DefineProp(small, "glow", world.Property{Value: world.JSONValue(`1`), Owner: f.fran, Perms: world.PropRead})
	})
	in := f.lampInput(t, `{"result": "ok", "effects": [{"op": "set_prop", "obj": "this", "prop": "glow", "value": 2}]}`)
	in.Contract.Writes = append(in.Contract.Writes, contract.WriteRule{Object: mustSel(t, "this"), Prop: "glow", ValueRule: contract.ValueRule{Type: "number"}})
	res, err := f.e.CommitEffects(context.Background(), EffectsRequest{Input: in, Reads: snap.NewReadSet(), Actor: f.fran})
	must(t, err)
	if res.Status != StatusRejected || res.Outcome.Verdict != contract.RejectedInvariant || !strings.Contains(res.Outcome.Detail, "already defines glow") {
		t.Errorf("status %v, verdict %v: %s", res.Status, res.Outcome.Verdict, res.Outcome.Detail)
	}
}

func mustSel(t *testing.T, s string) *contract.Selector {
	t.Helper()
	sel, err := contract.Parse(s, contract.ObjectSel)
	must(t, err)
	return sel
}

// TestNameWriteCommits checks that a write to the built-in name is applied
// and committed: since M4 the validator applies it to its result world.
func TestNameWriteCommits(t *testing.T) {
	f := newFixture(t)
	res := f.commitDoc(t, nil, `{"result": "ok", "effects": [{"op": "set_prop", "obj": "this", "prop": "name", "value": "magic lamp"}]}`, nil)
	if res.Status != StatusCommitted {
		t.Fatalf("status %v: %s", res.Status, res.Outcome.Detail)
	}
	if o, _ := f.e.Snapshot().World.Object(f.lamp); o.Name != "magic lamp" {
		t.Errorf("name %q", o.Name)
	}
	if res.Snapshot.Stamp(StampKey{f.lamp, FieldName}) != res.Snapshot.Version {
		t.Error("the name's stamp did not move")
	}
	f.checkStore(t)
}
