// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package contract

// This file is the validator for one execution of a call tree (§8.6).
//
// Validate checks a whole document at once and treats each callee as
// changing nothing. That is right for a document checked on its own, but in
// a call tree a callee runs between the runs of its caller: the caller's
// effects up to a call are checked and applied to the invocation's overlay,
// the callee runs against that overlay, and the caller goes on against the
// state the callee left (§8.6, §4.5 "Calls"). A mechanical rule also decides
// what comes after a call only once the call has returned, through the
// call's then branches, so its document does not exist in full until the
// whole execution has run.
//
// A Session therefore validates an execution one run at a time, with the
// same code Validate uses, so there is still one enforcement path (§7.4):
//
//	s, _ := NewSession(in)          // in.Doc is ignored
//	s.Run(effectsUpToACall)         // steps 2-4, applied to the overlay
//	s.Resume(calleeAfter)           // the callee changed the overlay
//	s.Messages(messagesHere)        // resolved against the state at the
//	                                // most recent sequence point
//	s.Run(moreEffects)
//	out := s.Finish("ok", nil, val) // the returned value, and the outcome
//
// Placeholders, the objects the execution has created and the counts of its
// CreateRules carry over from run to run, because they belong to the
// execution, not to one run.

import (
	"encoding/json"

	"github.com/fpl9000/nl-moo/internal/world"
)

// Session validates one execution run by run. It is not safe for
// concurrent use. After a Run or Messages call fails, the session is
// finished: Finish returns the failure.
type Session struct {
	v   *validation
	err error // the failure that ended the session, if any

	effects  int // effects checked so far, to number diagnostics
	messages int // messages checked so far
}

// NewSession starts validating an execution. in.Doc is ignored; the
// execution's effects and messages arrive through Run and Messages. It
// returns an error, and no session, if the input cannot be validated at
// all, such as when RunsAs and ActingAsPlayer disagree.
func NewSession(in Input) (*Session, *Outcome) {
	v := newValidation(in)
	if err := v.start(); err != nil {
		return nil, v.outcome(err)
	}
	return &Session{v: v}, nil
}

// State is the overlay as the execution has left it so far: the input state
// with every run checked so far applied, and the callees' changes as
// Resume reported them. A callee runs against it. The caller must not change
// it.
func (s *Session) State() *world.World { return s.v.scratch }

// View is the state at the most recent sequence point, with the objects that
// the current run's creates made: what the effects of the current run, and
// the messages given to Messages, are resolved against. The caller must not
// change it.
func (s *Session) View() *world.World { return s.v.view }

// Created maps each placeholder this execution has defined to the
// provisional number of its new object.
func (s *Session) Created() map[string]world.ObjID { return s.v.out.Created }

// Run checks one run of effects through steps 2 to 4 and applies it to the
// overlay. A run is the effects from one sequence point up to and including
// the next call: a call may appear only as its last effect. It returns the
// run's effects resolved, so that the caller can find the callee of a call
// at its end.
func (s *Session) Run(run []Effect) ([]ResolvedEffect, error) {
	if s.err != nil {
		return nil, s.err
	}
	for _, e := range run {
		if e.Op == OpCreate {
			if _, ok := s.v.ph[e.Ref]; ok {
				s.err = reject(RejectedParse, "effects: %s is defined by two creates in one execution", e.Ref)
				return nil, s.err
			}
		}
	}
	first := len(s.v.out.Effects)
	if err := s.v.runEffects(s.effects, run); err != nil {
		s.err = err
		return nil, err
	}
	s.effects += len(run)
	return s.v.out.Effects[first:], nil
}

// Resume tells the session that a callee changed the overlay: after is the
// world the callee left, a fork derived from State. It becomes the state at
// the new sequence point.
func (s *Session) Resume(after *world.World) {
	if s.err == nil {
		s.v.resume(after)
	}
}

// Messages checks messages against the state at the most recent sequence
// point (the View) and returns them resolved. A message addressed exactly
// to #-1 is dropped, as Validate drops it (§4.3).
func (s *Session) Messages(msgs []Message) ([]ResolvedMessage, error) {
	if s.err != nil {
		return nil, s.err
	}
	first := len(s.v.out.Messages)
	if err := s.v.messages(s.messages, msgs); err != nil {
		s.err = err
		return nil, err
	}
	s.messages += len(msgs)
	return s.v.out.Messages[first:], nil
}

// Finish checks the execution's result and returned value against the
// contract and returns its Outcome, or the failure that ended the session.
// A refusal may have no effects; a run checked before a refusal is a broken
// evaluator, and Finish reports it as a parse failure, as
// ParseEffectsDoc would for a document.
func (s *Session) Finish(result string, reason *string, value json.RawMessage) *Outcome {
	if s.err != nil {
		return s.v.outcome(s.err)
	}
	if result != ResultOK && result != ResultRefuse {
		return s.v.outcome(reject(RejectedParse, "result: want %q or %q, got %q", ResultOK, ResultRefuse, result))
	}
	if result == ResultRefuse && len(s.v.out.Effects) > 0 {
		return s.v.outcome(reject(RejectedParse, "a refusal has no effects (§7.3)"))
	}
	if err := s.v.checkReturn(result, value); err != nil {
		return s.v.outcome(err)
	}
	return s.v.outcome(nil)
}
