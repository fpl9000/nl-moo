// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package world

import (
	"encoding/json"
	"fmt"
	"maps"
	"time"
)

// This file holds what one commit writes to the store: a CommittedTx (§14.2,
// §14.3), the changed state plus the events that describe it, written in one
// SQLite transaction so that state and the event log never disagree (§5).
// M3 defines the type and the store that writes it; M4's writer goroutine is
// what produces one per committed invocation.

// Event is one row of the events table (§5): the append-only log that is
// both the source of what players see (§10) and the audit trail.
//
// An event has at most one audience (§10, "Event scope"): the players
// directly inside Room, or the one player Recipient. The value Nothing in Room,
// Recipient or Actor is stored as NULL in the table.
type Event struct {
	// Seq is the event's position in the log. The store assigns it when
	// the event is committed; it is 0 before then.
	Seq int64
	// Time is when the event happened. The commit's time is used when it
	// is zero.
	Time time.Time
	// Kind names what happened: "moved", "prop_set", "said", "flag_set",
	// "diagnostic", ... The vocabulary grows with the milestones that emit
	// events.
	Kind string
	// Actor is the player or object that caused the event, or Nothing.
	Actor ObjID
	// Room is the object whose direct occupants hear the event: usually a
	// room, possibly a vehicle or other container. Nothing if none.
	Room ObjID
	// Recipient is the one player who hears the event, or Nothing.
	Recipient ObjID
	// Payload is the event's details as a JSON value (usually a map).
	Payload JSONValue
}

// Check reports whether e can be written to the log: it has a kind, a
// payload that is valid JSON, and not both a room and a recipient, which the
// table's CHECK constraint forbids too.
func (e *Event) Check() error {
	switch {
	case e.Kind == "":
		return fmt.Errorf("%w: an event needs a kind", ErrInconsistent)
	case !json.Valid(e.Payload):
		return fmt.Errorf("%w: the payload of a %s event is not valid JSON", ErrInconsistent, e.Kind)
	case e.Room != Nothing && e.Recipient != Nothing:
		return fmt.Errorf("%w: a %s event has both a room and a recipient", ErrInconsistent, e.Kind)
	}
	return nil
}

// CommittedTx is everything one commit writes (§14.2): the state of every
// object it created or changed, the objects it recycled, the accounts it
// created or changed, the next object number, and its events. The store
// writes all of it in one transaction or none of it.
//
// Objects holds complete objects, not changes to them: the store rewrites
// each one's rows, properties and methods included, which costs little at
// MOO sizes and leaves no way for a partial change to be lost. The pointers
// are into the World the transaction came from, which must not change until
// the store has written them; on the writer goroutine of §14.3 that holds by
// construction.
type CommittedTx struct {
	Objects  []*Object            // created or changed live objects, by ID
	Recycled []ObjID              // objects recycled by this transaction
	Accounts map[PlayerID]Account // accounts created or changed
	NextID   ObjID                // the world's next object number afterwards
	Events   []Event              // the events, in order; the store sets Seq
	// SavedBy is the player whose edit saved any new method version in
	// Objects, recorded in method_versions.saved_by (§5). Nothing when the
	// transaction saves no method.
	SavedBy PlayerID
	// Time is when the transaction committed: the ts of its events that
	// have none of their own, and the saved_ts of its method versions.
	Time time.Time
}

// Delta returns the transaction that turns base into w, without events:
// every object of w that is new or not the very same Object as in base,
// every ID recycled in w but not in base, and every account that differs.
// When w is a fork of base, or a fork of a fork, the comparison is by
// pointer, so it costs one look per object and finds exactly the objects
// the fork changed (see Fork). A nil base stands for an empty world, so
// Delta(nil) is the transaction that writes all of w, as nl-moo init does.
//
// Delta does not find objects that are live in base and missing from w
// without being recycled, because no mutator does that.
func (w *World) Delta(base *World) CommittedTx {
	if base == nil {
		base = New()
	}
	tx := CommittedTx{NextID: w.nextID, SavedBy: Nothing}
	for _, id := range w.sortedIDs() {
		if base.objects[id] != w.objects[id] {
			tx.Objects = append(tx.Objects, w.objects[id])
		}
	}
	for _, id := range w.RecycledIDs() {
		if !base.recycled[id] {
			tx.Recycled = append(tx.Recycled, id)
		}
	}
	for id, a := range w.accounts {
		if old, ok := base.accounts[id]; !ok || old != a {
			if tx.Accounts == nil {
				tx.Accounts = make(map[PlayerID]Account)
			}
			tx.Accounts[id] = a
		}
	}
	return tx
}

// Accounts returns a copy of every account, keyed by player.
func (w *World) Accounts() map[PlayerID]Account { return maps.Clone(w.accounts) }
