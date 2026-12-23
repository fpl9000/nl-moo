// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package bus

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fpl9000/nl-moo/internal/world"
)

// fx is a world with a room holding three players and a box, and a fourth
// player elsewhere.
func fx(t *testing.T) (*world.World, world.ObjID, []world.ObjID) {
	t.Helper()
	w := world.New()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := w.Create(world.Nothing, world.Nothing, "wizard", world.FlagPlayer|world.FlagWizard)
	must(err)
	room, err := w.Create(world.Nothing, root, "room", world.FlagRoom)
	must(err)
	var ps []world.ObjID
	for _, n := range []string{"a", "b", "c", "d"} {
		p, err := w.Create(world.Nothing, world.Nothing, n, world.FlagPlayer)
		must(err)
		if n != "d" {
			must(w.Move(p, room))
		}
		ps = append(ps, p)
	}
	return w, room, ps
}

func ev(room, recipient world.ObjID, payload map[string]any) world.Event {
	b, _ := json.Marshal(payload)
	return world.Event{Kind: "message", Room: room, Recipient: recipient, Payload: b}
}

// got drains a queue.
func got(q *Queue) string {
	var out []string
	for {
		select {
		case d := <-q.C:
			out = append(out, d.Text)
		default:
			return strings.Join(out, "|")
		}
	}
}

func TestScoping(t *testing.T) {
	w, room, ps := fx(t)
	b := New()
	qs := make([]*Queue, len(ps))
	for i, p := range ps {
		qs[i] = b.Attach(p)
	}
	a, bb, c := ps[0].String(), ps[1].String(), ps[2].String()
	b.Publish([]world.Event{
		// Heard in the room by everyone there.
		ev(room, world.Nothing, map[string]any{"text": "all"}),
		// The excluded and the readers of personal texts skip the room's
		// text; a reader gets their own recipient row instead.
		ev(room, world.Nothing, map[string]any{"text": "most", "exclude": []string{a}, "personal": []string{bb}}),
		ev(world.Nothing, ps[1], map[string]any{"text": "yours"}),
		// No audience: nobody.
		ev(world.Nothing, world.Nothing, map[string]any{"text": "wizards only"}),
		// A data event with no text is still delivered; the session skips it.
		{Kind: "moved", Room: room, Recipient: world.Nothing, Payload: []byte(`{"object": "` + c + `"}`)},
	}, w)
	want := []string{"all|", "all|yours|", "all|most|", ""}
	for i, q := range qs {
		if g := got(q); g != want[i] {
			t.Errorf("player %d got %q, want %q", i, g, want[i])
		}
	}
}

func TestQueueBelongsToThePlayer(t *testing.T) {
	_, _, ps := fx(t)
	b := New()
	q1 := b.Attach(ps[0])
	if q2 := b.Attach(ps[0]); q2 != q1 {
		t.Error("a second session got a different queue")
	}
	b.Tell(ps[0], "private")
	if g := got(q1); g != "private" {
		t.Errorf("Tell: %q", g)
	}
	b.Detach(ps[0])
	b.Tell(ps[0], "lost")
	if q3 := b.Attach(ps[0]); q3 == q1 || got(q3) != "" {
		t.Error("after Detach the player still had the old queue")
	}
}

func TestFullQueueDrops(t *testing.T) {
	_, _, ps := fx(t)
	b := New()
	q := b.Attach(ps[0])
	for i := 0; i < QueueSize+5; i++ {
		b.Tell(ps[0], "x")
	}
	if n := q.TakeDropped(); n != 5 {
		t.Errorf("dropped %d, want 5", n)
	}
	if n := q.TakeDropped(); n != 0 {
		t.Errorf("TakeDropped did not reset: %d", n)
	}
	if len(q.C) != QueueSize {
		t.Errorf("queue holds %d", len(q.C))
	}
}
