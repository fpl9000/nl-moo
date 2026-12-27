// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package testkit

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpl9000/nl-moo/internal/config"
	"github.com/fpl9000/nl-moo/internal/exec"
	"github.com/fpl9000/nl-moo/internal/world"
)

// updateFixture rewrites testdata/cassette-format.json: go test
// ./internal/testkit -run TestCassetteFormat -update.
var updateFixture = flag.Bool("update", false, "rewrite the cassette format fixture")

func lampPrompt(words string) exec.SealedPrompt {
	return exec.SealedPrompt{
		Template: "test-1",
		System:   []exec.Block{{Text: "You interpret the rules of devices.", CacheBreak: true}},
		User:     []exec.Block{{Text: "Method: rub. When rubbed, the lamp glows."}, {Text: words}},
	}
}

// A cassette is recorded once from a "live" interpreter (here a scripted
// one standing in for the real model) and then replayed with no live
// interpreter at all (plan section 4, layer 2).
func TestCassetteRecordThenReplay(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cassettes", "lamp.json")
	live := NewScripted(
		Reply{Text: `{"result":"ok","messages":[]}`, Model: "claude-sonnet-5-6", StopReason: "end_turn", Usage: exec.Usage{InputTokens: 9, OutputTokens: 4}},
		Reply{Text: `{"result":"refuse"}`, Model: "claude-opus-5-6", StopReason: "end_turn"},
	)

	// Record two prompts; the first is asked twice and recorded once.
	rec, err := NewReplayer(path, live)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := rec.Complete(ctx, lampPrompt("caller: #88"), world.CareNormal)
	again, _ := rec.Complete(ctx, lampPrompt("caller: #88"), world.CareNormal)
	b, _ := rec.Complete(ctx, lampPrompt("caller: #88"), world.CareHigh)
	if len(live.Calls()) != 2 || a != again || a.Text != `{"result":"ok","messages":[]}` || b.Model != "claude-opus-5-6" {
		t.Fatalf("recording: %d live calls, %+v %+v %+v", len(live.Calls()), a, again, b)
	}
	if err := rec.Save(); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "sk-") || !strings.Contains(string(raw), "You interpret the rules") {
		t.Errorf("cassette text:\n%s", raw)
	}

	// Replay offline: the same prompts get the same answers, with no live
	// interpreter to ask.
	play, err := NewReplayer(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := play.Complete(ctx, lampPrompt("caller: #88"), world.CareNormal); err != nil || got != a {
		t.Errorf("replay normal: %+v, %v", got, err)
	}
	if got, err := play.Complete(ctx, lampPrompt("caller: #88"), world.CareHigh); err != nil || got != b {
		t.Errorf("replay high: %+v, %v", got, err)
	}
	// Any change to the prompt's text, or another tier, misses; the
	// template name and cache marks do not count.
	for name, miss := range map[string]func() (exec.Completion, error){
		"text": func() (exec.Completion, error) {
			return play.Complete(ctx, lampPrompt("caller: #89"), world.CareNormal)
		},
		"tier": func() (exec.Completion, error) {
			return play.Complete(ctx, lampPrompt("caller: #88"), world.CareRoutine)
		},
		"preamble": func() (exec.Completion, error) {
			p := lampPrompt("caller: #88")
			p.System[0].Text += " "
			return play.Complete(ctx, p, world.CareNormal)
		},
	} {
		if _, err := miss(); !errors.Is(err, ErrCassetteMiss) || !strings.Contains(err.Error(), RecordEnv+"=1") {
			t.Errorf("%s: %v", name, err)
		}
	}
	p := lampPrompt("caller: #88")
	p.Template, p.System[0].CacheBreak = "test-2", false
	if _, err := play.Complete(ctx, p, world.CareNormal); err != nil {
		t.Errorf("template and cache marks changed the key: %v", err)
	}
	if err := play.Save(); err != nil {
		t.Error(err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(raw) {
		t.Error("a replay-only Save changed the cassette")
	}

	// Re-recording keeps what is still used and drops what is not.
	rec2, _ := NewReplayer(path, NewScripted())
	if _, err := rec2.Complete(ctx, lampPrompt("caller: #88"), world.CareHigh); err != nil {
		t.Fatal(err)
	}
	if err := rec2.Save(); err != nil {
		t.Fatal(err)
	}
	play2, _ := NewReplayer(path, nil)
	if _, err := play2.Complete(ctx, lampPrompt("caller: #88"), world.CareNormal); !errors.Is(err, ErrCassetteMiss) {
		t.Errorf("an unused response survived re-recording: %v", err)
	}

	// Replaying a cassette that does not exist says how to record it.
	if _, err := NewReplayer(filepath.Join(t.TempDir(), "none.json"), nil); err == nil || !strings.Contains(err.Error(), RecordEnv) {
		t.Errorf("missing cassette: %v", err)
	}
}

// Cassette, the helper tests use, fails the test on a miss even if the code
// under test swallows the error.
func TestCassetteHelperReportsMisses(t *testing.T) {
	if os.Getenv(RecordEnv) == "1" {
		t.Skip("records instead of replaying")
	}
	path := filepath.Join(t.TempDir(), "c.json")
	rec, _ := NewReplayer(path, NewScripted(Reply{Text: "x"}))
	_, _ = rec.Complete(context.Background(), lampPrompt("a"), world.CareNormal)
	_ = rec.Save()

	ft := &fakeTB{TB: t}
	r := Cassette(ft, path)
	if _, err := r.Complete(context.Background(), lampPrompt("a"), world.CareNormal); err != nil || len(ft.errors) != 0 {
		t.Errorf("hit: %v %v", err, ft.errors)
	}
	_, _ = r.Complete(context.Background(), lampPrompt("b"), world.CareNormal)
	if len(ft.errors) != 1 || !strings.Contains(ft.errors[0], "no response") {
		t.Errorf("miss reported as %v", ft.errors)
	}
}

// fakeTB records Errorf instead of failing the real test.
type fakeTB struct {
	testing.TB
	errors []string
}

func (f *fakeTB) Errorf(format string, args ...any) {
	f.errors = append(f.errors, fmt.Sprintf(format, args...))
}
func (f *fakeTB) Helper() {}

// The committed fixture pins the cassette file format, so a change to it
// shows in review. It was recorded from the scripted interpreter, not a
// real model.
func TestCassetteFormat(t *testing.T) {
	path := filepath.Join("testdata", "cassette-format.json")
	ctx := context.Background()
	if *updateFixture {
		rec, err := NewReplayer(path, NewScripted(Reply{Text: `{"result":"ok"}`, Model: "scripted-model", StopReason: "end_turn",
			Usage: exec.Usage{InputTokens: 10, CacheReadTokens: 200, CacheWriteTokens: 0, OutputTokens: 7}}))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rec.Complete(ctx, lampPrompt("caller: #88 \"Fran\""), world.CareNormal); err != nil {
			t.Fatal(err)
		}
		if err := rec.Save(); err != nil {
			t.Fatal(err)
		}
	}
	play, err := NewReplayer(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := play.Complete(ctx, lampPrompt("caller: #88 \"Fran\""), world.CareNormal)
	if err != nil || got.Text != `{"result":"ok"}` || got.Usage.CacheReadTokens != 200 {
		t.Errorf("%+v, %v", got, err)
	}
}

// The scripted interpreter answers in order, records each call with its
// priority, holds a call until released, and reports running out.
func TestScripted(t *testing.T) {
	gate := make(chan struct{})
	s := NewScripted(Reply{Text: "one"}, Reply{Err: errors.New("boom")})
	s.Then(Reply{Text: "held", Wait: gate})
	ctx := exec.WithPriority(context.Background(), exec.PriorityHook)
	if c, err := s.Complete(ctx, lampPrompt("1"), world.CareRoutine); err != nil || c.Text != "one" || c.Model != "scripted" {
		t.Errorf("first: %+v %v", c, err)
	}
	if _, err := s.Complete(ctx, lampPrompt("2"), world.CareRoutine); err == nil || err.Error() != "boom" {
		t.Errorf("second: %v", err)
	}
	done := make(chan string)
	go func() {
		c, _ := s.Complete(ctx, lampPrompt("3"), world.CareRoutine)
		done <- c.Text
	}()
	close(gate)
	if got := <-done; got != "held" {
		t.Errorf("third: %q", got)
	}
	if _, err := s.Complete(ctx, lampPrompt("4"), world.CareRoutine); !errors.Is(err, ErrScriptExhausted) {
		t.Errorf("fourth: %v", err)
	}
	calls := s.Calls()
	if len(calls) != 4 || calls[0].Priority != exec.PriorityHook || calls[2].Prompt.User[1].Text != "3" {
		t.Errorf("calls %+v", calls)
	}
}

// Recording with NLMOO_MANUAL_DIR sends a miss to the manual provider of
// design §14.5, and files its answer in the cassette under the prompt's
// key, marked with the "manual:" model, so that replaying then needs
// neither a key nor the directory.
func TestCassetteRecordsManually(t *testing.T) {
	path := filepath.Join(t.TempDir(), "manual.json")
	dir := filepath.Join(t.TempDir(), "inference")
	t.Run("record", func(t *testing.T) {
		t.Setenv(RecordEnv, "1")
		t.Setenv(ManualEnv, dir)
		if !ManualRecording() {
			t.Fatal("ManualRecording is false")
		}
		r := Cassette(t, path)
		if !r.Recording() {
			t.Fatal("not recording")
		}
		done := make(chan exec.Completion, 1)
		go func() {
			c, err := r.Complete(context.Background(), lampPrompt("rub it"), world.CareNormal)
			if err != nil {
				t.Error(err)
			}
			done <- c
		}()
		req := filepath.Join(dir, "req-0001.txt")
		var got []byte
		for i := 0; i < 200 && got == nil; i++ {
			got, _ = os.ReadFile(req)
			time.Sleep(20 * time.Millisecond)
		}
		if string(got) != lampPrompt("rub it").Text() {
			t.Fatalf("request %q", got)
		}
		resp := filepath.Join(dir, "resp-0001.txt")
		if err := os.WriteFile(resp+".part", []byte(`{"result":"ok"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(resp+".part", resp); err != nil {
			t.Fatal(err)
		}
		if c := <-done; c.Text != `{"result":"ok"}` || c.Model != "manual:"+config.DefaultNormalModel {
			t.Errorf("completion %+v", c)
		}
	})
	// The cassette was saved when the subtest ended, and replays offline.
	if ManualRecording() {
		t.Fatal("the environment leaked out of the subtest")
	}
	play, err := NewReplayer(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := play.Complete(context.Background(), lampPrompt("rub it"), world.CareNormal)
	if err != nil || c.Text != `{"result":"ok"}` || c.Model != "manual:"+config.DefaultNormalModel {
		t.Errorf("replayed %+v %v", c, err)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "manual provider") {
		t.Errorf("the cassette's note does not explain manual answers: %s", data)
	}
}
