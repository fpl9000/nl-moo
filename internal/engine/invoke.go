// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package engine

// This file runs mechanical methods on the writer goroutine (§4.5,
// "Evaluation"): Invoke runs a whole call tree of rules against the live
// world (internal/mech) and commits the result in the same step, so no other
// write can come between what the tree read and what it commits, and a
// mechanical tree needs no freshness check.
//
// After the tree, the engine:
//
//   - commits its world and events when it succeeded;
//   - commits only the refusing execution's messages when a refusal
//     cancelled it (§8.6);
//   - when it failed, commits a small transaction of its own holding the
//     fizzle the typing player reads (the fizzle_msg of the object whose
//     method they invoked) and a diagnostic event to the owner of the
//     object whose method failed (§7.4, "What the player sees" and
//     "Diagnostics");
//   - logs every execution to the executions table with model
//     "mechanical" (§5; §4.5, open point 8);
//   - commits and logs nothing when the tree reached a natural-language
//     method, which the orchestrator of M8 is to rerun (§4.5, "Calls").

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	mrand "math/rand/v2"
	"time"

	"github.com/fpl9000/nl-moo/internal/contract"
	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/store"
	"github.com/fpl9000/nl-moo/internal/world"
)

// EventDiagnostic is the kind of a diagnostic event, addressed to the owner
// of an object whose method failed (§7.4, "Diagnostics"; §10).
const EventDiagnostic = "diagnostic"

// ModelMechanical is the model column of a mechanical execution (§5).
const ModelMechanical = "mechanical"

// InvokeRequest asks the engine to run a method. Its fields are those of
// mech.Request, less the world and the random source, which the engine
// supplies.
type InvokeRequest struct {
	This   world.ObjID
	Method string
	Caller world.ObjID
	Dobj   world.ObjID
	Iobj   world.ObjID
	Prep   *string
	Args   map[string]json.RawMessage
	// Definer is the object defining the method the parser chose, when it
	// is an ancestor of This (mech.Request.Definer); zero otherwise.
	Definer world.ObjID
	// Typed marks a command a player typed (§9.1): RunsAs: player then
	// takes effect, and a fizzle goes to Caller.
	Typed bool
	// Actor is recorded as each event's actor, usually the typing player.
	Actor world.ObjID
	// Fallback runs the NL root method's fallback rule instead of
	// reporting that it needs the interpreter (mech.Request.Fallback,
	// §4.3 "Fallback rules"). When there is no rule to run, the result's
	// status is mech.NoRule and nothing is committed or logged.
	Fallback bool
	// Invocation, when set, is the invocation ID the executions rows get,
	// so that a fallback's rows join the invocation whose NL execution
	// could not run; SeqBase is then the seq of the first of them. When
	// Invocation is empty the engine makes a new ID and seq starts at 0.
	Invocation string
	SeqBase    int64
}

// InvokeResult reports what Invoke did.
type InvokeResult struct {
	// Result is the call tree's outcome (mech.Result), whose Status says
	// whether it committed (Done), was refused, failed, or needs the
	// interpreter.
	*mech.Result
	// Invocation is the ID shared by the tree's executions rows, and
	// ExecutionIDs their IDs, in the order of Result.Executions. Both are
	// empty when the tree needs the interpreter, which logs nothing.
	Invocation   string
	ExecutionIDs []string
	// Tx is what was written: the tree's change, the refusal's messages,
	// or the fizzle and diagnostic. nil when nothing was written.
	Tx *world.CommittedTx
	// Snapshot is the published state afterwards.
	Snapshot *Snapshot

	seqBase int64 // the seq of the first executions row
}

// Invoke runs a method's call tree on the writer goroutine and commits the
// result, as the file comment describes. An error means the store failed;
// a tree that failed is a result, not an error.
func (e *Engine) Invoke(ctx context.Context, req InvokeRequest) (*InvokeResult, error) {
	v, err := e.submit(ctx, func() any {
		res, err := e.invoke(req)
		return invokeOutcome{res, err}
	})
	if err != nil {
		return nil, err
	}
	o := v.(invokeOutcome)
	return o.res, o.err
}

// Dispatch runs a typed command on the writer goroutine in one step: it
// calls resolve with the current world, and if resolve returns a request,
// invokes it there and then, as Invoke does, with no write in between. This
// is how the parser matches names "in the same step that starts the method"
// (§9.1, "When names are matched"), so two players typing "take lamp" at
// once cannot both reach the same lamp. A nil request means resolve
// answered the line itself, and Dispatch returns a nil result. resolve must
// not change the world, block, or call back into the engine.
func (e *Engine) Dispatch(ctx context.Context, resolve func(w *world.World) *InvokeRequest) (*InvokeResult, error) {
	v, err := e.submit(ctx, func() any {
		req, err := safeResolve(resolve, e.cur.Load().World)
		if err != nil || req == nil {
			return invokeOutcome{err: err}
		}
		res, err := e.invoke(*req)
		return invokeOutcome{res, err}
	})
	if err != nil {
		return nil, err
	}
	o := v.(invokeOutcome)
	return o.res, o.err
}

// safeResolve calls resolve, turning a panic into an error, so that a bug
// in the parser cannot stop the writer goroutine (as Do's runTx does).
func safeResolve(resolve func(w *world.World) *InvokeRequest, w *world.World) (req *InvokeRequest, err error) {
	defer func() {
		if r := recover(); r != nil {
			req, err = nil, fmt.Errorf("%w: %v", ErrPanic, r)
		}
	}()
	return resolve(w), nil
}

type invokeOutcome struct {
	res *InvokeResult
	err error
}

// invoke runs on the writer goroutine.
func (e *Engine) invoke(req InvokeRequest) (*InvokeResult, error) {
	cur := e.cur.Load()
	r := mech.Invoke(mech.Request{
		World: cur.World, This: req.This, Method: req.Method, Caller: req.Caller,
		Dobj: req.Dobj, Iobj: req.Iobj, Prep: req.Prep, Args: req.Args, Typed: req.Typed,
		Definer: req.Definer, Rand: e.cfg.Rand, Fallback: req.Fallback,
	})
	out := &InvokeResult{Result: r, Snapshot: cur}
	if r.Status == mech.NeedsInference || r.Status == mech.NoRule {
		return out, nil
	}
	out.Invocation = req.Invocation
	if out.Invocation == "" {
		out.Invocation = e.cfg.NewID()
	}
	out.seqBase = req.SeqBase
	out.ExecutionIDs = make([]string, len(r.Executions))
	for i := range r.Executions {
		out.ExecutionIDs[i] = e.cfg.NewID()
	}

	var next *world.World
	var events []world.Event
	var err error
	switch r.Status {
	case mech.Done:
		next = r.After
		events, err = segmentEvents(cur.World, next, segmentsOf(r.Segments), req.Actor)
	case mech.Refused:
		next = cur.World.Fork()
		events, err = segmentEvents(cur.World, next, segmentsOf(r.Segments), req.Actor)
	default: // mech.Failed
		next = cur.World.Fork()
		events, err = e.fizzle(cur.World, req, r, out)
	}
	if err != nil {
		return nil, err
	}
	res, err := e.commit(cur, next, Change{Events: events})
	if err != nil {
		return nil, err
	}
	out.Tx, out.Snapshot = res.Tx, res.Snapshot
	return out, e.logExecutions(out)
}

// segmentsOf converts the call tree's segments to the engine's.
func segmentsOf(segs []mech.Segment) []segment {
	out := make([]segment, len(segs))
	for i, s := range segs {
		out[i] = segment{this: s.This, effects: s.Effects, messages: s.Messages}
	}
	return out
}

// fizzle builds the events of a failed invocation: the fizzle the typing
// player reads, to that player alone, never to the room, and the diagnostic
// to the owner of the object whose method failed (§7.4). A tree that no
// player typed, such as a hook (M12), shows nothing to anyone but the owner.
func (e *Engine) fizzle(w *world.World, req InvokeRequest, r *mech.Result, out *InvokeResult) ([]world.Event, error) {
	execID := ""
	if f := r.Failure; f != nil && f.Exec >= 0 && f.Exec < len(out.ExecutionIDs) {
		execID = out.ExecutionIDs[f.Exec]
	}
	return fizzleEvents(w, req.Typed, req.Caller, req.This, r.Failure, execID, req.Actor)
}

// fizzleEvents builds a fizzle's events: when typed, the fizzle_msg of
// this, the object whose method the player invoked, to caller alone; and,
// when f is set, the diagnostic to the owner of the object whose method
// failed, naming the executions row execID (§7.4, "What the player sees"
// and "Diagnostics").
func fizzleEvents(w *world.World, typed bool, caller, this world.ObjID, f *mech.Failure, execID string, actor world.ObjID) ([]world.Event, error) {
	var events []world.Event
	add := func(kind string, recipient world.ObjID, payload map[string]any) error {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		events = append(events, world.Event{Kind: kind, Actor: actor, Room: world.Nothing, Recipient: recipient, Payload: b})
		return nil
	}
	if typed && isPlayer(w, caller) {
		text := mech.RenderFizzle(w, this, caller)
		if err := add(EventMessage, caller, map[string]any{"text": text}); err != nil {
			return nil, err
		}
	}
	if f != nil && isPlayer(w, f.Owner) {
		name := f.This.String()
		if o, ok := w.Object(f.This); ok {
			name = fmt.Sprintf("%s (%v)", o.Name, f.This)
		}
		text := fmt.Sprintf("%s on %s failed (%s", f.Method, name, f.Verdict)
		if execID != "" {
			text += ", execution " + execID
		}
		text += "): " + f.Detail
		err := add(EventDiagnostic, f.Owner, map[string]any{
			"object": f.This.String(), "method": f.Method, "verdict": f.Verdict,
			"execution": execID, "detail": f.Detail, "text": text,
		})
		if err != nil {
			return nil, err
		}
	}
	return events, nil
}

// NoticeRequest asks the engine to deliver what an invocation that
// committed nothing still owes its readers: a refusal's messages, or a
// fizzle and its diagnostic. The orchestrator (M9) uses it for the NL
// paths that end without a commit; a rule tree's refusals and failures
// are delivered by Invoke itself.
type NoticeRequest struct {
	// This is the object whose method produced Messages: the speaker of
	// their speech (§7.3). Messages are already resolved.
	This     world.ObjID
	Messages []contract.ResolvedMessage
	// Fizzle, when set, sends the fizzle_msg of FizzleThis, the object
	// whose method the player invoked, to Caller, if Typed (§7.4).
	Fizzle     bool
	Typed      bool
	Caller     world.ObjID
	FizzleThis world.ObjID
	// Diagnostic, when set, is the failure whose diagnostic goes to the
	// owner of its object, naming the executions row ExecID (§7.4).
	Diagnostic *mech.Failure
	ExecID     string
	// Actor is each event's actor, usually the typing player.
	Actor world.ObjID
}

// Notify commits a NoticeRequest's events in a small transaction of its own
// on the writer goroutine, as a failed invocation's diagnostic is (§7.4).
// It changes nothing in the world.
func (e *Engine) Notify(ctx context.Context, req NoticeRequest) (*Result, error) {
	v, err := e.submit(ctx, func() any {
		cur := e.cur.Load()
		next := cur.World.Fork()
		var events []world.Event
		if len(req.Messages) > 0 {
			evs, err := segmentEvents(cur.World, next, []segment{{this: req.This, messages: req.Messages}}, req.Actor)
			if err != nil {
				return outcome{err: err}
			}
			events = append(events, evs...)
		}
		if req.Fizzle || req.Diagnostic != nil {
			evs, err := fizzleEvents(cur.World, req.Fizzle && req.Typed, req.Caller, req.FizzleThis, req.Diagnostic, req.ExecID, req.Actor)
			if err != nil {
				return outcome{err: err}
			}
			events = append(events, evs...)
		}
		res, err := e.commit(cur, next, Change{Events: events})
		return outcome{res: res, err: err}
	})
	if err != nil {
		return nil, err
	}
	o := v.(outcome)
	return o.res, o.err
}

// NewID returns a new ID for an executions row or an invocation, from the
// engine's ID source (Config.NewID), so that the orchestrator's rows share
// the engine's determinism seam.
func (e *Engine) NewID() string { return e.cfg.NewID() }

// Rand returns one random draw from the engine's source (Config.Rand),
// uniform in [0, 1), for an NL method's server-supplied draws (§7.6).
func (e *Engine) Rand() float64 { return e.cfg.Rand() }

// Now returns the engine's clock (Config.Clock).
func (e *Engine) Now() time.Time { return e.cfg.Clock() }

// isPlayer reports whether id is a live player in w.
func isPlayer(w *world.World, id world.ObjID) bool {
	o, ok := w.Object(id)
	return ok && o.Flags.Has(world.FlagPlayer)
}

// logExecutions writes the tree's executions rows (§5), in call order, after
// the commit, so they carry its time.
func (e *Engine) logExecutions(out *InvokeResult) error {
	at := e.cfg.Clock()
	if out.Tx != nil {
		at = out.Tx.Time
	}
	for i, x := range out.Executions {
		parent := ""
		if x.Parent >= 0 {
			parent = out.ExecutionIDs[x.Parent]
		}
		effects := string(x.Effects)
		if effects == "" {
			effects = "[]"
		}
		rec := store.Execution{
			ID: out.ExecutionIDs[i], Invocation: out.Invocation, Parent: parent, Seq: out.seqBase + int64(i), Time: at,
			MethodObj: x.Definer, MethodName: x.Name, MethodVer: x.Version, Model: ModelMechanical,
			RawOutput: x.Raw, Effects: effects, Verdict: x.Verdict, Inputs: world.JSONValue(x.Inputs),
		}
		if err := e.cfg.Store.AppendExecution(e.ctx, rec); err != nil {
			return fmt.Errorf("engine: logging execution %d of invocation %s: %w", i, out.Invocation, err)
		}
	}
	return nil
}

// newUUID returns a random UUID, version 4, the default Config.NewID.
func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("engine: no randomness for an ID: %v", err))
	}
	b[6] = b[6]&0x0f | 0x40 // version 4
	b[8] = b[8]&0x3f | 0x80 // the RFC 4122 variant
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// defaultRand is the default Config.Rand.
func defaultRand() float64 { return mrand.Float64() }
