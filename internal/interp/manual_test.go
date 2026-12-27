// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package interp_test

// Tests of the manual provider (design §14.5), through Open and the whole
// stack in front of it, as a server would use it.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fpl9000/nl-moo/internal/config"
	"github.com/fpl9000/nl-moo/internal/exec"
	"github.com/fpl9000/nl-moo/internal/interp"
	"github.com/fpl9000/nl-moo/internal/world"
)

// manualSetup opens the stack on the manual provider in a new directory,
// failing the test if the API key is read.
func manualSetup(t *testing.T) (interp.Setup, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "inference")
	cfg := config.Default()
	cfg.InferenceProvider = config.ProviderManual
	cfg.ManualInferenceDir = dir
	s := interp.Open(cfg, func(k string) string { t.Errorf("read %s for the manual provider", k); return "" })
	if s.Interp == nil || s.Manual == nil || s.MechanicalOnly || s.Manual.Dir() != dir {
		t.Fatalf("setup %+v", s)
	}
	if len(s.Notes) != 1 || !strings.Contains(s.Notes[0], dir) || !strings.Contains(s.Notes[0], "§14.5") {
		t.Errorf("notes %q", s.Notes)
	}
	return s, dir
}

// waitFile waits for path to exist and returns its contents.
func waitFile(t *testing.T, path string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil {
			return string(data)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s never appeared", path)
	return ""
}

// answer writes an answer as the contract says a driver must: under another
// name, then renamed.
func answer(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path+".part", []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".part", path); err != nil {
		t.Fatal(err)
	}
}

// One request: the prompt is written exactly as Text gives it, numbering
// starts after files already there, and the answer comes back verbatim,
// marked as written by hand.
func TestManualProvider(t *testing.T) {
	s, dir := manualSetup(t)
	var announced []string
	s.Manual.Announce = func(l string) { announced = append(announced, l) }
	// Files from an earlier run, including a stray answer, are left alone.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	answer(t, filepath.Join(dir, "req-0006.txt"), "old prompt")
	answer(t, filepath.Join(dir, "resp-0007.txt"), "stale answer")
	answer(t, filepath.Join(dir, "notes.txt"), "not part of the contract")

	p := exec.SealedPrompt{System: []exec.Block{{Text: "You are a test.", CacheBreak: true}},
		User: []exec.Block{{Text: "Rub the lamp."}, {Text: `{"world": 1}`}}}
	type result struct {
		comp exec.Completion
		err  error
	}
	done := make(chan result, 1)
	go func() {
		c, err := s.Interp.Complete(context.Background(), p, world.CareNormal)
		done <- result{c, err}
	}()
	if got := waitFile(t, filepath.Join(dir, "req-0008.txt")); got != p.Text() {
		t.Errorf("request file:\n%s\nwant:\n%s", got, p.Text())
	}
	select {
	case r := <-done:
		t.Fatalf("returned before an answer: %+v", r)
	case <-time.After(300 * time.Millisecond):
	}
	const doc = "{\"messages\": []}\n"
	answer(t, filepath.Join(dir, "resp-0008.txt"), doc)
	r := <-done
	if r.err != nil || r.comp.Text != doc || r.comp.Model != "manual:"+config.DefaultNormalModel ||
		r.comp.StopReason != "end_turn" || r.comp.Usage != (exec.Usage{}) {
		t.Errorf("completion %+v %v", r.comp, r.err)
	}
	if len(announced) != 1 || !strings.Contains(announced[0], "req-0008.txt") || !strings.Contains(announced[0], config.DefaultNormalModel) {
		t.Errorf("announced %q", announced)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "resp-0007.txt")); string(data) != "stale answer" {
		t.Errorf("an old answer changed: %q", data)
	}
	// No temporary file is left behind.
	if _, err := os.Stat(filepath.Join(dir, "req-0008.txt.tmp")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temporary request file: %v", err)
	}
}

// Requests in flight at once get their own numbers, and each waits for its
// own answer, whatever order the answers come in.
func TestManualProviderConcurrent(t *testing.T) {
	s, dir := manualSetup(t)
	var wg sync.WaitGroup
	got := make([]string, 2)
	for i, name := range []string{"first", "second"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := s.Interp.Complete(context.Background(), prompt(name), world.CareRoutine)
			if err != nil {
				t.Error(err)
			}
			got[i] = c.Text
		}()
	}
	reqs := map[string]string{} // prompt name -> answer path
	for _, n := range []string{"0001", "0002"} {
		text := waitFile(t, filepath.Join(dir, "req-"+n+".txt"))
		reqs[strings.TrimSpace(strings.TrimPrefix(text, "[user]\n"))] = filepath.Join(dir, "resp-"+n+".txt")
	}
	answer(t, reqs["second"], "answer to second")
	answer(t, reqs["first"], "answer to first")
	wg.Wait()
	if got[0] != "answer to first" || got[1] != "answer to second" {
		t.Errorf("answers %q", got)
	}
}

// A request whose context ends returns the context's error and leaves its
// file; the next request takes the next number.
func TestManualProviderCancelled(t *testing.T) {
	s, dir := manualSetup(t)
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := s.Interp.Complete(ctx, prompt("abandoned"), world.CareHigh)
		errc <- err
	}()
	waitFile(t, filepath.Join(dir, "req-0001.txt"))
	cancel()
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	if acct := s.Interp.Client.Accounting().Totals(); len(acct) != 0 {
		t.Errorf("an abandoned request was counted: %+v", acct)
	}
	go func() {
		_, err := s.Interp.Complete(context.Background(), prompt("next"), world.CareHigh)
		errc <- err
	}()
	waitFile(t, filepath.Join(dir, "req-0002.txt"))
	answer(t, filepath.Join(dir, "resp-0002.txt"), "ok")
	if err := <-errc; err != nil {
		t.Error(err)
	}
}

// mechanical_only wins over the manual provider: nothing is built, and no
// directory is made.
func TestManualProviderMechanicalOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "inference")
	cfg := config.Default()
	cfg.InferenceProvider = config.ProviderManual
	cfg.ManualInferenceDir = dir
	cfg.MechanicalOnly = true
	if s := interp.Open(cfg, func(string) string { return "" }); s.Interp != nil || s.Manual != nil || !s.MechanicalOnly {
		t.Errorf("setup %+v", s)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("directory made: %v", err)
	}
}
