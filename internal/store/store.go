// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

// Package store persists the world (design §5). The whole world lives in
// memory (internal/world) and is written through to a single SQLite database
// on every commit; at boot the store reads the database back into a World.
//
// Two implementations share one interface, Store:
//
//   - SQLite is the real store: a database file in WAL mode, opened with
//     modernc.org/sqlite, a SQLite translated to pure Go, so the server
//     needs no C compiler on Windows or Linux (§3.1).
//   - Memory is the in-memory fake that §14.2 asks for, so that tests of
//     later packages need no database. It keeps the same rows the SQLite
//     store does, in Go maps, and runs the same code to turn a world into
//     rows and rows back into a world, so the two cannot drift apart.
//
// The package is split by concern:
//
//   - store.go: the Store interface and the Execution record.
//   - rows.go: the row types of the §5 tables, the conversion between a
//     World and rows, and the commit procedure both stores run.
//   - schema.go: the §5 schema as SQL, and schema versioning with PRAGMA
//     user_version, so that later milestones can migrate a database.
//   - sqlite.go: the SQLite store.
//   - memory.go: the in-memory fake.
package store

import (
	"context"
	"errors"
	"time"

	"github.com/fpl9000/nl-moo/internal/world"
)

// Store abstracts persistence, so that tests can run against the in-memory
// fake (§14.2). It is safe for use by several goroutines, although the
// engine (M4) makes every commit from its one writer goroutine (§6).
//
// It differs from §14.2's sketch in three small ways, which
// docs/decisions.md records: Commit takes a pointer, so that it can report
// each event's sequence number back in the transaction; the execution
// record is this package's Execution, because the exec package that the
// sketch names arrives at M8; and EventsSince reads the log in order without
// deciding who may see each event, which is the event bus's job (§10).
type Store interface {
	// LoadWorld reads the whole world into memory and checks every
	// invariant over it (world.LoadWithAccounts).
	LoadWorld(ctx context.Context) (*world.World, error)
	// Commit writes tx's state and events in one transaction, all or
	// nothing (§5). On success it sets the Seq of each of tx.Events.
	Commit(ctx context.Context, tx *world.CommittedTx) error
	// AppendExecution adds one row to the executions log (§5).
	AppendExecution(ctx context.Context, rec Execution) error
	// Execution reads back the executions row with the given ID.
	Execution(ctx context.Context, id string) (Execution, error)
	// PutSnapshot stores a content-addressed snapshot (§5). The body is
	// stored as given; compressing it is the caller's job (M8). Storing a
	// hash that is already present does nothing.
	PutSnapshot(ctx context.Context, hash string, body []byte) error
	// Snapshot reads back the body stored under hash.
	Snapshot(ctx context.Context, hash string) ([]byte, error)
	// MethodVersion reads back one saved version of a method from the
	// method_versions table (§5): the whole methods row as it stood at
	// that version, which is what rebuilding a past prompt needs ("Rebuilding
	// a past prompt"). It returns an error wrapping ErrNotFound when no
	// such version is kept.
	MethodVersion(ctx context.Context, obj world.ObjID, name string, version int) (world.Method, error)
	// EventsSince returns at most limit events whose Seq is greater than
	// after, in order.
	EventsSince(ctx context.Context, after int64, limit int) ([]world.Event, error)
	// RecipientEventsSince returns the events of the given kind addressed
	// to recipient whose time is after since, the newest limit of them in
	// order, oldest first, and how many older ones it left out. It is how
	// a player who connects is shown the diagnostics recorded since they
	// were last seen (§7.4, "Diagnostics"; plan M6).
	RecipientEventsSince(ctx context.Context, recipient world.ObjID, kind string, since time.Time, limit int) (events []world.Event, older int, err error)
	// Close releases the store.
	Close() error
}

// newestSince is RecipientEventsSince's selection, shared by the two
// stores: rows arrive newest first, and the walk stops at the first one not
// after since, because sequence numbers and times rise together.
func newestSince(next func() (world.Event, bool, error), since time.Time, limit int) ([]world.Event, int, error) {
	var keep []world.Event
	older := 0
	for {
		e, ok, err := next()
		if err != nil {
			return nil, 0, err
		}
		if !ok || !e.Time.After(since) {
			break
		}
		if len(keep) < limit {
			keep = append(keep, e)
		} else {
			older++
		}
	}
	// Oldest first, as the player reads them.
	for i, j := 0, len(keep)-1; i < j; i, j = i+1, j-1 {
		keep[i], keep[j] = keep[j], keep[i]
	}
	return keep, older, nil
}

// Errors the stores return, for errors.Is.
var (
	// ErrNotFound: no row with the given key.
	ErrNotFound = errors.New("store: not found")
	// ErrVersionReused: a commit would store a method version whose number
	// an earlier, different version of the same method already has, which
	// would make an (object, name, version) triple in a kept executions
	// row name two different bodies (§5, "Rebuilding a past prompt").
	ErrVersionReused = errors.New("store: method version number reused")
	// ErrBadTx: a transaction that cannot be written as it stands.
	ErrBadTx = errors.New("store: malformed transaction")
)

// Execution is one row of the executions table (§5): a record of one method
// execution, natural-language or mechanical. M5 writes mechanical rows and
// M8 natural-language ones. Empty strings and nil pointers are stored as
// NULL where the column allows it.
type Execution struct {
	ID          string          // a UUID
	Invocation  string          // shared by every execution in one call tree (§8.6)
	Parent      string          // the execution that called this one; "" for the root
	Seq         int64           // position in call order (§8.6)
	Time        time.Time       // when it ran
	MethodObj   world.ObjID     // the object that defines the method
	MethodName  string          // the method's name
	MethodVer   int             // the method version that ran
	Model       string          // the model tier, or "mechanical" for a rule (§4.5)
	SnapshotRef string          // hash into snapshots; "" for mechanical rows
	PromptTmpl  string          // prompt template version; "" for mechanical rows
	RawOutput   string          // what the model returned, or what a rule produced
	Effects     string          // the validated effects that were committed
	Verdict     string          // "committed", "rejected:contract", "fizzled", ...
	Inputs      world.JSONValue // arguments, bindings, random draws, method versions; nil means {}
	InTokens    *int64          // tokens in; nil for mechanical rows
	OutTokens   *int64          // tokens out; nil for mechanical rows
	LatencyMS   *int64          // how long the inference took; nil if not measured
}
