// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package interp_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/fpl9000/nl-moo/internal/exec"
	"github.com/fpl9000/nl-moo/internal/interp"
	"github.com/fpl9000/nl-moo/internal/testkit"
	"github.com/fpl9000/nl-moo/internal/world"
)

// prompt returns a one-block prompt whose text names it.
func prompt(name string) exec.SealedPrompt {
	return exec.SealedPrompt{User: []exec.Block{{Text: name}}}
}

// gated is a scripted interpreter whose every call waits until the test
// releases it by name, and reports each call as it starts.
type gated struct {
	*testkit.Scripted
	mu    sync.Mutex
	gates map[string]chan struct{}
}

func newGated() *gated {
	g := &gated{gates: map[string]chan struct{}{}}
	g.Scripted = &testkit.Scripted{Started: make(chan testkit.Call, 100)}
	g.Respond = func(c testkit.Call) testkit.Reply {
		return testkit.Reply{Text: "done " + c.Prompt.User[0].Text, Wait: g.gate(c.Prompt.User[0].Text)}
	}
	return g
}

func (g *gated) gate(name string) chan struct{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.gates[name] == nil {
		g.gates[name] = make(chan struct{})
	}
	return g.gates[name]
}

func (g *gated) release(name string) { close(g.gate(name)) }

// started waits for the next call to reach the scripted interpreter and
// returns its prompt's name.
func (g *gated) started(t *testing.T) string {
	t.Helper()
	select {
	case c := <-g.Started:
		return c.Prompt.User[0].Text
	case <-time.After(5 * time.Second):
		t.Fatal("no call started")
		return ""
	}
}

// noneStarted checks that no further call has reached the interpreter.
func (g *gated) noneStarted(t *testing.T) {
	t.Helper()
	select {
	case c := <-g.Started:
		t.Fatalf("%q started while the queue was full", c.Prompt.User[0].Text)
	case <-time.After(20 * time.Millisecond):
	}
}

// waitFor polls until the queue has want requests waiting.
func waitFor(t *testing.T, q *interp.Queue, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for q.Stats().Waiting != want {
		if time.Now().After(deadline) {
			t.Fatalf("waiting = %d, want %d", q.Stats().Waiting, want)
		}
		time.Sleep(time.Millisecond)
	}
}

// result is what one request returned.
type result struct {
	name string
	comp exec.Completion
	err  error
}

// send starts a request of the given priority in its own goroutine.
func send(ctx context.Context, q *interp.Queue, name string, p exec.Priority, out chan<- result) {
	go func() {
		c, err := q.Complete(exec.WithPriority(ctx, p), prompt(name), world.CareNormal)
		out <- result{name, c, err}
	}()
}

// The queue lets at most its limit through at once, and serves waiting
// requests by priority (§15.4) and, within a priority, in arrival order.
func TestQueueOrderAndLimit(t *testing.T) {
	ctx := context.Background()
	g := newGated()
	q := interp.NewQueue(g, 2)
	out := make(chan result, 10)

	send(ctx, q, "a", exec.PriorityBackground, out)
	send(ctx, q, "b", exec.PriorityBackground, out)
	first := map[string]bool{g.started(t): true, g.started(t): true}
	if !first["a"] || !first["b"] {
		t.Fatalf("first two started: %v", first)
	}
	if s := q.Stats(); s.Running != 2 || s.Waiting != 0 {
		t.Fatalf("stats %+v", s)
	}

	// Six more arrive while both slots are taken, one at a time so that
	// their arrival order is known.
	order := []struct {
		name string
		prio exec.Priority
	}{
		{"bg1", exec.PriorityBackground}, {"lint1", exec.PriorityLint}, {"hook1", exec.PriorityHook},
		{"play1", exec.PriorityInteractive}, {"hook2", exec.PriorityHook}, {"play2", exec.PriorityInteractive},
	}
	for i, r := range order {
		send(ctx, q, r.name, r.prio, out)
		waitFor(t, q, i+1)
	}
	g.noneStarted(t)

	// Each finished request hands its slot to the most urgent waiter.
	want := []string{"play1", "play2", "hook1", "hook2", "lint1", "bg1"}
	g.release("a")
	for i, w := range want {
		if got := g.started(t); got != w {
			t.Fatalf("start %d: got %q, want %q", i, got, w)
		}
		g.noneStarted(t) // still only two at a time
		g.release(w)
	}
	g.release("b")
	for range 8 {
		r := <-out
		if r.err != nil || r.comp.Text != "done "+r.name {
			t.Errorf("%s: %q, %v", r.name, r.comp.Text, r.err)
		}
	}
	if s := q.Stats(); s.Running != 0 || s.Waiting != 0 {
		t.Errorf("stats after %+v", s)
	}
	// A request with no priority in its context counts as interactive.
	if p := exec.PriorityFrom(ctx); p != exec.PriorityInteractive {
		t.Errorf("default priority %v", p)
	}
}

// A request whose context ends while it waits leaves the queue without
// taking a slot, and the requests behind it are not held up.
func TestQueueCancelWhileWaiting(t *testing.T) {
	g := newGated()
	q := interp.NewQueue(g, 1)
	out := make(chan result, 10)
	ctx := context.Background()

	send(ctx, q, "busy", exec.PriorityInteractive, out)
	g.started(t)
	cctx, cancel := context.WithCancel(ctx)
	send(cctx, q, "gives-up", exec.PriorityInteractive, out)
	waitFor(t, q, 1)
	send(ctx, q, "later", exec.PriorityHook, out)
	waitFor(t, q, 2)

	cancel()
	r := <-out
	if r.name != "gives-up" || !errors.Is(r.err, context.Canceled) {
		t.Fatalf("cancelled request returned %+v", r)
	}
	waitFor(t, q, 1)
	g.release("busy")
	if got := g.started(t); got != "later" {
		t.Fatalf("after the cancel, %q started", got)
	}
	g.release("later")
	<-out
	<-out
	for _, c := range g.Calls() {
		if c.Prompt.User[0].Text == "gives-up" {
			t.Error("the cancelled request reached the interpreter")
		}
	}
	if s := q.Stats(); s.Running != 0 || s.Waiting != 0 {
		t.Errorf("stats %+v", s)
	}
}

// A request already past its deadline never waits, and one that times out
// while being served returns the context's error.
func TestQueueDeadlines(t *testing.T) {
	g := newGated()
	q := interp.NewQueue(g, 1)
	done, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := q.Complete(done, prompt("x"), world.CareNormal); !errors.Is(err, context.Canceled) {
		t.Errorf("done context: %v", err)
	}
	short, cancel2 := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel2()
	_, err := q.Complete(short, prompt("slow"), world.CareNormal)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("slow call: %v", err)
	}
	if s := q.Stats(); s.Running != 0 {
		t.Errorf("a timed-out call kept its slot: %+v", s)
	}
}

// Many goroutines at once never see more than the limit in flight; run
// with -race, this also checks the queue's locking.
func TestQueueUnderLoad(t *testing.T) {
	const limit, n = 3, 200
	var mu sync.Mutex
	inFlight, peak := 0, 0
	s := &testkit.Scripted{Respond: func(c testkit.Call) testkit.Reply {
		mu.Lock()
		inFlight++
		peak = max(peak, inFlight)
		mu.Unlock()
		time.Sleep(100 * time.Microsecond)
		mu.Lock()
		inFlight--
		mu.Unlock()
		return testkit.Reply{Text: "ok"}
	}}
	q := interp.NewQueue(s, limit)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := exec.WithPriority(context.Background(), exec.Priority(i%4))
			if _, err := q.Complete(ctx, prompt(fmt.Sprint(i)), world.CareRoutine); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if peak > limit || peak == 0 {
		t.Errorf("peak concurrency %d with limit %d", peak, limit)
	}
	if len(s.Calls()) != n {
		t.Errorf("%d calls", len(s.Calls()))
	}
}
