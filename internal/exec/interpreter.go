// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package exec

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/fpl9000/nl-moo/internal/world"
)

// Interpreter abstracts "a model that can complete a sealed prompt" (§14.2).
// It is the only way any part of the server reaches a model. Three
// implementations exist: internal/interp's client for the Anthropic API,
// wrapped in its priority queue; internal/testkit's scripted interpreter,
// which returns whatever each test says; and internal/testkit's replaying
// interpreter, which serves responses recorded earlier from the real model.
//
// Complete must honor ctx: when ctx is cancelled or its deadline passes,
// whether the request is still waiting its turn or already sent, Complete
// returns promptly with an error that wraps ctx.Err(). The tier is the care
// level of the method being run (§7.5), which selects the model.
type Interpreter interface {
	Complete(ctx context.Context, p SealedPrompt, tier world.CareLevel) (Completion, error)
}

// Block is one piece of text in a sealed prompt.
type Block struct {
	// Text is sent exactly as written.
	Text string
	// CacheBreak marks the end of a prefix worth caching on the provider's
	// side (§15.3): everything up to and including this block is sent with
	// a cache breakpoint. It changes cost, never the model's answer, so it
	// is not part of the prompt's Key. The API allows four breakpoints in a
	// request; Validate refuses more.
	CacheBreak bool
}

// SealedPrompt is everything one inference is asked (§7.7). The prompt is
// sent as the System blocks followed by one user message made of the User
// blocks, in order. §15.3 asks that everything stable come before
// everything variable, so that the provider's prompt cache can reuse the
// prefix: the fixed executor instructions go in System, then the method
// body and contract, and the snapshot, bindings and random draws last. M9's
// prompt.go is the one place that fills one in for a real method.
type SealedPrompt struct {
	// Template is the version of the template that built the prompt,
	// recorded in executions.prompt_tmpl so that a past prompt can be
	// rebuilt (§5). It is not sent to the model and is not part of Key.
	Template string
	// System holds the system prompt's blocks.
	System []Block
	// User holds the blocks of the one user message. At least one block
	// must hold text.
	User []Block
	// MaxTokens caps the tokens the model may produce, thinking included.
	// Zero means DefaultMaxTokens.
	MaxTokens int
}

// DefaultMaxTokens is the output cap of a prompt that sets none. An effects
// document is small, but the current models think before answering, and
// their thinking counts against the cap, so it is generous; the cap bounds
// what one runaway inference can cost, not what a normal one does.
const DefaultMaxTokens = 16000

// maxCacheBreaks is the most cache breakpoints the API accepts in one
// request.
const maxCacheBreaks = 4

// OutputCap returns the prompt's MaxTokens, or DefaultMaxTokens if it is 0.
func (p SealedPrompt) OutputCap() int {
	if p.MaxTokens > 0 {
		return p.MaxTokens
	}
	return DefaultMaxTokens
}

// Validate reports whether the prompt can be sent: it has some user text,
// no negative cap, and no more cache breakpoints than the API allows.
func (p SealedPrompt) Validate() error {
	if p.MaxTokens < 0 {
		return fmt.Errorf("exec: a sealed prompt's MaxTokens may not be negative (%d)", p.MaxTokens)
	}
	hasText := false
	for _, b := range p.User {
		if b.Text != "" {
			hasText = true
		}
	}
	if !hasText {
		return errors.New("exec: a sealed prompt needs some user text")
	}
	breaks := 0
	for _, b := range append(append([]Block(nil), p.System...), p.User...) {
		if b.CacheBreak {
			breaks++
		}
	}
	if breaks > maxCacheBreaks {
		return fmt.Errorf("exec: a sealed prompt has %d cache breakpoints; the API allows %d", breaks, maxCacheBreaks)
	}
	return nil
}

// keyForm is the form a prompt is hashed in by Key. Its fields are fixed
// and in a fixed order, so encoding/json writes the same bytes for the same
// prompt on every platform and in every Go release (encoding/json's output
// for a struct of strings, ints and slices is specified, and stable).
type keyForm struct {
	Form      string   `json:"form"`
	Tier      string   `json:"tier"`
	System    []string `json:"system"`
	User      []string `json:"user"`
	MaxTokens int      `json:"max_tokens"`
}

// Key returns the SHA-256 hash, in lower-case hex, of the tier and every
// byte of the prompt that is sent and could change the model's answer: the
// text of each block, which list it is in, and the output cap. It leaves
// out the template version (a name, not sent) and the cache breakpoints
// (which change cost, not the answer). The replaying interpreter finds a
// recorded response by this key (plan section 4, "Recorded cassettes").
func (p SealedPrompt) Key(tier world.CareLevel) string {
	k := keyForm{Form: "nl-moo sealed prompt 1", Tier: string(tier), System: []string{}, User: []string{}, MaxTokens: p.OutputCap()}
	for _, b := range p.System {
		k.System = append(k.System, b.Text)
	}
	for _, b := range p.User {
		k.User = append(k.User, b.Text)
	}
	raw, err := json.Marshal(k)
	if err != nil {
		// Marshalling strings and ints cannot fail.
		panic(fmt.Sprintf("exec: hashing a sealed prompt: %v", err))
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Text returns the prompt as one readable string, for logs, cassettes and
// tests: the system blocks and then the user blocks, each block separated
// from the next by a blank line, under a header line for each part.
func (p SealedPrompt) Text() string {
	out := ""
	part := func(name string, blocks []Block) {
		if len(blocks) == 0 {
			return
		}
		out += "[" + name + "]\n"
		for i, b := range blocks {
			if i > 0 {
				out += "\n"
			}
			out += b.Text + "\n"
		}
	}
	part("system", p.System)
	part("user", p.User)
	return out
}

// Usage counts the tokens of one inference, as the provider reports them.
type Usage struct {
	// InputTokens are the prompt tokens neither read from nor written to
	// the provider's cache.
	InputTokens int64 `json:"input_tokens"`
	// CacheReadTokens are prompt tokens served from the cache (§15.3).
	CacheReadTokens int64 `json:"cache_read_tokens"`
	// CacheWriteTokens are prompt tokens written to the cache.
	CacheWriteTokens int64 `json:"cache_write_tokens"`
	// OutputTokens are every token the model produced, thinking included.
	OutputTokens int64 `json:"output_tokens"`
}

// PromptTokens returns every prompt token, cached or not. It is what an
// executions row records as in_tokens, because the table has one column for
// input (§5); the split by cache stays in the interpreter's accounting.
func (u Usage) PromptTokens() int64 {
	return u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens
}

// Add returns the sum of u and v.
func (u Usage) Add(v Usage) Usage {
	return Usage{
		InputTokens:      u.InputTokens + v.InputTokens,
		CacheReadTokens:  u.CacheReadTokens + v.CacheReadTokens,
		CacheWriteTokens: u.CacheWriteTokens + v.CacheWriteTokens,
		OutputTokens:     u.OutputTokens + v.OutputTokens,
	}
}

// Completion is what an interpreter returns for one sealed prompt.
type Completion struct {
	// Text is the model's answer verbatim: every text block of the
	// response, joined in order. It is what executions.raw_output records
	// and what the validator's first step parses (§7.4). Thinking is not
	// part of it.
	Text string
	// Model is the ID of the model that answered, as the provider reported
	// it, which executions.model records.
	Model string
	// StopReason is why the model stopped, as the provider reported it,
	// such as "end_turn", "max_tokens" or "refusal". A refusal or a cut-off
	// answer is still a Completion, not an error; the orchestrator (M9)
	// decides what it means, usually a document that fails to parse.
	StopReason string
	// Usage counts the inference's tokens.
	Usage Usage
	// Latency is how long the inference took, from sending the first
	// attempt to receiving the answer, retries included and time spent
	// waiting in the queue excluded.
	Latency time.Duration
}

// Priority orders requests in the interpreter's queue (§15.4): under
// pressure, players are served first and housekeeping waits. Lower values
// are served first.
type Priority int

// The priorities of §15.4, most urgent first.
const (
	// PriorityInteractive is an NL invocation a player is waiting for. It
	// is the zero value, so a request that names no priority is treated as
	// one a player is waiting for.
	PriorityInteractive Priority = iota
	// PriorityHook is a hook's execution (§4.3).
	PriorityHook
	// PriorityLint is lint and @dryrun (§12.2, §12.4).
	PriorityLint
	// PriorityBackground is a background agent's work (§11.2).
	PriorityBackground
)

// String names the priority, for logs.
func (p Priority) String() string {
	switch p {
	case PriorityInteractive:
		return "interactive"
	case PriorityHook:
		return "hook"
	case PriorityLint:
		return "lint"
	case PriorityBackground:
		return "background"
	}
	return fmt.Sprintf("priority(%d)", int(p))
}

// priorityKey is the context key under which WithPriority stores a
// priority. An unexported type keeps other packages' keys from colliding.
type priorityKey struct{}

// WithPriority returns a context that carries p, for an interpreter's queue
// to read. The priority travels in the context, as a deadline does, so that
// Complete keeps §14.2's signature and every layer between the orchestrator
// and the queue passes it along without knowing about it.
func WithPriority(ctx context.Context, p Priority) context.Context {
	return context.WithValue(ctx, priorityKey{}, p)
}

// PriorityFrom returns the priority ctx carries, or PriorityInteractive if
// it carries none.
func PriorityFrom(ctx context.Context) Priority {
	if p, ok := ctx.Value(priorityKey{}).(Priority); ok {
		return p
	}
	return PriorityInteractive
}
