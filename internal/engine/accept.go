// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package engine

// This file runs the accept methods of the moves the engine makes on its
// own, such as sending a disconnected player home (§4.3, "Refusing a
// move"; nl-moo issue 86), and logs them, since every mechanical run is an
// execution (§5).

import (
	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/world"
)

// NewAcceptor returns a runner of destinations' accept methods against w,
// for a transaction closure that is about to make a move of the engine's
// own. The closure asks it with Admits and returns it in Change.Accept, so
// that Do logs the runs. It only builds a value, so a closure may call it
// on the writer goroutine.
func (e *Engine) NewAcceptor(w *world.World) *mech.Acceptor {
	return mech.NewAcceptor(w, e.cfg.Rand)
}

// acceptLog is the executions log of the accept runs of one Do, ready to
// write once the transaction has committed.
type acceptLog struct{ out *InvokeResult }

// withTx returns the log with the committed transaction, whose time the
// rows take.
func (a *acceptLog) withTx(tx *world.CommittedTx) *InvokeResult {
	a.out.Tx = tx
	return a.out
}

// engineAccept prepares the log of the accept methods that a transaction
// closure ran for moves of the engine's own (Change.Accept): one invocation
// whose root executions are the accept runs, since no method made the
// moves. A failed accept method sends its owner a diagnostic, added to the
// change's events so that it commits with them. It returns nil when no
// accept method ran.
func (e *Engine) engineAccept(w *world.World, ch *Change) (*acceptLog, error) {
	if ch.Accept == nil {
		return nil, nil
	}
	execs := ch.Accept.Executions(mech.VerdictCommitted)
	if len(execs) == 0 {
		return nil, nil
	}
	// Acceptor numbers its runs as callees of an execution 0 that stands
	// for the method making the move. The engine's own move has none, so
	// a run whose parent is 0 is a root here.
	for i := range execs {
		execs[i].Parent--
	}
	out := &InvokeResult{Result: &mech.Result{Executions: execs}, Invocation: e.cfg.NewID()}
	out.ExecutionIDs = make([]string, len(execs))
	for i := range execs {
		out.ExecutionIDs[i] = e.cfg.NewID()
	}
	if f := ch.Accept.Failure(); f != nil {
		execID := ""
		if f.Exec >= 0 && f.Exec < len(out.ExecutionIDs) {
			execID = out.ExecutionIDs[f.Exec]
		}
		evs, err := fizzleEvents(w, false, world.Nothing, world.Nothing, f, execID, world.Nothing)
		if err != nil {
			return nil, err
		}
		ch.Events = append(ch.Events, evs...)
	}
	return &acceptLog{out}, nil
}
