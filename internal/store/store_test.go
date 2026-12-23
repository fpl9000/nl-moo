// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpl9000/nl-moo/internal/bootstrap"
	"github.com/fpl9000/nl-moo/internal/world"
)

// Every test in this file runs against both stores, the SQLite one (in
// SQLite's in-memory mode, so no files are left behind) and the in-memory
// fake, so the fake is held to the same behavior as the real thing.

// testStore is a store under test, with a way to make its next commit fail
// at a named stage.
type testStore struct {
	name string
	Store
	setFail func(func(stage string) error)
}

// stores returns a fresh instance of each store.
func stores(t *testing.T) []testStore {
	t.Helper()
	sq, err := OpenMemory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sq.Close() })
	mem := NewMemory()
	return []testStore{
		{"sqlite", sq, func(f func(string) error) { sq.fail = f }},
		{"memory", mem, func(f func(string) error) { mem.Fail = f }},
	}
}

// forEachStore runs f as a subtest once per store.
func forEachStore(t *testing.T, f func(t *testing.T, s testStore)) {
	for _, s := range stores(t) {
		t.Run(s.name, func(t *testing.T) { f(t, s) })
	}
}

// when is a fixed commit time, so tests compare times exactly.
var when = time.Date(2026, 12, 22, 9, 30, 0, 123456789, time.UTC)

// sample builds the bootstrap world and adds a player, a few objects and
// methods of every shape, a schema-checked property, and a recycled object,
// so that a round trip exercises every column of every world table.
func sample(t *testing.T) *world.World {
	t.Helper()
	w, err := bootstrap.Build("$argon2id$wizard", 20)
	must(t, err)
	fran, err := w.Create(7, world.Nothing, "Fran", world.FlagPlayer)
	must(t, err)
	must(t, w.InitPlayer(fran, bootstrap.PlayerStart, world.Account{PwHash: "$argon2id$fran", Quota: 7, LastSeen: "2026-12-21T20:00:00Z"}))
	lamp, err := w.Create(5, fran, "brass lamp", world.FlagFertile)
	must(t, err)
	must(t, w.Move(lamp, fran))
	must(t, w.DefineProp(lamp, "gold", world.Property{
		Value: world.JSONValue(` 5 `), Owner: fran, Perms: world.PropRead,
		Schema: world.JSONValue(`{"type": "integer", "minimum": 0}`)}))
	must(t, w.DefineProp(lamp, "songs", world.Property{
		Value: world.JSONValue(`{"z": ["Ripple", "Box of Rain"], "a": {"<&>": null}}`), Owner: fran, Perms: world.PropRead | world.PropWrite}))
	must(t, w.SetProp(lamp, "description", world.JSONValue(`"A brass lamp, \"dented\"."`)))
	// A mechanical method with aliases, an NL method with a compiled
	// fallback, and a plain NL method.
	must(t, w.SetMethod(lamp, world.Method{
		Name: "t*ake", Aliases: []string{"get", "pick up"}, Signature: "this none none", Owner: fran,
		Rule: world.JSONValue(`{"cases": [ {"when": "true"} ]}`), Contract: world.JSONValue(`{"moves": []}`),
		Care: world.CareRoutine, Reads: []string{"this.takeable"}}))
	must(t, w.SetMethod(lamp, world.Method{
		Name: "rub", Signature: "this none none", Owner: fran, Perms: world.MethodExec,
		Body: "A genie appears.", Rule: world.JSONValue(`{"cases": []}`), Contract: world.JSONValue(`{}`),
		Care: world.CareHigh, Budget: 2}))
	// Edit rub so its version is 2 and its rule was compiled from 1.
	m, _, err := w.LookupMethod(lamp, "RUB")
	must(t, err)
	m.Body = "A genie appears in a puff of smoke."
	m.RuleFrom = 1
	must(t, w.SetMethod(lamp, m))
	must(t, w.SetMethod(lamp, world.Method{Name: "polish", Signature: "this none none", Owner: fran, Body: "It shines."}))
	// A child whose own value overrides the lamp's songs, and an object
	// that has been recycled.
	child, err := w.Create(lamp, fran, "dented lamp", 0)
	must(t, err)
	must(t, w.SetProp(child, "songs", world.JSONValue(`null`)))
	gone, err := w.Create(5, fran, "doomed", 0)
	must(t, err)
	recycle(t, w, gone)
	must(t, w.CheckInvariants())
	return w
}

// recycle recycles obj in w with World.Recycle (M7).
func recycle(t *testing.T, w *world.World, obj world.ObjID) {
	t.Helper()
	_, err := w.Recycle(obj, nil)
	must(t, err)
}

// initTx is the transaction that writes all of w, as nl-moo init does.
func initTx(w *world.World) *world.CommittedTx {
	tx := w.Delta(nil)
	tx.SavedBy = bootstrap.FirstPlayer
	tx.Time = when
	return &tx
}

// TestRoundTrip: a world committed to a store and loaded back is the same
// world, Contents included, which is rebuilt from location (§4.1) and so is
// checked separately.
func TestRoundTrip(t *testing.T) {
	forEachStore(t, func(t *testing.T, s testStore) {
		ctx := context.Background()
		w := sample(t)
		must(t, s.Commit(ctx, initTx(w)))
		got, err := s.LoadWorld(ctx)
		must(t, err)
		sameWorld(t, w, got)

		// Contents come back in object-number order (§7.8, "Order of
		// contents"): #14 holds #2 and Fran (#15).
		if o, _ := got.Object(bootstrap.PlayerStart); !slices.Equal(o.Contents, []world.ObjID{2, 15}) {
			t.Errorf("#14 contents = %v", o.Contents)
		}
		// Lookups by any case reach the method; the version and the
		// fallback survive.
		m, _, err := got.LookupMethod(16, "Rub")
		must(t, err)
		if kind, _ := m.Kind(); kind != world.NaturalLanguage || !m.HasFallback() || m.Version != 2 || m.RuleFrom != 1 {
			t.Errorf("rub = kind %v fallback %v version %d rule_from %d", kind, m.HasFallback(), m.Version, m.RuleFrom)
		}
		if q, err := got.Quota(15); err != nil || q != 7 {
			t.Errorf("Fran's quota = %d, %v", q, err)
		}
		// A second load gives the same world again.
		again, err := s.LoadWorld(ctx)
		must(t, err)
		sameWorld(t, got, again)
	})
}

// TestIncrementalCommit: a commit of a fork's changes writes only what
// changed, and the result reloads as the changed world.
func TestIncrementalCommit(t *testing.T) {
	forEachStore(t, func(t *testing.T, s testStore) {
		ctx := context.Background()
		base := sample(t)
		must(t, s.Commit(ctx, initTx(base)))

		next := base.Fork()
		lamp := world.ObjID(16)
		must(t, next.SetProp(lamp, "gold", world.JSONValue(`6`)))
		must(t, next.Move(lamp, bootstrap.PlayerStart))
		m, _, _ := next.LookupMethod(lamp, "polish")
		m.Body = "It gleams."
		must(t, next.SetMethod(lamp, m))
		box, err := next.Create(6, 15, "box", 0)
		must(t, err)
		must(t, next.SetAccount(15, world.Account{PwHash: "$argon2id$new", Quota: 9}))
		tx := next.Delta(base)
		tx.SavedBy = 15
		tx.Time = when.Add(time.Minute)
		tx.Events = []world.Event{
			{Kind: "moved", Actor: 15, Room: bootstrap.PlayerStart, Recipient: world.Nothing, Payload: world.JSONValue(`{"object": "#16"}`)},
			{Kind: "prop_set", Actor: world.Nothing, Room: world.Nothing, Recipient: 15, Payload: world.JSONValue(`{}`),
				Time: when.Add(2 * time.Minute)},
		}
		// Only the lamp, the containers whose contents changed (Fran and
		// #14), the new box and nothing else are in the transaction.
		var ids []world.ObjID
		for _, o := range tx.Objects {
			ids = append(ids, o.ID)
		}
		if !slices.Equal(ids, []world.ObjID{bootstrap.PlayerStart, 15, lamp, box}) {
			t.Errorf("changed objects = %v", ids)
		}
		must(t, s.Commit(ctx, &tx))
		if tx.Events[0].Seq != 1 || tx.Events[1].Seq != 2 {
			t.Errorf("seqs = %d, %d", tx.Events[0].Seq, tx.Events[1].Seq)
		}
		got, err := s.LoadWorld(ctx)
		must(t, err)
		sameWorld(t, next, got)

		events, err := s.EventsSince(ctx, 0, 10)
		must(t, err)
		if len(events) != 2 {
			t.Fatalf("%d events", len(events))
		}
		e := events[0]
		if e.Seq != 1 || e.Kind != "moved" || e.Actor != 15 || e.Room != 14 || e.Recipient != world.Nothing ||
			string(e.Payload) != `{"object":"#16"}` || !e.Time.Equal(tx.Time) {
			t.Errorf("event 1 = %+v", e)
		}
		if e := events[1]; e.Actor != world.Nothing || e.Room != world.Nothing || e.Recipient != 15 || !e.Time.Equal(when.Add(2*time.Minute)) {
			t.Errorf("event 2 = %+v", e)
		}
		if later, _ := s.EventsSince(ctx, 1, 10); len(later) != 1 || later[0].Seq != 2 {
			t.Errorf("events after 1 = %v", later)
		}
		if few, _ := s.EventsSince(ctx, 0, 1); len(few) != 1 {
			t.Errorf("limit 1 gave %d events", len(few))
		}
	})
}

// TestAtomicity: a commit that fails at any stage, after the object rows,
// after all the state, or after the events, writes nothing at all: the
// world reloads as it was and the event log is unchanged (§5: "state and
// the event log can never disagree").
func TestAtomicity(t *testing.T) {
	for _, stage := range []string{"objects", "state", "events"} {
		t.Run(stage, func(t *testing.T) {
			forEachStore(t, func(t *testing.T, s testStore) {
				ctx := context.Background()
				base := sample(t)
				must(t, s.Commit(ctx, initTx(base)))

				next := base.Fork()
				must(t, next.SetProp(16, "gold", world.JSONValue(`99`)))
				_, err := next.Create(5, 15, "new thing", 0)
				must(t, err)
				must(t, next.SetAccount(15, world.Account{PwHash: "x", Quota: 1}))
				tx := next.Delta(base)
				tx.Time = when
				tx.Events = []world.Event{{Kind: "prop_set", Actor: 15, Room: world.Nothing, Recipient: world.Nothing, Payload: world.JSONValue(`{}`)}}

				boom := errors.New("injected failure")
				s.setFail(func(at string) error {
					if at == stage {
						return boom
					}
					return nil
				})
				if err := s.Commit(ctx, &tx); !errors.Is(err, boom) {
					t.Fatalf("commit error = %v, want the injected one", err)
				}
				s.setFail(nil)
				if tx.Events[0].Seq != 0 {
					t.Error("a failed commit set an event's seq")
				}
				got, err := s.LoadWorld(ctx)
				must(t, err)
				sameWorld(t, base, got)
				if events, _ := s.EventsSince(ctx, 0, 10); len(events) != 0 {
					t.Errorf("a failed commit left %d events", len(events))
				}
				// The same transaction succeeds once nothing fails.
				must(t, s.Commit(ctx, &tx))
				got, err = s.LoadWorld(ctx)
				must(t, err)
				sameWorld(t, next, got)
			})
		})
	}
}

// TestRejectedTransactions: transactions that cannot be written as they
// stand are refused, and refused before anything is written.
func TestRejectedTransactions(t *testing.T) {
	forEachStore(t, func(t *testing.T, s testStore) {
		ctx := context.Background()
		base := sample(t)
		must(t, s.Commit(ctx, initTx(base)))
		check := func(name string, tx *world.CommittedTx, want error) {
			t.Helper()
			if err := s.Commit(ctx, tx); !errors.Is(err, want) {
				t.Errorf("%s: err = %v, want %v", name, err, want)
			}
			got, err := s.LoadWorld(ctx)
			must(t, err)
			sameWorld(t, base, got)
		}

		// An event with both a room and a recipient (§5's CHECK).
		tx := base.Delta(base)
		tx.Time = when
		tx.Events = []world.Event{{Kind: "said", Actor: 2, Room: 14, Recipient: 2, Payload: world.JSONValue(`{}`)}}
		check("room and recipient", &tx, ErrBadTx)

		// No commit time.
		tx = base.Delta(base)
		check("no time", &tx, ErrBadTx)

		// A next object number that the rows do not bear out.
		tx = base.Delta(base)
		tx.Time = when
		tx.NextID = 99
		check("next id", &tx, ErrBadTx)

		// Recycling a number the world never handed out: the row that
		// records it would leave the next number wrong.
		tx = base.Delta(base)
		tx.Time = when
		tx.Recycled = []world.ObjID{500}
		check("recycle unknown", &tx, ErrBadTx)

		// A method saved with no one named as saving it.
		next := base.Fork()
		m, _, _ := next.LookupMethod(16, "polish")
		m.Body = "Brighter."
		must(t, next.SetMethod(16, m))
		tx = next.Delta(base)
		tx.Time = when
		check("no saved_by", &tx, ErrBadTx)

		// A version number that an earlier, different version already has
		// (§5: a triple must never name two bodies). Load builds a world
		// whose polish is still version 1 but has a new body.
		objs := cloneObjects(base)
		for _, o := range objs {
			if o.ID == 16 {
				pm := o.Methods["polish"]
				pm.Body = "Not the same body."
				o.Methods["polish"] = pm
			}
		}
		forged, err := world.LoadWithAccounts(objs, base.RecycledIDs(), base.NextID(), base.Accounts())
		must(t, err)
		tx = forged.Delta(base)
		tx.Time, tx.SavedBy = when, 15
		check("version reused", &tx, ErrVersionReused)
	})
}

// TestMethodVersions: each saved version gets one method_versions row,
// holding the whole methods row, with who saved it and when (§5).
func TestMethodVersions(t *testing.T) {
	ctx := context.Background()
	s, err := OpenMemory(ctx)
	must(t, err)
	defer s.Close()
	w := sample(t)
	must(t, s.Commit(ctx, initTx(w)))
	// rub was saved twice in memory before the first commit, so only its
	// live version, 2, was ever committed.
	type row struct {
		name    string
		version int64
		ts      string
		by      int64
	}
	read := func() []row {
		rows, err := s.db.Query(`SELECT name, version, saved_ts, saved_by, method FROM method_versions WHERE obj = 16 ORDER BY name, version`)
		must(t, err)
		defer rows.Close()
		var out []row
		for rows.Next() {
			var r row
			var method string
			must(t, rows.Scan(&r.name, &r.version, &r.ts, &r.by, &method))
			var mr methodRow
			must(t, json.Unmarshal([]byte(method), &mr))
			if mr.Name != r.name || mr.Version != r.version || mr.Obj != 16 {
				t.Errorf("method_versions row %s %d holds %+v", r.name, r.version, mr)
			}
			out = append(out, r)
		}
		return out
	}
	first := read()
	want := []row{{"polish", 1, formatTime(when), 2}, {"rub", 2, formatTime(when), 2}, {"t*ake", 1, formatTime(when), 2}}
	if !slices.Equal(first, want) {
		t.Errorf("versions = %v, want %v", first, want)
	}

	// Editing polish adds version 2 and keeps version 1; rewriting the
	// lamp for an unrelated change adds nothing.
	next := w.Fork()
	m, _, _ := next.LookupMethod(16, "polish")
	m.Body = "It gleams."
	must(t, next.SetMethod(16, m))
	must(t, next.SetProp(16, "gold", world.JSONValue(`1`)))
	tx := next.Delta(w)
	tx.SavedBy, tx.Time = 15, when.Add(time.Hour)
	must(t, s.Commit(ctx, &tx))
	got := read()
	want = append(want[:1:1], row{"polish", 2, formatTime(when.Add(time.Hour)), 15}, want[1], want[2])
	if !slices.Equal(got, want) {
		t.Errorf("versions = %v, want %v", got, want)
	}
}

// TestExecutionsAndSnapshots: rows of the executions and snapshots tables
// go in and come back out unchanged, NULLs included.
func TestExecutionsAndSnapshots(t *testing.T) {
	forEachStore(t, func(t *testing.T, s testStore) {
		ctx := context.Background()
		n := int64(1234)
		recs := []Execution{
			{ID: "e1", Invocation: "inv1", Seq: 1, Time: when, MethodObj: 5, MethodName: "take", MethodVer: 1,
				Model: "mechanical", RawOutput: `{"result":"ok"}`, Effects: `[]`, Verdict: "committed"},
			{ID: "e2", Invocation: "inv1", Parent: "e1", Seq: 2, Time: when.Add(time.Second), MethodObj: 16,
				MethodName: "rub", MethodVer: 2, Model: "claude-x", SnapshotRef: "abc", PromptTmpl: "v1",
				RawOutput: "prose and JSON", Effects: `[{"op":"move"}]`, Verdict: "rejected:contract",
				Inputs: world.JSONValue(`{ "args": {"for": "a wish"} }`), InTokens: &n, OutTokens: &n, LatencyMS: &n},
		}
		for _, r := range recs {
			must(t, s.AppendExecution(ctx, r))
		}
		for _, r := range recs {
			got, err := s.Execution(ctx, r.ID)
			must(t, err)
			if len(r.Inputs) == 0 {
				r.Inputs = world.JSONValue(`{}`)
			} else {
				c, _ := canonicalJSON(r.Inputs)
				r.Inputs = world.JSONValue(c)
			}
			if execString(got) != execString(r) || !got.Time.Equal(r.Time) {
				t.Errorf("execution %s:\n got %+v\nwant %+v", r.ID, got, r)
			}
		}
		if err := s.AppendExecution(ctx, recs[0]); err == nil {
			t.Error("a duplicate execution id was accepted")
		}
		if err := s.AppendExecution(ctx, Execution{ID: "x"}); !errors.Is(err, ErrBadTx) {
			t.Errorf("an execution missing its fields: %v", err)
		}
		if _, err := s.Execution(ctx, "nope"); !errors.Is(err, ErrNotFound) {
			t.Errorf("missing execution: %v", err)
		}

		body := []byte{0x28, 0xb5, 0x2f, 0xfd, 0}
		must(t, s.PutSnapshot(ctx, "h1", body))
		must(t, s.PutSnapshot(ctx, "h1", []byte("ignored: content-addressed")))
		got, err := s.Snapshot(ctx, "h1")
		must(t, err)
		if !bytes.Equal(got, body) {
			t.Errorf("snapshot = %x", got)
		}
		if _, err := s.Snapshot(ctx, "h2"); !errors.Is(err, ErrNotFound) {
			t.Errorf("missing snapshot: %v", err)
		}
	})
}

// execString renders an Execution for comparison, following its pointers.
func execString(e Execution) string {
	deref := func(p *int64) string {
		if p == nil {
			return "nil"
		}
		return fmt.Sprint(*p)
	}
	in, out, lat := deref(e.InTokens), deref(e.OutTokens), deref(e.LatencyMS)
	e.InTokens, e.OutTokens, e.LatencyMS = nil, nil, nil
	return fmt.Sprintf("%+v %s %s %s", e, in, out, lat)
}

// cloneObjects returns copies of w's objects, with fresh maps, for building
// a different world through Load.
func cloneObjects(w *world.World) []*world.Object {
	var out []*world.Object
	for _, id := range w.ObjectIDs() {
		o, _ := w.Object(id)
		c := *o
		c.Contents = nil
		c.Props = map[string]world.Property{}
		for k, v := range o.Props {
			c.Props[k] = v
		}
		c.Methods = map[string]world.Method{}
		for k, v := range o.Methods {
			c.Methods[k] = v
		}
		out = append(out, &c)
	}
	return out
}

// sameWorld fails the test unless a and b hold the same objects, recycled
// IDs, next ID and accounts. JSON values are compared in the store's
// canonical form, because the store writes them compacted.
func sameWorld(t *testing.T, a, b *world.World) {
	t.Helper()
	if !slices.Equal(a.ObjectIDs(), b.ObjectIDs()) || !slices.Equal(a.RecycledIDs(), b.RecycledIDs()) || a.NextID() != b.NextID() {
		t.Fatalf("worlds differ: live %v / %v, recycled %v / %v, next %v / %v",
			a.ObjectIDs(), b.ObjectIDs(), a.RecycledIDs(), b.RecycledIDs(), a.NextID(), b.NextID())
	}
	for _, id := range a.ObjectIDs() {
		oa, _ := a.Object(id)
		ob, _ := b.Object(id)
		if got, want := objectString(t, ob), objectString(t, oa); got != want {
			t.Errorf("%v differs:\n got %s\nwant %s", id, got, want)
		}
	}
	for _, id := range a.AccountIDs() {
		aa, _ := a.Account(id)
		ab, ok := b.Account(id)
		if !ok || aa != ab {
			t.Errorf("account of %v: %+v / %+v", id, aa, ab)
		}
	}
	if len(a.AccountIDs()) != len(b.AccountIDs()) {
		t.Errorf("accounts: %v / %v", a.AccountIDs(), b.AccountIDs())
	}
}

// objectString renders an object, with its JSON in canonical form, so two
// objects can be compared as strings and a difference shown readably.
func objectString(t *testing.T, o *world.Object) string {
	t.Helper()
	or, props, methods, err := objectToRows(o)
	must(t, err)
	var b bytes.Buffer
	fmt.Fprintf(&b, "%+v contents=%v", or, o.Contents)
	for _, p := range props {
		fmt.Fprintf(&b, " prop{%s=%s owner %d perms %d schema %s type %s}", p.Name, p.Value, p.Owner, p.Perms, strOrEmpty(p.Schema), strOrEmpty(p.Type))
	}
	for _, m := range methods {
		mj, _ := json.Marshal(m)
		fmt.Fprintf(&b, " method%s", mj)
	}
	return b.String()
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// TestRecipientEventsSince: the diagnostics a player missed (§7.4), the
// newest few of them, oldest first, with a count of the rest, and only
// those addressed to that player, of that kind, after the given time.
func TestRecipientEventsSince(t *testing.T) {
	forEachStore(t, func(t *testing.T, s testStore) {
		ctx := context.Background()
		w := sample(t)
		must(t, s.Commit(ctx, initTx(w)))
		diag := func(to world.ObjID, kind, text string, at time.Time) world.Event {
			return world.Event{Kind: kind, Time: at, Actor: world.Nothing, Room: world.Nothing, Recipient: to,
				Payload: world.JSONValue(`{"text": "` + text + `"}`)}
		}
		var evs []world.Event
		for i := 0; i < 6; i++ {
			at := when.Add(time.Duration(i) * time.Minute)
			evs = append(evs, diag(15, "diagnostic", fmt.Sprintf("d%d", i), at),
				diag(2, "diagnostic", "not Fran's", at), diag(15, "message", "not a diagnostic", at))
		}
		tx := &world.CommittedTx{Time: when, SavedBy: world.Nothing, NextID: w.NextID(), Events: evs}
		must(t, s.Commit(ctx, tx))

		texts := func(evs []world.Event) string {
			var out []string
			for _, e := range evs {
				out = append(out, string(e.Payload))
			}
			return strings.Join(out, " ")
		}
		// After minute 1: d2 to d5; the newest three, and one older.
		got, older, err := s.RecipientEventsSince(ctx, 15, "diagnostic", when.Add(time.Minute), 3)
		must(t, err)
		if texts(got) != `{"text":"d3"} {"text":"d4"} {"text":"d5"}` || older != 1 {
			t.Errorf("got %s and %d older", texts(got), older)
		}
		// From the start of time: all six, none older.
		got, older, err = s.RecipientEventsSince(ctx, 15, "diagnostic", time.Time{}, 10)
		must(t, err)
		if len(got) != 6 || older != 0 {
			t.Errorf("all: %d and %d older", len(got), older)
		}
		// After the last: none.
		got, older, err = s.RecipientEventsSince(ctx, 15, "diagnostic", when.Add(time.Hour), 10)
		must(t, err)
		if len(got) != 0 || older != 0 {
			t.Errorf("none: %d and %d older", len(got), older)
		}
	})
}

// TestBuildingPersists: the changes of M7's building mutators survive a
// commit and a reload in both stores: a removed method (whose numbering a
// new method of the same name continues after the reload, from
// method_versions), a removed property, a reparented object that lost an
// own value, and a recycled object with a child.
func TestBuildingPersists(t *testing.T) {
	forEachStore(t, func(t *testing.T, s testStore) {
		ctx := context.Background()
		w := sample(t)
		must(t, s.Commit(ctx, initTx(w)))
		const lamp, fran = world.ObjID(16), world.ObjID(15)

		next := w.Fork()
		if _, err := next.RemoveMethod(lamp, "rub"); err != nil { // rub is at version 2
			t.Fatal(err)
		}
		if _, err := next.RemoveProp(lamp, "gold"); err != nil {
			t.Fatal(err)
		}
		// The dented lamp (#17) holds its own songs; reparenting it to the
		// generic thing loses that value. A new thing is made under it,
		// and then the dented lamp is recycled, so that thing is
		// reparented to the generic thing in turn.
		lost, err := next.Chparent(17, 5)
		must(t, err)
		if len(lost) != 1 || lost[0].Prop != "songs" {
			t.Fatalf("lost %v", lost)
		}
		kid, err := next.Create(17, fran, "kid", 0)
		must(t, err)
		rep, err := next.Recycle(17, nil)
		must(t, err)
		if len(rep.Children) != 1 || rep.Children[0] != kid {
			t.Fatalf("recycle report %+v", rep)
		}
		tx := next.Delta(w)
		tx.SavedBy, tx.Time = fran, when.Add(time.Hour)
		must(t, s.Commit(ctx, &tx))

		back, err := s.LoadWorld(ctx)
		must(t, err)
		sameWorld(t, next, back)
		if _, ok := back.MethodByName(lamp, "rub"); ok {
			t.Error("rub came back")
		}
		if back.IsLive(17) || !back.IsRecycled(17) {
			t.Error("#17 is not recycled after the reload")
		}
		if o, _ := back.Object(kid); o.Parent != 5 {
			t.Errorf("kid's parent %v", o.Parent)
		}
		if got := back.MethodVersionFloor(lamp, "RUB"); got != 2 {
			t.Errorf("floor after reload %d, want 2", got)
		}
		must(t, back.SetMethod(lamp, world.Method{Name: "rub", Signature: "this none none", Owner: fran, Body: "Again."}))
		if m, _ := back.MethodByName(lamp, "rub"); m.Version != 3 {
			t.Errorf("rub saved again has version %d, want 3", m.Version)
		}
	})
}
