// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package interp

import (
	"sort"
	"sync"

	"github.com/fpl9000/nl-moo/internal/exec"
)

// Accounting keeps running token totals per model since the server started
// (§3.1, "token accounting"). Each inference's own counts also go into its
// executions row (exec.LogNL), which is the durable record; these totals
// are for the operator's log and for checking that prompt caching engages
// (plan section 6), which shows as CacheReadTokens growing. Budgets are
// counted in inferences, not tokens, and are M10's (§12.5). An Accounting
// is safe for use by many goroutines.
type Accounting struct {
	mu     sync.Mutex
	models map[string]*ModelTotals
}

// ModelTotals are one model's totals.
type ModelTotals struct {
	Model  string     // the model ID
	Calls  int64      // inferences answered
	Errors int64      // attempts that failed, retried or not
	Usage  exec.Usage // tokens of the answered inferences
}

// NewAccounting returns empty totals.
func NewAccounting() *Accounting {
	return &Accounting{models: map[string]*ModelTotals{}}
}

func (a *Accounting) entry(model string) *ModelTotals {
	t := a.models[model]
	if t == nil {
		t = &ModelTotals{Model: model}
		a.models[model] = t
	}
	return t
}

// add counts one answered inference.
func (a *Accounting) add(model string, u exec.Usage) {
	a.mu.Lock()
	defer a.mu.Unlock()
	t := a.entry(model)
	t.Calls++
	t.Usage = t.Usage.Add(u)
}

// fail counts one failed attempt.
func (a *Accounting) fail(model string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.entry(model).Errors++
}

// Totals returns a copy of every model's totals, ordered by model ID.
func (a *Accounting) Totals() []ModelTotals {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]ModelTotals, 0, len(a.models))
	for _, t := range a.models {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Model < out[j].Model })
	return out
}
