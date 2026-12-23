// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

// Package bus is the event bus of design §10: it delivers each committed
// event to the connected players in its audience, through one bounded queue
// per player.
//
// Scoping (§10, item 2, and "Event scope"): an event has at most one
// audience. A room-scoped event reaches the players directly inside its
// room, less those its payload excludes and those who read a personal text
// of it, because each of those gets a recipient-scoped row of their own
// (§10, "Exclusions are logged"). A recipient-scoped event reaches its one
// recipient. An event with neither reaches no ordinary player; the
// world-wide subscriptions that let wizards see those are not built yet.
//
// Delivery (§10, item 3): each player has a bounded queue, which their
// session drains. Publish runs on the engine's writer goroutine, so it never
// blocks: when a queue is full, the event is dropped and counted, and the
// session says how many lines were lost. Reconnect catch-up from ring
// buffers is M15's.
//
// The queue belongs to the player, not to a connection, so that when a
// player connects again and the new session replaces the old one (§9.2,
// "One session per player"), the new session takes over the queue, and
// output from a command still running reaches it.
package bus

import (
	"encoding/json"
	"sync"

	"github.com/fpl9000/nl-moo/internal/world"
)

// QueueSize is how many deliveries a player's queue holds.
const QueueSize = 256

// Delivery is one thing for a player's session to show: a committed event,
// or a line meant for that player alone that is not an event, such as the
// generated password @make-player shows a wizard, which must never be
// logged (§9.2, "Passwords").
type Delivery struct {
	// Event is the event, or nil for a private line.
	Event *world.Event
	// Text is the text the player reads: the event's text for this reader,
	// or the private line.
	Text string
}

// Queue is a player's queue of deliveries.
type Queue struct {
	C       chan Delivery
	mu      sync.Mutex
	dropped int
}

// TakeDropped returns how many deliveries were dropped since it was last
// called, and resets the count.
func (q *Queue) TakeDropped() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := q.dropped
	q.dropped = 0
	return n
}

// Bus holds the queues of the connected players.
type Bus struct {
	mu     sync.Mutex
	queues map[world.ObjID]*Queue
}

// New returns an empty bus.
func New() *Bus {
	return &Bus{queues: map[world.ObjID]*Queue{}}
}

// Attach returns player's queue, making it if the player had none. A
// session attaches when its player connects; a session that replaces
// another gets the same queue.
func (b *Bus) Attach(player world.ObjID) *Queue {
	b.mu.Lock()
	defer b.mu.Unlock()
	q, ok := b.queues[player]
	if !ok {
		q = &Queue{C: make(chan Delivery, QueueSize)}
		b.queues[player] = q
	}
	return q
}

// Detach removes player's queue, when the player disconnects. Anything
// still in it is discarded.
func (b *Bus) Detach(player world.ObjID) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.queues, player)
}

// Tell queues a private line for player, if the player is attached.
func (b *Bus) Tell(player world.ObjID, text string) {
	b.mu.Lock()
	q := b.queues[player]
	b.mu.Unlock()
	if q != nil {
		q.put(Delivery{Text: text})
	}
}

// put adds a delivery without blocking, dropping it if the queue is full.
func (q *Queue) put(d Delivery) {
	select {
	case q.C <- d:
	default:
		q.mu.Lock()
		q.dropped++
		q.mu.Unlock()
	}
}

// payload is the part of an event's payload that delivery reads (§10,
// "Event scope"; internal/engine builds it).
type payload struct {
	Text     string   `json:"text"`
	Exclude  []string `json:"exclude"`
	Personal []string `json:"personal"`
}

// Publish delivers events, in order, to the attached players in each one's
// audience. after is the world the events were committed with, which says
// who is directly inside each room. It is the engine's Config.Publish, and
// runs on the writer goroutine.
func (b *Bus) Publish(events []world.Event, after *world.World) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.queues) == 0 {
		return
	}
	for i := range events {
		ev := new(world.Event) // a copy, since the engine keeps the slice
		*ev = events[i]
		var p payload
		_ = json.Unmarshal(ev.Payload, &p) // a payload without these fields has none
		switch {
		case ev.Recipient != world.Nothing:
			if q := b.queues[ev.Recipient]; q != nil {
				q.put(Delivery{Event: ev, Text: p.Text})
			}
		case ev.Room != world.Nothing:
			room, ok := after.Object(ev.Room)
			if !ok {
				continue
			}
			skip := map[string]bool{}
			for _, s := range p.Exclude {
				skip[s] = true
			}
			for _, s := range p.Personal {
				skip[s] = true
			}
			for _, id := range room.Contents {
				if q := b.queues[id]; q != nil && !skip[id.String()] {
					q.put(Delivery{Event: ev, Text: p.Text})
				}
			}
		}
	}
}
