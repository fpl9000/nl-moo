// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package testkit

// Test doubles for the interpreter (plan section 4, "Testing the
// LLM-dependent parts deterministically"): the scripted interpreter, where
// each test states exactly what the "model" returns, and a fake clock.

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/fpl9000/nl-moo/internal/exec"
	"github.com/fpl9000/nl-moo/internal/world"
)

// Call is one request a scripted interpreter received.
type Call struct {
	Prompt   exec.SealedPrompt
	Tier     world.CareLevel
	Priority exec.Priority // from the request's context
}

// Reply is one scripted answer.
type Reply struct {
	// Text, Model, StopReason and Usage make up the Completion returned.
	// Model defaults to "scripted".
	Text       string
	Model      string
	StopReason string
	Usage      exec.Usage
	// Err, if set, is returned instead of a Completion.
	Err error
	// Wait, if not nil, makes Complete block until it is closed or the
	// request's context is done, which is how a test holds a request "in
	// flight" (to fill a queue, or to make one time out).
	Wait <-chan struct{}
}

// Scripted is an exec.Interpreter that returns what the test says, with no
// network. Each test states the exact effects document the "model" returns,
// which is how the validator's and orchestrator's pathological paths are
// exercised: a real model rarely produces the malformed or hostile documents
// the tests most need (plan section 4, layer 1).
//
// Replies are given either as a list, answered in order (Replies), or by a
// function of the call (Respond), which concurrent tests use because their
// calls arrive in no fixed order. A call with neither left fails the test's
// request with ErrScriptExhausted. Scripted is safe for use by many
// goroutines.
type Scripted struct {
	// Respond, if set, answers every call, and Replies is ignored.
	Respond func(Call) Reply
	// Started, if not nil, receives every call as it arrives, before it is
	// answered, so a test can see what is in flight. A test that sets it
	// must read from it, or make it big enough.
	Started chan Call

	mu      sync.Mutex
	replies []Reply
	calls   []Call
}

// ErrScriptExhausted is returned for a call made after every scripted reply
// has been used.
var ErrScriptExhausted = errors.New("testkit: the scripted interpreter has no reply left for this call")

// NewScripted returns a scripted interpreter that answers its calls with
// replies, in order.
func NewScripted(replies ...Reply) *Scripted {
	return &Scripted{replies: replies}
}

// Then appends replies to the script.
func (s *Scripted) Then(replies ...Reply) *Scripted {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replies = append(s.replies, replies...)
	return s
}

// Calls returns every call received so far, in the order they arrived.
func (s *Scripted) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Call(nil), s.calls...)
}

// Complete records the call and returns its scripted reply.
func (s *Scripted) Complete(ctx context.Context, p exec.SealedPrompt, tier world.CareLevel) (exec.Completion, error) {
	call := Call{Prompt: p, Tier: tier, Priority: exec.PriorityFrom(ctx)}
	s.mu.Lock()
	s.calls = append(s.calls, call)
	var r Reply
	var ok bool
	switch {
	case s.Respond != nil:
		r, ok = Reply{}, true
	case len(s.replies) > 0:
		r, ok = s.replies[0], true
		s.replies = s.replies[1:]
	}
	s.mu.Unlock()
	if s.Started != nil {
		s.Started <- call
	}
	if !ok {
		return exec.Completion{}, ErrScriptExhausted
	}
	if s.Respond != nil {
		r = s.Respond(call)
	}
	if r.Wait != nil {
		select {
		case <-r.Wait:
		case <-ctx.Done():
			return exec.Completion{}, fmt.Errorf("testkit: scripted call stopped: %w", ctx.Err())
		}
	}
	if r.Err != nil {
		return exec.Completion{}, r.Err
	}
	model := r.Model
	if model == "" {
		model = "scripted"
	}
	return exec.Completion{Text: r.Text, Model: model, StopReason: r.StopReason, Usage: r.Usage}, nil
}

var _ exec.Interpreter = (*Scripted)(nil)

// FakeClock is a clock for tests: it starts at a fixed time, moves only
// when Sleep or Advance moves it, and Sleep returns at once, so a retry
// schedule of several seconds runs in no time and every wait is recorded.
// It satisfies internal/interp's Clock.
type FakeClock struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

// NewFakeClock returns a fake clock reading at.
func NewFakeClock(at time.Time) *FakeClock { return &FakeClock{now: at} }

// Now returns the clock's time.
func (c *FakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Sleep records d, moves the clock forward by d and returns at once, or
// returns ctx's error if ctx is already done.
func (c *FakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	return nil
}

// Advance moves the clock forward by d without recording a sleep, as time
// spent on work would.
func (c *FakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// Sleeps returns every duration Sleep was asked to wait, in order.
func (c *FakeClock) Sleeps() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.sleeps...)
}
