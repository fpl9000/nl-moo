// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package interp

// The manual provider of design §14.5: a Sender that answers a prompt by
// writing it to a file and waiting for someone (in practice, a capable
// model run by a test driver in a sandbox with no API key) to write the
// answer to another file. It lets the code that depends on inference run
// end to end with no key and no cost. It is for testing, not for a real
// world.
//
// The file contract, which test drivers are written against:
//
//   - Each request gets the next number n, written with at least four
//     digits. Numbering starts after the highest number already used by a
//     req- or resp- file in the directory, so files from an earlier run are
//     never overwritten or mistaken for answers.
//   - The request is req-<n>.txt: the prompt exactly as a model would read
//     it (exec.SealedPrompt.Text), and nothing else.
//   - The answer is resp-<n>.txt: the raw text a model would have returned.
//   - Each side writes its file under another name and renames it, so the
//     other side never reads half a file.
//   - The sender polls for the answer until it appears or the request's
//     context is done. A request abandoned that way leaves its file behind,
//     and a later answer to it is ignored.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/fpl9000/nl-moo/internal/exec"
)

// ManualModelPrefix starts the model ID of every answer the manual provider
// returns, so that an executions row or a cassette entry shows that no model
// answered: "manual:claude-sonnet-5-6" is an answer written by hand where
// the configured model would have been asked.
const ManualModelPrefix = "manual:"

// manualPoll is how often a ManualSender looks for an answer.
const manualPoll = 200 * time.Millisecond

// manualName matches the files of the contract, capturing the number.
var manualName = regexp.MustCompile(`^(?:req|resp)-([0-9]+)\.txt$`)

// ManualSender is the manual provider. It is safe for use by many
// goroutines; concurrent requests get different numbers.
type ManualSender struct {
	dir string
	// Announce, if set, is told of each request as it is written, with a
	// line naming the file, the care level's model and the number, for the
	// server's log. Set it before the first Send.
	Announce func(line string)
	// poll is how often to look for an answer; tests shorten it.
	poll time.Duration

	mu      sync.Mutex
	started bool // next has been found from the directory
	next    int
}

// NewManualSender returns a manual provider that keeps its files in dir.
// The directory is made, and scanned for numbers already used, on the first
// request, so a server that never interprets anything leaves no trace.
func NewManualSender(dir string) *ManualSender {
	return &ManualSender{dir: dir, poll: manualPoll}
}

// Dir returns the directory of the request and answer files.
func (m *ManualSender) Dir() string { return m.dir }

// number reserves the next request number, making the directory and
// scanning it the first time.
func (m *ManualSender) number() (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.started {
		if err := os.MkdirAll(m.dir, 0o755); err != nil {
			return 0, fmt.Errorf("interp: making the manual provider's directory: %w", err)
		}
		entries, err := os.ReadDir(m.dir)
		if err != nil {
			return 0, fmt.Errorf("interp: reading the manual provider's directory: %w", err)
		}
		highest := 0
		for _, e := range entries {
			if sm := manualName.FindStringSubmatch(e.Name()); sm != nil {
				if n, err := strconv.Atoi(sm[1]); err == nil && n > highest {
					highest = n
				}
			}
		}
		m.next, m.started = highest+1, true
	}
	n := m.next
	m.next++
	return n, nil
}

// Send writes p to the next request file and waits for its answer. The
// answer is returned verbatim as the completion's text, with the model
// recorded as ManualModelPrefix and the configured model, the stop reason
// "end_turn" and no token counts. File errors are returned as they are, so
// Client does not retry them; a cancelled or expired context returns its
// error.
func (m *ManualSender) Send(ctx context.Context, model string, p exec.SealedPrompt) (exec.Completion, error) {
	n, err := m.number()
	if err != nil {
		return exec.Completion{}, err
	}
	reqName := fmt.Sprintf("req-%04d.txt", n)
	respPath := filepath.Join(m.dir, fmt.Sprintf("resp-%04d.txt", n))
	if err := writeRenamed(filepath.Join(m.dir, reqName), p.Text()); err != nil {
		return exec.Completion{}, fmt.Errorf("interp: writing the manual request: %w", err)
	}
	if m.Announce != nil {
		m.Announce(fmt.Sprintf("waiting, with no timeout, for an answer to %s (for %s) in %s (design §14.5)",
			filepath.Join(m.dir, reqName), model, respPath))
	}
	tick := time.NewTicker(m.poll)
	defer tick.Stop()
	for {
		data, err := os.ReadFile(respPath)
		switch {
		case err == nil:
			return exec.Completion{Text: string(data), Model: ManualModelPrefix + model, StopReason: "end_turn"}, nil
		case !errors.Is(err, fs.ErrNotExist):
			return exec.Completion{}, fmt.Errorf("interp: reading the manual answer: %w", err)
		}
		select {
		case <-ctx.Done():
			return exec.Completion{}, ctx.Err()
		case <-tick.C:
		}
	}
}

// writeRenamed writes text to path by writing it to a temporary file beside
// it and renaming that, so a reader that sees path sees all of it.
func writeRenamed(path, text string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

var _ Sender = (*ManualSender)(nil)
