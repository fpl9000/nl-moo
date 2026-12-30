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
	"fmt"
	"slices"

	"github.com/fpl9000/nl-moo/internal/contract"
	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/world"
)

// This file holds steps 5 and 6 of the validator pipeline (§7.4): the
// freshness check of §6 and the atomic commit of an effects document with
// its events (§10). Steps 1 to 4 are internal/contract's Validate, which
// CommitEffects runs twice: once against the snapshot the document was
// written from, off the writer goroutine, and again against the current
// world on the writer, just before committing.
//
// Running the validator again at commit is how the engine does three things
// at once. It applies the document to the current world rather than to the
// old snapshot, so other transactions that committed meanwhile are kept. It
// recounts the quota of each create (§7.3, check 3), and re-checks that a
// property added by a set_prop is not meanwhile defined on a descendant
// (§4.2), so two transactions cannot both use a last unit of quota or both
// define one name. And it is the "re-validate first" step of §6 when the
// read set is stale.

// Status says how CommitEffects ended.
type Status int

const (
	// StatusCommitted: the document's effects and messages were written to
	// the store, with their events, and published.
	StatusCommitted Status = iota + 1
	// StatusRejected: the validator rejected the document, against the
	// snapshot or at commit. The execution fizzles, and the object's owner
	// gets a diagnostic built from Outcome.Detail (§7.4).
	StatusRejected
	// StatusRefused: a method acting as the typing player tried something
	// the player may not do (§4.4). The player sees Outcome.Refusal.
	StatusRefused
	// StatusStale: the world changed under the execution in a way that
	// matters (§6, "Re-execute only on material conflict"). Nothing was
	// committed. The caller rebuilds the prompt from a fresh snapshot and
	// runs once more, or, if this was already that second run, fizzles
	// with an in-world message.
	StatusStale
)

func (s Status) String() string {
	switch s {
	case StatusCommitted:
		return "committed"
	case StatusRejected:
		return "rejected"
	case StatusRefused:
		return "refused"
	case StatusStale:
		return "stale"
	}
	return fmt.Sprintf("Status(%d)", int(s))
}

// EffectsRequest is an effects document to commit.
type EffectsRequest struct {
	// Input is what the validator needs (contract.Input). Its State is
	// ignored: CommitEffects validates against the snapshot of Reads and
	// then against the current world.
	Input contract.Input
	// Reads holds the stamps of everything the execution read, recorded
	// against the snapshot its prompt was built from (§6, step 1). It is
	// required; a mechanical rule evaluated on the writer has nothing to
	// go stale and passes an empty read set of the current snapshot.
	Reads *ReadSet
	// Actor is who caused the events, for their actor column (§5): usually
	// the player whose command started the invocation, or Nothing.
	Actor world.ObjID
	// RunAccept runs the destination's accept method before each move
	// into anything but #-1 (§4.3, "Refusing a move"), as the evaluator
	// does for a rule, with a fresh mech.Acceptor for each of the two
	// validations; Input.Accept is then ignored. The messages of an
	// accept that allowed a move are committed after the document's own,
	// and EffectsResult.Accept reports what the accept methods did. The
	// orchestrator sets it for every NL document (M9).
	RunAccept bool
	// Recheck, when set, runs on the writer goroutine against the current
	// world before the stamps are checked or the document validated again.
	// A non-nil outcome, whose verdict must be contract.Refused, ends the
	// request with StatusRefused and that outcome, and nothing is
	// committed. The orchestrator uses it to check that the objects a typed
	// command matched in the player's reach are still there (§9.1, "When
	// names are matched"), which the read set need not cover.
	Recheck func(w *world.World) *contract.Outcome
}

// EffectsResult is what CommitEffects decided.
type EffectsResult struct {
	Status Status
	// Outcome is the validator's verdict that decided the status: the one
	// against the snapshot when that failed, and otherwise the one against
	// the world at commit, whose Effects and Created hold the real object
	// numbers the commit assigned (§7.3).
	Outcome *contract.Outcome
	// Stale lists the reads that had changed by the time the writer
	// checked them, in order. It may be non-empty on a commit: the
	// document was re-validated against the current world and nothing
	// material had changed (§6, "Re-validate first").
	Stale []StampKey
	// Reason says why the status is StatusStale.
	Reason string
	// Tx is what was written; nil unless the status is StatusCommitted.
	Tx *world.CommittedTx
	// Snapshot is the published state the writer decided against, or the
	// one after the commit.
	Snapshot *Snapshot
	// Accept is the accept runner of the validation that decided the
	// status, when the request set RunAccept: its executions, for the
	// log, and its failure, when an accept method failed rather than
	// refused. nil otherwise.
	Accept *mech.Acceptor
}

// Revalidated reports whether the document was committed although its read
// set was stale.
func (r *EffectsResult) Revalidated() bool {
	return r.Status == StatusCommitted && len(r.Stale) > 0
}

// statusOf maps a validator verdict other than Accepted to a status.
func statusOf(v contract.Verdict) Status {
	if v == contract.Refused {
		return StatusRefused
	}
	return StatusRejected
}

// CommitEffects runs steps 2 to 6 of §7.4 on an effects document that an
// execution wrote from the snapshot of req.Reads:
//
//  1. It validates the document against that snapshot, on the calling
//     goroutine. A rejection or refusal there ends it, with no work for
//     the writer.
//  2. On the writer goroutine, it runs req.Recheck, when set, and then
//     checks the read set's stamps against the current world (step 5).
//  3. It validates the document again, against the current world.
//  4. If the read set is fresh and the document still passes, or the read
//     set is stale but nothing material changed (see material), it
//     commits the document's effects with their events in one store
//     transaction and publishes the result (step 6).
//
// When the second validation fails, the status is StatusStale if the read
// set had gone stale, since the world the execution saw has changed under
// it and a fresh run may do better, and otherwise the rejection or refusal
// itself: something that no stamp covers, such as the quota or a
// permission, changed meanwhile.
//
// The error is non-nil only when the engine could not decide: the store
// refused the commit, CheckInvariants failed, or the writer never started
// the request because ctx ended or the engine closed.
func (e *Engine) CommitEffects(ctx context.Context, req EffectsRequest) (*EffectsResult, error) {
	if req.Reads == nil {
		return nil, fmt.Errorf("engine: an effects request needs a read set")
	}
	snap := req.Reads.Snapshot()
	in := req.Input
	in.State = snap.World
	acc := e.acceptor(&in, req.RunAccept, snap.World)
	first := contract.Validate(in)
	if first.Verdict != contract.Accepted {
		return &EffectsResult{Status: statusOf(first.Verdict), Outcome: first, Snapshot: snap, Accept: acc}, nil
	}

	v, err := e.submit(ctx, func() any {
		cur := e.cur.Load()
		if req.Recheck != nil {
			if out := req.Recheck(cur.World); out != nil {
				return effectsOutcome{res: &EffectsResult{Status: StatusRefused, Outcome: out, Snapshot: cur}}
			}
		}
		r := &EffectsResult{Stale: cur.Stale(req.Reads), Snapshot: cur}
		in := req.Input
		in.State = cur.World
		r.Accept = e.acceptor(&in, req.RunAccept, cur.World)
		out := contract.Validate(in)
		r.Outcome = out
		if out.Verdict != contract.Accepted {
			if len(r.Stale) > 0 {
				r.Status = StatusStale
				r.Reason = "the document no longer passes against the current world: " + out.Detail
			} else {
				r.Status = statusOf(out.Verdict)
			}
			return effectsOutcome{res: r}
		}
		if why := material(first, out, r.Stale); why != "" {
			r.Status, r.Reason = StatusStale, why
			return effectsOutcome{res: r}
		}
		segs := []segment{{this: req.Input.Bindings.This, effects: out.Effects, messages: out.Messages}}
		if r.Accept != nil {
			segs = append(segs, segmentsOf(r.Accept.Segments())...)
		}
		events, err := segmentEvents(cur.World, out.After, segs, req.Actor)
		if err != nil {
			return effectsOutcome{err: err}
		}
		res, err := e.commit(cur, out.After, Change{Events: events})
		if err != nil {
			return effectsOutcome{err: err}
		}
		r.Status, r.Tx, r.Snapshot = StatusCommitted, res.Tx, res.Snapshot
		return effectsOutcome{res: r}
	})
	if err != nil {
		return nil, err
	}
	o := v.(effectsOutcome)
	return o.res, o.err
}

// acceptor sets in.Accept to a fresh accept runner for a validation
// against w, when run is set, and returns the runner; it returns nil and
// leaves in alone otherwise.
func (e *Engine) acceptor(in *contract.Input, run bool, w *world.World) *mech.Acceptor {
	if !run {
		return nil
	}
	acc := mech.NewAcceptor(w, e.cfg.Rand)
	in.Accept = acc.Func()
	return acc
}

type effectsOutcome struct {
	res *EffectsResult
	err error
}

// material decides whether a change to the world since the snapshot matters
// to a document that still passes the validator (§6, "Re-validate first"
// and "Re-execute only on material conflict"). first is the outcome
// against the snapshot, and now the outcome against the current world; both
// are Accepted. It returns why the change is material, or "" if it is not.
//
// The design defines a material change only by example ("the lamp the
// method read as present has been taken"), so this rule is the engine's
// own reading, recorded in docs/decisions.md for review. A change is
// material when either holds:
//
//   - The document means something different now: an effect or message
//     resolves to a different object, such as a move "to caller.location"
//     after the caller walked to another room. This is checked whether or
//     not the read set is stale, as a safety net for a read the execution
//     failed to record. Objects the document creates are compared by
//     placeholder, since their numbers are assigned at commit.
//   - A stale read is of an object the document acts on: the target of a
//     set_prop, move or call, a move's destination, or a create's parent.
//     The execution decided what to do to that object from what it read
//     of it, and what it read is no longer true, as when the lamp it read
//     as present has been taken.
//
// Any other stale read, such as the room's description read by a method
// that only lights its lamp, does not stop the commit: the document is
// committed unchanged, with no second inference, which §6 expects to
// resolve most conflicts.
func material(first, now *contract.Outcome, stale []StampKey) string {
	// Map first's provisional numbers for new objects to now's.
	renum := map[world.ObjID]world.ObjID{}
	for ref, id := range first.Created {
		renum[id] = now.Created[ref]
	}
	same := func(a, b world.ObjID) bool {
		if n, ok := renum[a]; ok {
			a = n
		}
		return a == b
	}
	if len(first.Effects) != len(now.Effects) || len(first.Messages) != len(now.Messages) {
		return "the document resolves to different effects against the current world"
	}
	for i, a := range first.Effects {
		b := now.Effects[i]
		if !same(a.Target, b.Target) || !same(a.Dest, b.Dest) || !same(a.Parent, b.Parent) || !same(a.Owner, b.Owner) {
			return fmt.Sprintf("effects[%d] (%s) resolves to different objects against the current world", i, a.Op)
		}
	}
	for i, a := range first.Messages {
		b := now.Messages[i]
		if !same(a.ScopeID, b.ScopeID) || len(a.ExcludeIDs) != len(b.ExcludeIDs) {
			return fmt.Sprintf("messages[%d] is heard by someone else against the current world", i)
		}
		for j := range a.ExcludeIDs {
			if !same(a.ExcludeIDs[j], b.ExcludeIDs[j]) {
				return fmt.Sprintf("messages[%d] excludes someone else against the current world", i)
			}
		}
	}

	acted := map[world.ObjID]bool{}
	for _, eff := range now.Effects {
		switch eff.Op {
		case contract.OpSetProp, contract.OpCall:
			acted[eff.Target] = true
		case contract.OpMove:
			acted[eff.Target] = true
			acted[eff.Dest] = true
		case contract.OpCreate:
			acted[eff.Parent] = true
		}
	}
	delete(acted, world.Nothing)
	for _, k := range stale {
		if acted[k.Obj] {
			return fmt.Sprintf("the execution read %v.%s, which has changed, and the document acts on %v", k.Obj, k.Name, k.Obj)
		}
	}
	return ""
}

// Event kinds that CommitEffects emits (§10). The vocabulary grows with
// the milestones: M6 adds connected and disconnected, M7 the building
// commands' kinds, and so on.
const (
	EventObjectCreated = "object_created"
	EventMoved         = "moved"
	EventPropSet       = "prop_set"
	EventMessage       = "message" // a message that is not speech
	EventSaid          = "said"
	EventEmoted        = "emoted"
)

// segment is what one stretch of one execution produced: its effects and
// messages, resolved, and the object whose method produced them, which is
// the "by" of its moves and the speaker of its speech. A document checked on
// its own is one segment; a call tree (M5) is a list of them in call order.
type segment struct {
	this     world.ObjID
	effects  []contract.ResolvedEffect
	messages []contract.ResolvedMessage
}

// segmentEvents builds the events of a committed document (§10), in order:
// one per effect that changes the world visibly, then the messages.
//
//   - create: object_created, with no audience, since the new object starts
//     nowhere (§10, "Event scope").
//   - move: moved, with the object, where it came from, where it went, and
//     by, the object whose method made the move (§4.3), heard in the
//     destination, or in the place it left when it went nowhere.
//   - set_prop: prop_set, only when the property is readable by anyone
//     (its r bit, or name and aliases, which anyone may read), heard in
//     the object itself if it is a room and otherwise in its location.
//   - a call emits nothing here: the callee's own effects do, from M5.
//   - a message to a player: one row with that player as recipient.
//   - any other message: one row heard in its scope, of kind said or
//     emoted for speech (§7.3, "Speech") and message otherwise, whose
//     payload lists the excluded players and the readers of personal
//     texts, plus one recipient row for each personal text.
//
// Events carry no time; the commit gives them its own.
//
// It takes a list of segments in call order, each segment's effects and
// then its messages. base is the world before the first segment and after
// the world after the last; a refusal's segments hold messages only, and
// after is base.
func segmentEvents(base, after *world.World, segs []segment, actor world.ObjID) ([]world.Event, error) {
	var events []world.Event
	add := func(kind string, room, recipient world.ObjID, payload map[string]any) error {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		events = append(events, world.Event{Kind: kind, Actor: actor, Room: room, Recipient: recipient, Payload: b})
		return nil
	}
	// where tracks each object's location as the effects apply in order,
	// so a move's "from" is where the object was just before it.
	where := map[world.ObjID]world.ObjID{}
	locOf := func(id world.ObjID) world.ObjID {
		if l, ok := where[id]; ok {
			return l
		}
		if o, ok := base.Object(id); ok {
			return o.Location
		}
		return world.Nothing // a new object starts nowhere
	}

	for _, sg := range segs {
		this := sg.this
		if err := addEffects(sg.effects, this, add, locOf, where, after); err != nil {
			return nil, err
		}
		if err := addMessages(sg.messages, this, add, after); err != nil {
			return nil, err
		}
	}
	return events, nil
}

// addEffects adds the events of a segment's effects.
func addEffects(effects []contract.ResolvedEffect, this world.ObjID, add func(string, world.ObjID, world.ObjID, map[string]any) error,
	locOf func(world.ObjID) world.ObjID, where map[world.ObjID]world.ObjID, after *world.World) error {
	for _, eff := range effects {
		var err error
		switch eff.Op {
		case contract.OpCreate:
			err = add(EventObjectCreated, world.Nothing, world.Nothing, map[string]any{
				"object": eff.NewID.String(), "parent": eff.Parent.String(),
				"owner": eff.Owner.String(), "name": eff.Name,
			})
		case contract.OpMove:
			from := locOf(eff.Target)
			where[eff.Target] = eff.Dest
			room := eff.Dest
			if room == world.Nothing {
				room = from
			}
			err = add(EventMoved, room, world.Nothing, map[string]any{
				"object": eff.Target.String(), "from": from.String(),
				"to": eff.Dest.String(), "by": this.String(),
			})
		case contract.OpSetProp:
			if !readable(after, eff.Target, eff.Prop) {
				continue // secret state changes emit nothing (§10)
			}
			room := locOf(eff.Target)
			if o, ok := after.Object(eff.Target); ok && o.Flags.Has(world.FlagRoom) {
				room = eff.Target
			}
			err = add(EventPropSet, room, world.Nothing, map[string]any{
				"object": eff.Target.String(), "prop": eff.Prop, "value": json.RawMessage(eff.Value),
			})
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// addMessages adds the events of a segment's messages.
func addMessages(msgs []contract.ResolvedMessage, this world.ObjID, add func(string, world.ObjID, world.ObjID, map[string]any) error,
	after *world.World) error {
	for _, m := range msgs {
		kind := EventMessage
		switch m.Kind {
		case "say":
			kind = EventSaid
		case "emote":
			kind = EventEmoted
		}
		scope, _ := after.Object(m.ScopeID)
		if scope != nil && scope.Flags.Has(world.FlagPlayer) {
			text := m.Text
			if p, ok := m.Personal[m.ScopeID.String()]; ok {
				text = p
			}
			if err := add(kind, world.Nothing, m.ScopeID, map[string]any{"text": text}); err != nil {
				return err
			}
			continue
		}
		readers := slices.Sorted(func(yield func(string) bool) {
			for k := range m.Personal {
				if !yield(k) {
					return
				}
			}
		})
		exclude := make([]string, 0, len(m.ExcludeIDs))
		for _, id := range m.ExcludeIDs {
			exclude = append(exclude, id.String())
		}
		payload := map[string]any{"text": m.Text, "exclude": exclude, "personal": readers}
		if kind != EventMessage {
			payload["speaker"] = this.String()
			payload["kind"] = m.Kind
			payload["words"] = m.Words
		}
		if err := add(kind, m.ScopeID, world.Nothing, payload); err != nil {
			return err
		}
		for _, k := range readers {
			id, err := world.ParseObjID(k)
			if err != nil {
				return err
			}
			if err := add(kind, world.Nothing, id, map[string]any{"text": m.Personal[k]}); err != nil {
				return err
			}
		}
	}
	return nil
}

// readable reports whether anyone may read property name of obj in w: name
// and aliases always, and otherwise when the slot a read finds has the r
// bit (§4.4).
func readable(w *world.World, obj world.ObjID, name string) bool {
	if name == FieldName || name == FieldAliases {
		return true
	}
	p, _, err := w.LookupProp(obj, name)
	return err == nil && p.Perms&world.PropRead != 0
}
