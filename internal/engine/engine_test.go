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
	"errors"
	"testing"
	"time"

	"github.com/fpl9000/nl-moo/internal/world"
)

// Tests of the writer goroutine, Do, and the copy-on-write read model.

// TestDoCommitsAndPublishes checks that a transaction is written to the
// store and published, that the snapshot taken before it never changes,
// and that the events reach Publish with their sequence numbers.
func TestDoCommitsAndPublishes(t *testing.T) {
	f := newFixture(t)
	before := f.e.Snapshot()
	beforeText := worldString(t, before.World)

	var coin world.ObjID
	res := f.do(t, func(w *world.World) (Change, error) {
		var err error
		if coin, err = w.Create(5, f.fran, "coin", 0); err != nil {
			return Change{}, err
		}
		if err := w.Move(coin, f.garden); err != nil {
			return Change{}, err
		}
		return Change{Events: []world.Event{{Kind: "object_created", Actor: f.fran, Room: world.Nothing, Recipient: world.Nothing, Payload: json.RawMessage(`{}`)}}}, nil
	})
	if res.Tx == nil || res.Snapshot.Version != 1 || f.e.Snapshot() != res.Snapshot {
		t.Fatalf("result %+v, version %d", res.Tx, res.Snapshot.Version)
	}
	if !res.Snapshot.World.IsLive(coin) {
		t.Error("the published world lacks the new coin")
	}
	// The old snapshot is untouched: copy-on-write.
	if before.World.IsLive(coin) || worldString(t, before.World) != beforeText {
		t.Error("the snapshot taken before the commit changed")
	}
	if g, _ := before.World.Object(f.garden); len(g.Contents) != 3 {
		t.Errorf("the old garden's contents changed: %v", g.Contents)
	}
	if len(f.events) != 1 || f.events[0][0].Seq == 0 || f.events[0][0].Time.IsZero() {
		t.Errorf("published events %+v", f.events)
	}
	f.checkStore(t)
}

// TestDoFailureChangesNothing checks that an error, a panic or a broken
// invariant leaves both the published world and the store as they were,
// and that the writer goes on working afterwards.
func TestDoFailureChangesNothing(t *testing.T) {
	f := newFixture(t)
	before := f.e.Snapshot()
	errBoom := errors.New("boom")
	cases := []struct {
		name string
		fn   TxFunc
		want error
	}{
		{"error after a change", func(w *world.World) (Change, error) {
			if err := w.SetProp(f.lamp, "lit", world.JSONValue(`true`)); err != nil {
				return Change{}, err
			}
			return Change{}, errBoom
		}, errBoom},
		{"panic after a change", func(w *world.World) (Change, error) {
			_ = w.SetProp(f.lamp, "lit", world.JSONValue(`true`))
			panic("oops")
		}, ErrPanic},
		{"a bad event", func(w *world.World) (Change, error) {
			_ = w.SetProp(f.lamp, "lit", world.JSONValue(`true`))
			return Change{Events: []world.Event{{Kind: "", Room: world.Nothing, Recipient: world.Nothing, Payload: json.RawMessage(`{}`)}}}, nil
		}, nil}, // the store refuses it
		{"an invariant a mutator refuses", func(w *world.World) (Change, error) {
			return Change{}, w.Move(f.garden, f.garden)
		}, world.ErrContainmentCycle},
	}
	for _, c := range cases {
		_, err := f.e.Do(context.Background(), c.fn)
		if err == nil || (c.want != nil && !errors.Is(err, c.want)) {
			t.Errorf("%s: error %v, want %v", c.name, err, c.want)
		}
		if f.e.Snapshot() != before {
			t.Fatalf("%s: a new snapshot was published", c.name)
		}
	}
	f.checkStore(t)
	if propValue(t, before.World, f.lamp, "lit") != "false" {
		t.Error("the published lamp was changed in place")
	}
	f.do(t, func(w *world.World) (Change, error) {
		return Change{}, w.SetProp(f.lamp, "lit", world.JSONValue(`true`))
	})
	if propValue(t, f.e.Snapshot().World, f.lamp, "lit") != "true" || f.e.Snapshot().Version != 1 {
		t.Error("the writer did not recover")
	}
}

// TestStoreFailure checks that a commit the store refuses is not published:
// memory and the database never disagree (§5).
func TestStoreFailure(t *testing.T) {
	f := newFixture(t)
	before := f.e.Snapshot()
	f.mem.Fail = func(stage string) error {
		if stage == "events" {
			return errors.New("disk full")
		}
		return nil
	}
	_, err := f.e.Do(context.Background(), func(w *world.World) (Change, error) {
		_ = w.SetProp(f.lamp, "lit", world.JSONValue(`true`))
		return Change{Events: []world.Event{{Kind: "prop_set", Room: world.Nothing, Recipient: world.Nothing, Payload: json.RawMessage(`{}`)}}}, nil
	})
	if err == nil || f.e.Snapshot() != before || len(f.events) != 0 {
		t.Fatalf("error %v; published %v; events %v", err, f.e.Snapshot() != before, f.events)
	}
	f.mem.Fail = nil
	f.checkStore(t)
}

// TestEmptyTransaction checks that a transaction that changes nothing
// writes nothing and publishes nothing.
func TestEmptyTransaction(t *testing.T) {
	f := newFixture(t)
	before := f.e.Snapshot()
	res := f.do(t, func(w *world.World) (Change, error) { return Change{}, nil })
	if res.Tx != nil || res.Snapshot != before || f.e.Snapshot() != before {
		t.Errorf("an empty transaction committed: %+v", res.Tx)
	}
}

// TestEventSequenceAgrees checks, for both stores, that the sequence numbers
// the engine publishes are the ones the store wrote, in order.
func TestEventSequenceAgrees(t *testing.T) {
	for _, mk := range []struct {
		name string
		f    func(testing.TB) *fixture
	}{{"memory", newFixture}, {"sqlite", newSQLiteFixture}} {
		t.Run(mk.name, func(t *testing.T) {
			f := mk.f(t)
			for i := range 5 {
				f.do(t, func(w *world.World) (Change, error) {
					evs := make([]world.Event, i%3+1)
					for j := range evs {
						evs[j] = world.Event{Kind: "said", Actor: f.fran, Room: f.garden, Recipient: world.Nothing, Payload: json.RawMessage(`{"n":1}`)}
					}
					return Change{Events: evs}, nil
				})
			}
			var mem []world.Event
			for _, batch := range f.events {
				mem = append(mem, batch...)
			}
			stored, err := f.st.EventsSince(context.Background(), 0, 1000)
			must(t, err)
			if len(stored) != len(mem) {
				t.Fatalf("%d events published, %d stored", len(mem), len(stored))
			}
			for i := range mem {
				if mem[i].Seq != stored[i].Seq || mem[i].Kind != stored[i].Kind || !mem[i].Time.Equal(stored[i].Time) {
					t.Errorf("event %d: published %+v, stored %+v", i, mem[i], stored[i])
				}
				if i > 0 && mem[i].Seq <= mem[i-1].Seq {
					t.Errorf("event %d: sequence %d after %d", i, mem[i].Seq, mem[i-1].Seq)
				}
			}
		})
	}
}

// TestSQLiteEngine runs a few commits through the real store and reloads.
func TestSQLiteEngine(t *testing.T) {
	f := newSQLiteFixture(t)
	f.do(t, func(w *world.World) (Change, error) { return Change{}, w.Move(f.genie, f.cellar) })
	res := f.commitDoc(t, nil, `{"result": "ok", "effects": [
	    {"op": "set_prop", "obj": "this", "prop": "lit", "value": true},
	    {"op": "create", "ref": "#new1", "parent": "$thing", "name": "wish"}]}`, nil)
	if res.Status != StatusCommitted {
		t.Fatalf("status %v: %s", res.Status, res.Outcome.Detail)
	}
	f.checkStore(t)
}

// TestClose checks that requests fail once the engine is closed, and that
// Close may be called twice.
func TestClose(t *testing.T) {
	f := newFixture(t)
	f.e.Close()
	f.e.Close()
	if _, err := f.e.Do(context.Background(), func(*world.World) (Change, error) { return Change{}, nil }); !errors.Is(err, ErrClosed) {
		t.Errorf("Do after Close: %v", err)
	}
	if f.e.Snapshot() == nil {
		t.Error("no snapshot after Close")
	}
}

// TestContextBeforeStart checks that a request whose context ends while it
// waits for a busy writer never runs, and that one the writer has started
// finishes even if its context ends meanwhile.
func TestContextBeforeStart(t *testing.T) {
	f := newFixture(t)
	release := make(chan struct{})
	started := make(chan struct{})
	slowDone := make(chan error, 1)
	slowCtx, cancelSlow := context.WithCancel(context.Background())
	go func() {
		_, err := f.e.Do(slowCtx, func(w *world.World) (Change, error) {
			close(started)
			<-release
			return Change{}, w.SetProp(f.lamp, "lit", world.JSONValue(`true`))
		})
		slowDone <- err
	}()
	<-started
	cancelSlow() // too late: the writer has started it

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	ran := false
	_, err := f.e.Do(ctx, func(*world.World) (Change, error) { ran = true; return Change{}, nil })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a request that waited past its deadline: %v", err)
	}
	close(release)
	if err := <-slowDone; err != nil {
		t.Errorf("the started request: %v", err)
	}
	if ran || propValue(t, f.e.Snapshot().World, f.lamp, "lit") != "true" {
		t.Errorf("ran %v; the started request did not commit", ran)
	}
}
