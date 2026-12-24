// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package interp

import (
	"container/heap"
	"context"
	"fmt"
	"sync"

	"github.com/fpl9000/nl-moo/internal/exec"
	"github.com/fpl9000/nl-moo/internal/world"
)

// Queue is the interpreter's priority queue (§14.3, §15.4). The provider's
// rate limits bound the whole world's throughput, so at most Limit requests
// are passed to the next interpreter at once, and the rest wait their turn:
// interactive invocations first, then hooks, then lint and @dryrun, then
// background agents, and within one priority in the order they arrived.
//
// The order is strict: a waiting interactive request always goes before a
// waiting hook, however long the hook has waited. Under sustained pressure
// that starves housekeeping, which §15.4 calls the right failure mode; the
// degradation of starved routine hooks to their mechanical fallbacks that
// §15.4 also describes belongs to the orchestrator (M10, M12), which can
// see how long a request has waited through its context's deadline.
//
// A request that is waiting when its context is cancelled leaves the queue
// at once and returns the context's error, having used no slot. A Queue is
// safe for use by many goroutines.
type Queue struct {
	next  exec.Interpreter
	limit int

	mu      sync.Mutex
	running int        // requests passed to next and not yet returned
	waiting waiterHeap // requests waiting for a slot
	arrived uint64     // arrival counter, for first-come order within a priority
}

// NewQueue returns a queue that passes at most limit requests at once to
// next. limit must be at least 1.
func NewQueue(next exec.Interpreter, limit int) *Queue {
	if limit < 1 {
		panic(fmt.Sprintf("interp: a queue's limit must be at least 1, not %d", limit))
	}
	return &Queue{next: next, limit: limit}
}

// QueueStats is a moment's view of a queue, for logs and tests.
type QueueStats struct {
	Running int // requests being served
	Waiting int // requests waiting for a slot
}

// Stats returns how many requests are being served and how many wait.
func (q *Queue) Stats() QueueStats {
	q.mu.Lock()
	defer q.mu.Unlock()
	return QueueStats{Running: q.running, Waiting: len(q.waiting)}
}

// Complete waits for a slot, in the order of the priority that ctx carries
// (exec.WithPriority), and then passes the request to the next interpreter.
func (q *Queue) Complete(ctx context.Context, p exec.SealedPrompt, tier world.CareLevel) (exec.Completion, error) {
	if err := q.acquire(ctx); err != nil {
		return exec.Completion{}, fmt.Errorf("interp: waiting for a turn: %w", err)
	}
	defer q.release()
	return q.next.Complete(ctx, p, tier)
}

// acquire takes a slot, waiting for one if none is free.
func (q *Queue) acquire(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	q.mu.Lock()
	// A free slot goes to a new request only when nobody is waiting, so a
	// newcomer never overtakes a request already in line.
	if q.running < q.limit && len(q.waiting) == 0 {
		q.running++
		q.mu.Unlock()
		return nil
	}
	w := &waiter{prio: exec.PriorityFrom(ctx), seq: q.arrived, ready: make(chan struct{})}
	q.arrived++
	heap.Push(&q.waiting, w)
	q.mu.Unlock()

	select {
	case <-w.ready:
		return nil
	case <-ctx.Done():
		q.mu.Lock()
		defer q.mu.Unlock()
		if w.granted {
			// The slot was handed over in the moment between the context
			// ending and this lock: pass it on rather than lose it.
			q.handOn()
		} else {
			heap.Remove(&q.waiting, w.index)
		}
		return ctx.Err()
	}
}

// release gives up a slot.
func (q *Queue) release() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.handOn()
}

// handOn gives the caller's slot to the first waiting request, or frees it
// if nobody waits. The running count does not change when a slot is handed
// over, because it passes from one request to the next. q.mu must be held.
func (q *Queue) handOn() {
	if len(q.waiting) == 0 {
		q.running--
		return
	}
	w := heap.Pop(&q.waiting).(*waiter)
	w.granted = true
	close(w.ready)
}

// waiter is one request waiting for a slot.
type waiter struct {
	prio    exec.Priority
	seq     uint64        // arrival order
	ready   chan struct{} // closed when the request is given a slot
	granted bool          // set, under the queue's lock, when it is
	index   int           // position in the heap, kept by the heap methods
}

// waiterHeap orders waiters by priority and then arrival; it implements
// heap.Interface, Go's binary heap, so that the next waiter is found in
// O(log n).
type waiterHeap []*waiter

func (h waiterHeap) Len() int { return len(h) }
func (h waiterHeap) Less(i, j int) bool {
	if h[i].prio != h[j].prio {
		return h[i].prio < h[j].prio
	}
	return h[i].seq < h[j].seq
}
func (h waiterHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].index, h[j].index = i, j
}
func (h *waiterHeap) Push(x any) {
	w := x.(*waiter)
	w.index = len(*h)
	*h = append(*h, w)
}
func (h *waiterHeap) Pop() any {
	old := *h
	n := len(old)
	w := old[n-1]
	old[n-1] = nil
	*h = old[:n-1]
	w.index = -1
	return w
}
