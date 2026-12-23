// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package interp

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/fpl9000/nl-moo/internal/config"
	"github.com/fpl9000/nl-moo/internal/exec"
	"github.com/fpl9000/nl-moo/internal/world"
)

// Sender makes one attempt to complete a prompt with a named model. It does
// not retry; Client does. The Anthropic API's Sender is in anthropic.go, and
// tests supply their own.
type Sender interface {
	Send(ctx context.Context, model string, p exec.SealedPrompt) (exec.Completion, error)
}

// APIError is a failed attempt, in the terms Client needs to decide whether
// to try again. Senders return it, wrapped or not, for every failure that
// is not the context's own.
type APIError struct {
	// Status is the HTTP status the API answered with, or 0 if no answer
	// came (a connection that failed or was cut off).
	Status int
	// RetryAfter is how long the API asked the client to wait before
	// trying again (its retry-after header), or 0 if it did not say.
	RetryAfter time.Duration
	// Message describes the failure. It never holds the API key: senders
	// build it from the status and the API's own error text.
	Message string
}

func (e *APIError) Error() string {
	if e.Status == 0 {
		return "interp: no answer from the API: " + e.Message
	}
	return fmt.Sprintf("interp: the API answered %d: %s", e.Status, e.Message)
}

// Retryable reports whether trying again could help: no answer at all, a
// request timeout (408), a conflict (409), a rate limit (429), an overloaded
// API (529), or a server error (500 and up). A 400 or 401, say, will fail
// the same way every time.
func (e *APIError) Retryable() bool {
	switch {
	case e.Status == 0, e.Status == 408, e.Status == 409, e.Status == 429, e.Status >= 500:
		return true
	}
	return false
}

// The retry schedule. A request is tried at most maxAttempts times; before
// attempt n+1 the client waits baseBackoff doubled n-1 times (1 s, then
// 2 s), or what the API's retry-after header asks, up to maxBackoff. It
// never waits past the context's deadline: if the next attempt could not
// start before the deadline, the last error is returned at once, so the
// orchestrator can run the method's fallback rule (§4.3) without waiting
// for nothing.
const (
	maxAttempts = 3
	baseBackoff = time.Second
	maxBackoff  = 30 * time.Second
)

// Client completes prompts with the model configured for each care level
// (§7.5), retrying failures that are worth retrying and counting tokens. It
// is safe for use by many goroutines. Its concurrency is limited by the
// Queue in front of it, not by the client itself.
type Client struct {
	models  config.Models
	send    Sender
	clock   Clock
	account *Accounting
}

// NewClient returns a client that sends through s with the given models.
// clock may be nil for the wall clock; account may be nil for a new,
// empty Accounting.
func NewClient(models config.Models, s Sender, clock Clock, account *Accounting) *Client {
	if clock == nil {
		clock = RealClock{}
	}
	if account == nil {
		account = NewAccounting()
	}
	return &Client{models: models, send: s, clock: clock, account: account}
}

// Accounting returns the client's token accounting.
func (c *Client) Accounting() *Accounting { return c.account }

// ModelFor returns the model that serves a care level.
func (c *Client) ModelFor(tier world.CareLevel) (string, error) {
	m, ok := c.models.For(string(tier))
	if !ok {
		return "", fmt.Errorf("interp: no care level %q (want routine, normal or high)", tier)
	}
	return m, nil
}

// Complete sends p to the model for tier, retrying as the schedule above
// says, and returns the first answer. Every answer the API gives counts in
// the accounting, and every failed attempt counts as an error.
func (c *Client) Complete(ctx context.Context, p exec.SealedPrompt, tier world.CareLevel) (exec.Completion, error) {
	model, err := c.ModelFor(tier)
	if err != nil {
		return exec.Completion{}, err
	}
	if err := p.Validate(); err != nil {
		return exec.Completion{}, err
	}
	start := c.clock.Now()
	var last error
	for attempt := 1; ; attempt++ {
		comp, err := c.send.Send(ctx, model, p)
		if err == nil {
			comp.Latency = c.clock.Now().Sub(start)
			if comp.Model == "" {
				comp.Model = model
			}
			c.account.add(model, comp.Usage)
			return comp, nil
		}
		// A cancelled or expired context is the caller's decision, not the
		// API's failure, and is reported as such.
		if ctxErr := ctx.Err(); ctxErr != nil {
			return exec.Completion{}, fmt.Errorf("interp: %s request stopped: %w", tier, ctxErr)
		}
		c.account.fail(model)
		last = err
		var apiErr *APIError
		if !errors.As(err, &apiErr) || !apiErr.Retryable() || attempt == maxAttempts {
			break
		}
		wait := backoff(attempt, apiErr.RetryAfter)
		if dl, ok := ctx.Deadline(); ok && c.clock.Now().Add(wait).After(dl) {
			break
		}
		if err := c.clock.Sleep(ctx, wait); err != nil {
			return exec.Completion{}, fmt.Errorf("interp: %s request stopped while waiting to retry: %w", tier, err)
		}
	}
	return exec.Completion{}, fmt.Errorf("interp: %s request to %s failed: %w", tier, model, last)
}

// backoff returns how long to wait after attempt number attempt (from 1)
// failed: what the API asked for if it asked, else the doubling schedule,
// never more than maxBackoff.
func backoff(attempt int, retryAfter time.Duration) time.Duration {
	d := retryAfter
	if d <= 0 {
		d = baseBackoff << (attempt - 1)
	}
	return min(d, maxBackoff)
}
