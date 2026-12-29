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
	"sync"
	"sync/atomic"
	"time"

	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/store"
	"github.com/fpl9000/nl-moo/internal/world"
)

// Errors the engine returns, for errors.Is.
var (
	// ErrClosed: the engine has been closed, or was closed before the
	// writer started the request.
	ErrClosed = errors.New("engine: closed")
	// ErrPanic: a transaction closure panicked. Nothing was committed.
	ErrPanic = errors.New("engine: transaction panicked")
	// ErrInvariant: a new world failed CheckInvariants, which the engine
	// runs before each commit only when Config.CheckInvariants is set.
	// Nothing was committed.
	ErrInvariant = errors.New("engine: invariant broken")
)

// Config configures an Engine.
type Config struct {
	// Store persists every commit (§5). Required.
	Store store.Store
	// Clock gives each commit its time. It is one of the plan's four
	// determinism seams (plan §4), so tests can fix it. nil means
	// time.Now.
	Clock func() time.Time
	// Publish, if set, is called on the writer goroutine after each commit
	// with the committed events, their sequence numbers set, in order. It
	// is how the event bus (M6) learns of events. after is the world the
	// commit published, which the bus reads to find who is in each room
	// (§10, "Scoping"); it must not be changed. Publish must not block or
	// call back into the engine, because the writer waits for it.
	Publish func(events []world.Event, after *world.World)
	// CheckInvariants makes the writer run World.CheckInvariants over
	// every new world before committing it, and refuse the commit with
	// ErrInvariant if it fails. The mutators already enforce the
	// invariants, so this is a cross-check for tests; it costs time in
	// proportion to the size of the world.
	CheckInvariants bool
	// Rand supplies the server's random draws for mechanical rules (§7.6;
	// §4.5, "Evaluation", step 2), uniform in [0, 1). It is one of the
	// plan's determinism seams, so tests can fix it. nil means
	// math/rand/v2.
	Rand func() float64
	// NewID gives each executions row, and each invocation, its ID (§5),
	// a UUID. It is a determinism seam too. nil means random UUIDs.
	NewID func() string
}

// Snapshot is one published state of the world: an immutable World and the
// version stamps that go with it. Any goroutine may read it, and Fork its
// World, for as long as it likes, without locks.
//
// The World must not be changed: changing it would change what other
// readers see. To work on a copy, Fork it (the validator does this).
type Snapshot struct {
	// World is the published world. Read it or Fork it; never change it.
	World *world.World
	// Version counts the commits since the engine started: 0 for the world
	// it started with, and one more for each commit after that.
	Version uint64

	stamps *stamps
}

// Engine is the single writer of §6 and §14.3.
type Engine struct {
	cfg  Config
	cur  atomic.Pointer[Snapshot] // the published state
	reqs chan *request            // unbuffered: a send means the writer has started the request
	quit chan struct{}            // closed by Close
	done chan struct{}            // closed when the writer goroutine exits
	once sync.Once
	ctx  context.Context // for store commits, cancelled by Close
	stop context.CancelFunc
}

// request is one unit of work for the writer goroutine. run does the work
// on the writer and its result goes back on reply.
type request struct {
	run   func() any
	reply chan any
}

// Start returns an engine whose writer goroutine owns w from now on. w is
// usually the world the store just loaded (Store.LoadWorld), so it already
// matches what the store holds; the engine never writes it back. The
// caller must not use w again except through Snapshot.
func Start(w *world.World, cfg Config) (*Engine, error) {
	if cfg.Store == nil {
		return nil, fmt.Errorf("engine: no store")
	}
	if w == nil {
		return nil, fmt.Errorf("engine: no world")
	}
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	if cfg.Rand == nil {
		cfg.Rand = defaultRand
	}
	if cfg.NewID == nil {
		cfg.NewID = newUUID
	}
	ctx, stop := context.WithCancel(context.Background())
	e := &Engine{
		cfg:  cfg,
		reqs: make(chan *request),
		quit: make(chan struct{}),
		done: make(chan struct{}),
		ctx:  ctx,
		stop: stop,
	}
	e.cur.Store(&Snapshot{World: w, stamps: &stamps{}})
	go e.writer()
	return e, nil
}

// Close stops the writer goroutine once it has finished the request it is
// working on, if any, and waits for it. Requests not yet started fail with
// ErrClosed. Close does not close the store, which the caller owns. It is
// safe to call more than once.
func (e *Engine) Close() {
	e.once.Do(func() { close(e.quit) })
	<-e.done
	e.stop()
}

// writer is the writer goroutine: it runs requests one at a time, in the
// order they arrive.
func (e *Engine) writer() {
	defer close(e.done)
	for {
		select {
		case <-e.quit:
			return
		case r := <-e.reqs:
			r.reply <- r.run()
		}
	}
}

// submit runs f on the writer goroutine and returns its result. It fails
// with ctx's error, or ErrClosed, only if the writer has not started f;
// once the writer has started it, submit waits for it to finish whatever
// happens to ctx, so the caller always learns whether a commit happened.
func (e *Engine) submit(ctx context.Context, f func() any) (any, error) {
	r := &request{run: f, reply: make(chan any, 1)}
	select {
	case e.reqs <- r:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-e.quit:
		return nil, ErrClosed
	}
	return <-r.reply, nil
}

// Snapshot returns the current published state. It never blocks.
func (e *Engine) Snapshot() *Snapshot { return e.cur.Load() }

// Change is what a transaction closure reports besides its changes to the
// world.
type Change struct {
	// Events describe the change (§10). The commit stores them with the
	// state, in the same SQLite transaction (§5).
	Events []world.Event
	// SavedBy is the player whose edit saved any new method version, for
	// method_versions.saved_by (§5). Leave it zero when the transaction
	// saves no method: #0 is never a player, so zero means Nothing here.
	SavedBy world.PlayerID
	// Accept holds the accept methods that the closure ran for a move the
	// engine makes on its own, such as sending a disconnected player home
	// (§4.3, "Refusing a move"; nl-moo issue 86), or nil if it ran none.
	// Do logs each run as an execution of one invocation of its own,
	// after the commit, and sends the owner of a failed accept method its
	// diagnostic, as a rejection's owner gets one (§7.4).
	Accept *mech.Acceptor
}

// TxFunc is a transaction closure, the unit of work of §14.3. It runs on
// the writer goroutine and changes w, a private fork of the published
// world, using the world's mutators. If it returns an error, the fork is
// thrown away and nothing changes. A closure must not keep w after it
// returns, and must not call back into the engine, which would deadlock.
type TxFunc func(w *world.World) (Change, error)

// Result is what a commit produced.
type Result struct {
	// Tx is what was written to the store, with the events' sequence
	// numbers set. It is nil when the transaction changed nothing and had
	// no events, in which case nothing was written or published.
	Tx *world.CommittedTx
	// Snapshot is the published state after the transaction.
	Snapshot *Snapshot
}

// Do runs fn as one transaction on the writer goroutine and commits what it
// did: either all of it is written to the store and published, or none of
// it is. The error is fn's own error, ErrPanic, ErrInvariant, a store
// error, or, if the writer never started fn, ctx's error or ErrClosed.
func (e *Engine) Do(ctx context.Context, fn TxFunc) (*Result, error) {
	v, err := e.submit(ctx, func() any {
		base := e.cur.Load()
		next := base.World.Fork()
		ch, err := runTx(fn, next)
		if err != nil {
			return outcome{err: err}
		}
		acc, err := e.engineAccept(next, &ch)
		if err != nil {
			return outcome{err: err}
		}
		res, err := e.commit(base, next, ch)
		if err == nil && acc != nil {
			err = e.logExecutions(acc.withTx(res.Tx))
		}
		return outcome{res: res, err: err}
	})
	if err != nil {
		return nil, err
	}
	o := v.(outcome)
	return o.res, o.err
}

// outcome carries a commit's result back from the writer goroutine.
type outcome struct {
	res *Result
	err error
}

// runTx runs fn on w, turning a panic into ErrPanic so that one bad
// closure cannot stop the writer goroutine, and with it the server.
func runTx(fn TxFunc, w *world.World) (ch Change, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%w: %v", ErrPanic, r)
		}
	}()
	return fn(w)
}

// commit writes the change from base's world to next, which must be a fork
// (or a fork of a fork) of it that nothing else is using, and publishes
// next. It runs only on the writer goroutine. If the store refuses the
// commit, nothing is published and base stays current.
func (e *Engine) commit(base *Snapshot, next *world.World, ch Change) (*Result, error) {
	tx := next.Delta(base.World)
	tx.Events = ch.Events
	tx.SavedBy = ch.SavedBy
	if tx.SavedBy == 0 {
		tx.SavedBy = world.Nothing
	}
	if len(tx.Objects) == 0 && len(tx.Recycled) == 0 && len(tx.Accounts) == 0 &&
		len(tx.Events) == 0 && tx.NextID == base.World.NextID() {
		return &Result{Snapshot: base}, nil
	}
	if e.cfg.CheckInvariants {
		if err := next.CheckInvariants(); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvariant, err)
		}
	}
	tx.Time = e.cfg.Clock()
	for i := range tx.Events {
		if tx.Events[i].Time.IsZero() {
			tx.Events[i].Time = tx.Time // so that Publish sees what the store wrote
		}
	}
	if err := e.cfg.Store.Commit(e.ctx, &tx); err != nil {
		return nil, err
	}
	v := base.Version + 1
	snap := &Snapshot{World: next, Version: v, stamps: base.stamps.advance(base.World, next, &tx, v)}
	e.cur.Store(snap)
	if e.cfg.Publish != nil && len(tx.Events) > 0 {
		e.cfg.Publish(tx.Events, next)
	}
	return &Result{Tx: &tx, Snapshot: snap}, nil
}
