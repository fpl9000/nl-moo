// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package testkit

// The replaying interpreter (plan section 4, layer 2, "Recorded cassettes").
// A cassette is a JSON file of model responses recorded once from the real
// API. Tests replay it with no network, no key and no cost, and get the same
// answers on every run. Each response is filed under the SHA-256 hash of its
// tier and its prompt's exact text (exec.SealedPrompt.Key), as Fran chose
// for plan question C3 on Dec 23, 2026: any change to a prompt, however
// small, misses the cassette and fails the test until someone re-records it
// and looks at what the model now says, because a prompt change is a
// behavior change.
//
// To record, run the tests with NLMOO_RECORD=1 and an API key in
// ANTHROPIC_API_KEY. Prompts the cassette already holds are still replayed
// (record once); only misses go to the real model. The file is then
// rewritten to hold exactly the responses the run used, in the order first
// used, so responses to prompts that no longer occur drop out. To record a
// cassette afresh, delete it first.
//
// Where no API key is available, as in a cloud sandbox, set NLMOO_MANUAL_DIR
// to an absolute directory as well, and the misses go to the manual
// provider of design §14.5 instead: each prompt is written to that directory
// as req-NNNN.txt, and the test waits, with no timeout, for resp-NNNN.txt.
// The answers are filed under the same keys, with the model recorded as
// "manual:" and the configured model, so a cassette shows which answers no
// model wrote. CONTRIBUTING.md says how to answer the requests honestly.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/fpl9000/nl-moo/internal/config"
	"github.com/fpl9000/nl-moo/internal/exec"
	"github.com/fpl9000/nl-moo/internal/interp"
	"github.com/fpl9000/nl-moo/internal/world"
)

// RecordEnv is the environment variable that turns on recording.
const RecordEnv = "NLMOO_RECORD"

// ManualEnv is the environment variable that, while recording, sends
// misses to the manual provider (design §14.5) in the directory it names,
// instead of to the API.
const ManualEnv = "NLMOO_MANUAL_DIR"

// ManualRecording reports whether this test run records cassettes through
// the manual provider, whose answers take minutes, so the transcript runner
// waits for output and for inferences with no practical limit.
func ManualRecording() bool {
	return os.Getenv(RecordEnv) == "1" && os.Getenv(ManualEnv) != ""
}

// cassetteNote is written at the top of every cassette file, so that a
// reader who finds one knows what it is.
const cassetteNote = "Model responses recorded for NL-MOO tests (internal/testkit/cassette.go). " +
	"Each is filed under the SHA-256 of its tier and prompt; the prompt is copied here for reading only. " +
	"A model beginning \"manual:\" means the answer was written through the manual provider (design §14.5), not by that model. " +
	"Re-record with NLMOO_RECORD=1 and ANTHROPIC_API_KEY set."

// cassetteFile is a cassette as it is stored.
type cassetteFile struct {
	Note    string          `json:"note"`
	Entries []cassetteEntry `json:"entries"`
}

// cassetteEntry is one recorded response.
type cassetteEntry struct {
	Key        string          `json:"key"`    // exec.SealedPrompt.Key(tier)
	Tier       world.CareLevel `json:"tier"`   // for reading
	Prompt     string          `json:"prompt"` // exec.SealedPrompt.Text(), for reading
	Model      string          `json:"model"`
	StopReason string          `json:"stop_reason"`
	Text       string          `json:"text"`
	Usage      exec.Usage      `json:"usage"`
}

// ErrCassetteMiss is returned, wrapped, for a prompt a replaying
// interpreter has no recorded response for.
var ErrCassetteMiss = errors.New("testkit: the cassette has no response for this prompt")

// Replayer is the replaying interpreter: an exec.Interpreter that answers
// from a cassette, and, when recording, sends what the cassette lacks to a
// live interpreter and keeps the answers. It is safe for use by many
// goroutines.
type Replayer struct {
	path string
	live exec.Interpreter // nil when only replaying

	mu      sync.Mutex
	entries map[string]cassetteEntry // the cassette as loaded, by key
	used    []cassetteEntry          // what this run used, in order of first use
	seen    map[string]bool          // keys in used

	// onMiss, if set, is told of every miss when only replaying.
	onMiss func(error)
}

// NewReplayer opens the cassette at path. With live nil it only replays,
// and the cassette must exist. With live set it records: misses go to live,
// and Save writes the cassette, which need not exist yet.
func NewReplayer(path string, live exec.Interpreter) (*Replayer, error) {
	r := &Replayer{path: path, live: live, entries: map[string]cassetteEntry{}, seen: map[string]bool{}}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		var f cassetteFile
		if err := json.Unmarshal(data, &f); err != nil {
			return nil, fmt.Errorf("testkit: reading cassette %s: %w", path, err)
		}
		for _, e := range f.Entries {
			r.entries[e.Key] = e
		}
	case errors.Is(err, os.ErrNotExist) && live != nil:
		// A new cassette, about to be recorded.
	case errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("testkit: cassette %s does not exist; record it with %s=1 and an API key", path, RecordEnv)
	default:
		return nil, fmt.Errorf("testkit: reading cassette %s: %w", path, err)
	}
	return r, nil
}

// Recording reports whether the replayer records misses.
func (r *Replayer) Recording() bool { return r.live != nil }

// Complete answers from the cassette, or, when recording, from the live
// interpreter, keeping the answer.
func (r *Replayer) Complete(ctx context.Context, p exec.SealedPrompt, tier world.CareLevel) (exec.Completion, error) {
	key := p.Key(tier)
	r.mu.Lock()
	e, ok := r.entries[key]
	if ok {
		r.use(e)
	}
	r.mu.Unlock()
	if ok {
		return exec.Completion{Text: e.Text, Model: e.Model, StopReason: e.StopReason, Usage: e.Usage}, nil
	}
	if r.live == nil {
		err := fmt.Errorf("%w (%s, tier %s, key %s): the prompt has changed since the cassette was recorded, "+
			"or is new; re-record with %s=1 and an API key, and check what the model now answers", ErrCassetteMiss, filepath.Base(r.path), tier, key, RecordEnv)
		if r.onMiss != nil {
			r.onMiss(err)
		}
		return exec.Completion{}, err
	}
	comp, err := r.live.Complete(ctx, p, tier)
	if err != nil {
		return exec.Completion{}, err
	}
	e = cassetteEntry{Key: key, Tier: tier, Prompt: p.Text(), Model: comp.Model, StopReason: comp.StopReason,
		Text: comp.Text, Usage: comp.Usage}
	r.mu.Lock()
	r.entries[key] = e
	r.use(e)
	r.mu.Unlock()
	return comp, nil
}

// use notes that this run used e. r.mu must be held.
func (r *Replayer) use(e cassetteEntry) {
	if !r.seen[e.Key] {
		r.seen[e.Key] = true
		r.used = append(r.used, e)
	}
}

// Save writes the cassette, holding the responses this run used, when
// recording; when only replaying it writes nothing.
func (r *Replayer) Save() error {
	if r.live == nil {
		return nil
	}
	r.mu.Lock()
	f := cassetteFile{Note: cassetteNote, Entries: append([]cassetteEntry{}, r.used...)}
	r.mu.Unlock()
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(r.path, append(data, '\n'), 0o644)
}

var _ exec.Interpreter = (*Replayer)(nil)

// Cassette returns a replaying interpreter for a test, reading the cassette
// at path. Normally it only replays, so it needs no key and makes no
// network call, and a miss fails the test (as well as returning an error,
// which code under test might otherwise turn into a fallback and so hide).
//
// With NLMOO_RECORD=1 it records instead, sending misses to the real model
// through internal/interp with the default models and the key in
// ANTHROPIC_API_KEY, or, with NLMOO_MANUAL_DIR set too, to the manual
// provider in that directory, and saves the cassette when the test ends.
// Recording with neither fails the test at once rather than writing an
// empty cassette.
func Cassette(t testing.TB, path string) *Replayer {
	t.Helper()
	var live exec.Interpreter
	if os.Getenv(RecordEnv) == "1" {
		cfg := config.Default()
		if dir := os.Getenv(ManualEnv); dir != "" {
			if !filepath.IsAbs(dir) {
				// go test runs each package in its own directory, so a
				// relative path would mean a different place for each.
				t.Fatalf("%s must be an absolute path, not %q", ManualEnv, dir)
			}
			cfg.InferenceProvider, cfg.ManualInferenceDir = config.ProviderManual, dir
		}
		s := interp.Open(cfg, os.Getenv)
		if s.Interp == nil {
			t.Fatalf("%s=1 needs an API key in %s, or %s for the manual provider, to record %s",
				RecordEnv, cfg.APIKeyEnv, ManualEnv, path)
		}
		if s.Manual != nil {
			s.Manual.Announce = func(line string) { fmt.Fprintf(os.Stderr, "testkit: %s: %s\n", t.Name(), line) }
		}
		live = s.Interp
	}
	r, err := NewReplayer(path, live)
	if err != nil {
		t.Fatal(err)
	}
	r.onMiss = func(err error) { t.Errorf("%v", err) }
	if r.Recording() {
		t.Cleanup(func() {
			if err := r.Save(); err != nil {
				t.Errorf("saving cassette %s: %v", path, err)
			}
		})
	}
	return r
}
