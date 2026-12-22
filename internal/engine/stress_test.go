// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package engine

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fpl9000/nl-moo/internal/world"
)

// TestStress is M4's "done when" test: many goroutines issue thousands of
// random transactions, legal and illegal, through Do and CommitEffects,
// while readers take snapshots, check that every snapshot satisfies every
// invariant and never changes, and fork them to make changes of their own.
// The engine checks every invariant before each commit (CheckInvariants),
// and at the end the store, reloaded, must hold exactly the published
// world. Run under -race, as CI does on Linux, it also shows that readers
// and the writer share nothing they should not.
func TestStress(t *testing.T) {
	writers, perWriter, readers := 8, 300, 4
	if testing.Short() {
		perWriter = 50
	}
	f := newFixture(t)

	// Things and containers to move around, all Fran's, so that the lamp
	// method, which is Fran's, may move them.
	var pool []world.ObjID
	f.do(t, func(w *world.World) (Change, error) {
		for i := range 12 {
			parent := world.ObjID(5)
			if i%3 == 0 {
				parent = 6
			}
			id, err := w.Create(parent, f.fran, fmt.Sprintf("thing %d", i), 0)
			if err != nil {
				return Change{}, err
			}
			if err := w.DefineProp(id, "n", world.Property{Value: world.JSONValue(`0`), Owner: f.fran, Perms: world.PropRead}); err != nil {
				return Change{}, err
			}
			if err := w.Move(id, f.garden); err != nil {
				return Change{}, err
			}
			pool = append(pool, id)
		}
		return Change{}, nil
	})
	movable := append([]world.ObjID{f.lamp, f.genie, f.fran, f.michelle}, pool...)
	places := append([]world.ObjID{world.Nothing, f.garden, f.cellar, f.fran, f.michelle}, pool...)

	var committed, refused atomic.Int64
	var wg sync.WaitGroup
	for g := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := rand.New(rand.NewPCG(uint64(g), 42))
			pick := func(s []world.ObjID) world.ObjID { return s[r.IntN(len(s))] }
			for range perWriter {
				var err error
				ok := false
				switch r.IntN(8) {
				case 0: // a move, which the invariants may refuse
					obj, dest := pick(movable), pick(places)
					_, err = f.e.Do(context.Background(), func(w *world.World) (Change, error) { return Change{}, w.Move(obj, dest) })
					ok = err == nil
				case 1: // a write, of the right type or the wrong one
					obj, v := pick(pool), world.JSONValue(fmt.Sprint(r.IntN(100)))
					if r.IntN(4) == 0 {
						v = world.JSONValue(`"text"`)
					}
					_, err = f.e.Do(context.Background(), func(w *world.World) (Change, error) { return Change{}, w.SetProp(obj, "n", v) })
					ok = err == nil
				case 2: // several changes, then a failure: all must vanish
					obj := pick(pool)
					_, err = f.e.Do(context.Background(), func(w *world.World) (Change, error) {
						_ = w.SetProp(obj, "n", world.JSONValue(`-1`))
						_ = w.Move(obj, world.Nothing)
						return Change{}, errors.New("changed my mind")
					})
					if propNeg(f.e.Snapshot().World, obj) {
						t.Errorf("a failed transaction's write to %v was published", obj)
					}
				case 3: // a panic
					_, err = f.e.Do(context.Background(), func(w *world.World) (Change, error) {
						_ = w.Move(pick(pool), world.Nothing)
						panic("stress")
					})
				case 4: // a create and a move
					dest := pick(places)
					_, err = f.e.Do(context.Background(), func(w *world.World) (Change, error) {
						id, err := w.Create(5, f.michelle, "pebble", 0)
						if err != nil {
							return Change{}, err
						}
						return Change{}, w.Move(id, dest)
					})
					ok = err == nil
				case 5: // a room losing its room flag, which the invariants refuse while players are in it
					room := []world.ObjID{f.garden, f.cellar}[r.IntN(2)]
					_, err = f.e.Do(context.Background(), func(w *world.World) (Change, error) {
						o, _ := w.Object(room)
						if err := w.SetFlags(room, o.Flags&^world.FlagRoom); err != nil {
							return Change{}, err
						}
						return Change{}, w.SetFlags(room, o.Flags) // and back, so the world stays usable
					})
					ok = err == nil
				default: // an effects document from a snapshot that may be stale by now
					snap := f.e.Snapshot()
					rs := snap.NewReadSet()
					rs.Field(f.fran, FieldLocation)
					rs.Prop(f.lamp, "lit")
					doc := stressDoc(r, f)
					var res *EffectsResult
					res, err = f.e.CommitEffects(context.Background(), EffectsRequest{Input: f.lampInput(t, doc), Reads: rs, Actor: f.fran})
					if err == nil {
						switch res.Status {
						case StatusCommitted:
							ok = true
						default:
							refused.Add(1)
						}
					}
					if err != nil && !errors.Is(err, ErrInvariant) {
						t.Errorf("CommitEffects: %v", err)
					}
				}
				if errors.Is(err, ErrInvariant) {
					t.Errorf("the engine caught a broken invariant: %v", err)
				}
				if ok {
					committed.Add(1)
				}
			}
		}()
	}

	stop := make(chan struct{})
	var rg sync.WaitGroup
	for range readers {
		rg.Add(1)
		go func() {
			defer rg.Done()
			var last uint64
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				s := f.e.Snapshot()
				if s.Version < last {
					t.Errorf("the version went back from %d to %d", last, s.Version)
				}
				last = s.Version
				if i%10 == 0 {
					// A published world satisfies every invariant and
					// never changes afterwards.
					before := worldString(t, s.World)
					if err := s.World.CheckInvariants(); err != nil {
						t.Errorf("snapshot %d: %v", s.Version, err)
					}
					fork := s.World.Fork() // a reader may change its own fork
					_ = fork.SetProp(f.lamp, "lit", world.JSONValue(`true`))
					_ = fork.Move(f.genie, f.cellar)
					time.Sleep(time.Millisecond)
					if after := worldString(t, s.World); after != before {
						t.Errorf("snapshot %d changed while it was being read", s.Version)
					}
				}
			}
		}()
	}
	wg.Wait()
	close(stop)
	rg.Wait()

	total := writers * perWriter
	t.Logf("%d transactions: %d committed, %d effects documents not committed, %d commits published",
		total, committed.Load(), refused.Load(), f.e.Snapshot().Version)
	if committed.Load() == 0 || committed.Load() == int64(total) {
		t.Error("the mix should have both commits and failures")
	}
	must(t, f.e.Snapshot().World.CheckInvariants())
	f.checkStore(t)
}

// propNeg reports whether obj's n property is -1, the value only a failed
// transaction ever writes.
func propNeg(w *world.World, obj world.ObjID) bool {
	p, _, err := w.LookupProp(obj, "n")
	return err == nil && string(p.Value) == "-1"
}

// stressDoc returns a random effects document for the lamp's method: legal
// ones that light the lamp, summon the genie or create a wish (until the
// quota runs out), and illegal ones that break the contract or a type.
func stressDoc(r *rand.Rand, f *fixture) string {
	switch r.IntN(5) {
	case 0:
		return fmt.Sprintf(`{"result": "ok", "effects": [{"op": "set_prop", "obj": "this", "prop": "lit", "value": %v}],
		    "messages": [{"scope": "caller.location", "text": "The lamp flickers."}]}`, r.IntN(2) == 0)
	case 1:
		return fmt.Sprintf(`{"result": "ok", "effects": [{"op": "move", "obj": "#%d", "to": "caller.location"}]}`, f.genie)
	case 2:
		return `{"result": "ok", "effects": [{"op": "create", "ref": "#new1", "parent": "$thing", "name": "wish"},
		    {"op": "set_prop", "obj": "this", "prop": "secret", "value": "wished"}]}`
	case 3:
		return fmt.Sprintf(`{"result": "ok", "effects": [{"op": "move", "obj": "#%d", "to": "#%d"}]}`, f.genie, f.cellar)
	}
	return `{"result": "ok", "effects": [{"op": "set_prop", "obj": "this", "prop": "lit", "value": "bright"}]}`
}
