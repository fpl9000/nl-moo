// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpl9000/nl-moo/internal/bootstrap"
	"github.com/fpl9000/nl-moo/internal/contract"
	"github.com/fpl9000/nl-moo/internal/store"
	"github.com/fpl9000/nl-moo/internal/world"
)

// fixture is a small world on top of the bootstrap database: two players
// in the first room (#14), a second room, a lamp Fran carries and a genie
// that is nowhere, committed to a store, loaded back, and given to a
// running engine.
type fixture struct {
	e        *Engine
	st       store.Store
	mem      *store.Memory // st, when it is the in-memory store
	fran     world.ObjID
	michelle world.ObjID
	garden   world.ObjID // the first room, $player_start
	cellar   world.ObjID
	lamp     world.ObjID
	genie    world.ObjID
	events   [][]world.Event // what Publish received, per commit
}

// clock is a fixed clock that advances one second per call, so commit
// times are deterministic and distinct.
func clock() func() time.Time {
	t := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	return func() time.Time { t = t.Add(time.Second); return t }
}

// buildWorld builds the fixture's world and fills in its IDs.
func (f *fixture) buildWorld(t testing.TB) *world.World {
	t.Helper()
	w, err := bootstrap.Build("$argon2id$wizard", 20)
	must(t, err)
	f.garden = bootstrap.PlayerStart
	player := func(name string) world.ObjID {
		id, err := w.Create(7, world.Nothing, name, world.FlagPlayer)
		must(t, err)
		must(t, w.InitPlayer(id, f.garden, world.Account{PwHash: "$argon2id$" + name, Quota: 20}))
		return id
	}
	f.fran = player("Fran")
	f.michelle = player("Michelle")
	f.cellar, err = w.Create(3, 2, "Cellar", world.FlagRoom)
	must(t, err)
	f.lamp, err = w.Create(5, f.fran, "brass lamp", 0)
	must(t, err)
	must(t, w.DefineProp(f.lamp, "lit", world.Property{Value: world.JSONValue(`false`), Owner: f.fran, Perms: world.PropRead}))
	must(t, w.DefineProp(f.lamp, "secret", world.Property{Value: world.JSONValue(`"xyzzy"`), Owner: f.fran}))
	must(t, w.Move(f.lamp, f.fran))
	f.genie, err = w.Create(5, f.fran, "genie", 0)
	must(t, err)
	return w
}

// newFixture starts an engine over the fixture world in an in-memory store.
// CheckInvariants is on, as in every engine test.
func newFixture(t testing.TB) *fixture {
	t.Helper()
	mem := store.NewMemory()
	f := &fixture{mem: mem}
	f.start(t, mem)
	return f
}

// newSQLiteFixture is newFixture over SQLite's in-memory mode.
func newSQLiteFixture(t testing.TB) *fixture {
	t.Helper()
	sq, err := store.OpenMemory(context.Background())
	must(t, err)
	t.Cleanup(func() { sq.Close() })
	f := &fixture{}
	f.start(t, sq)
	return f
}

func (f *fixture) start(t testing.TB, st store.Store) {
	t.Helper()
	f.st = st
	w := f.buildWorld(t)
	tx := w.Delta(nil)
	tx.SavedBy = 2 // the bootstrap's methods are saved by #2, as nl-moo init has it
	tx.Time = time.Date(2026, 12, 22, 11, 0, 0, 0, time.UTC)
	must(t, st.Commit(context.Background(), &tx))
	loaded, err := st.LoadWorld(context.Background())
	must(t, err)
	e, err := Start(loaded, Config{
		Store:           st,
		Clock:           clock(),
		CheckInvariants: true,
		Publish:         func(ev []world.Event, _ *world.World) { f.events = append(f.events, slices.Clone(ev)) },
	})
	must(t, err)
	t.Cleanup(e.Close)
	f.e = e
}

// do runs fn through the engine and fails the test on an error.
func (f *fixture) do(t testing.TB, fn TxFunc) *Result {
	t.Helper()
	res, err := f.e.Do(context.Background(), fn)
	must(t, err)
	return res
}

// lampContract is what the lamp's method may do in these tests.
const lampContract = `{
  "writes":   [ { "object": "this", "prop": "lit", "type": "boolean" },
                { "object": "this", "prop": "secret", "type": "string" },
                { "object": "this", "prop": "description", "type": "string" },
                { "object": "this", "prop": "name", "type": "string" } ],
  "moves":    [ { "object": "this", "to": ["caller", "caller.location"] },
                { "object": "#%d", "to": ["caller.location"] } ],
  "creates":  [ { "parent": "$thing", "max": 1 } ],
  "messages": [ "caller", "caller.location" ]
}`

// lampInput is the validator input for Fran's lamp method running doc for
// Fran, as owner.
func (f *fixture) lampInput(t testing.TB, doc string) contract.Input {
	t.Helper()
	c, err := contract.ParseContract([]byte(fmt.Sprintf(lampContract, f.genie)))
	must(t, err)
	d, err := contract.ParseEffectsDoc([]byte(doc))
	must(t, err)
	return contract.Input{
		Contract:  c,
		Doc:       d,
		Bindings:  contract.Bindings{This: f.lamp, Caller: f.fran, Dobj: world.Nothing, Iobj: world.Nothing},
		Principal: f.fran,
	}
}

// commitDoc commits doc as the lamp's method, with reads recorded by
// record against snap (the current snapshot when snap is nil).
func (f *fixture) commitDoc(t testing.TB, snap *Snapshot, doc string, record func(*ReadSet)) *EffectsResult {
	t.Helper()
	if snap == nil {
		snap = f.e.Snapshot()
	}
	rs := snap.NewReadSet()
	if record != nil {
		record(rs)
	}
	res, err := f.e.CommitEffects(context.Background(), EffectsRequest{Input: f.lampInput(t, doc), Reads: rs, Actor: f.fran})
	must(t, err)
	return res
}

// propValue returns obj's property name in w, compacted.
func propValue(t testing.TB, w *world.World, obj world.ObjID, name string) string {
	t.Helper()
	p, _, err := w.LookupProp(obj, name)
	must(t, err)
	var b bytes.Buffer
	must(t, json.Compact(&b, p.Value))
	return b.String()
}

// worldString renders a world in a canonical form, so that the published
// world and the one the store reloads can be compared as strings.
func worldString(t testing.TB, w *world.World) string {
	t.Helper()
	var b strings.Builder
	fmt.Fprintf(&b, "next %v recycled %v\n", w.NextID(), w.RecycledIDs())
	compact := func(v world.JSONValue) string {
		if len(bytes.TrimSpace(v)) == 0 {
			return ""
		}
		var c bytes.Buffer
		must(t, json.Compact(&c, v))
		return c.String()
	}
	for _, id := range w.ObjectIDs() {
		o, _ := w.Object(id)
		// Contents are compared in order: since M5 (the M1 rework item
		// R3) Move keeps them in object-number order, as a reloaded world
		// lists them.
		contents := o.Contents
		fmt.Fprintf(&b, "%v parent %v owner %v name %q aliases %q loc %v contents %v flags %v\n",
			id, o.Parent, o.Owner, o.Name, o.Aliases, o.Location, contents, o.Flags)
		for _, k := range slices.Sorted(mapKeys(o.Props)) {
			p := o.Props[k]
			fmt.Fprintf(&b, "  .%s = %s owner %v perms %v schema %s type %s\n", k, compact(p.Value), p.Owner, p.Perms, compact(p.Schema), p.Type)
		}
		for _, k := range slices.Sorted(mapKeys(o.Methods)) {
			m := o.Methods[k]
			fmt.Fprintf(&b, "  :%s v%d\n", m.Name, m.Version)
		}
	}
	for _, id := range w.AccountIDs() {
		a, _ := w.Account(id)
		fmt.Fprintf(&b, "account %v %+v\n", id, a)
	}
	return b.String()
}

func mapKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// checkStore fails the test unless the store, reloaded, holds exactly the
// engine's published world.
func (f *fixture) checkStore(t testing.TB) {
	t.Helper()
	loaded, err := f.st.LoadWorld(context.Background())
	must(t, err)
	got, want := strings.Split(worldString(t, loaded), "\n"), strings.Split(worldString(t, f.e.Snapshot().World), "\n")
	for i := 0; i < max(len(got), len(want)); i++ {
		g, w := "", ""
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Fatalf("the store holds a different world from the one published, from line %d:\nstore:     %s\npublished: %s", i, g, w)
		}
	}
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
