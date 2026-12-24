// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

//go:build live

// The live smoke test (plan section 4, layer 3). The build tag above keeps
// it out of every ordinary build: only "go test -tags live ./internal/interp"
// compiles it, and CI never passes the tag. It makes three real API calls,
// one per care level, each capped at 256 output tokens, and is skipped when
// ANTHROPIC_API_KEY is not set.

package interp_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/fpl9000/nl-moo/internal/config"
	"github.com/fpl9000/nl-moo/internal/exec"
	"github.com/fpl9000/nl-moo/internal/interp"
	"github.com/fpl9000/nl-moo/internal/world"
)

func TestLiveSmoke(t *testing.T) {
	cfg := config.Default()
	if os.Getenv(cfg.APIKeyEnv) == "" {
		t.Skipf("%s is not set", cfg.APIKeyEnv)
	}
	s := interp.Open(cfg, os.Getenv)
	if s.Interp == nil {
		t.Fatalf("no interpreter: %v", s.Notes)
	}
	p := exec.SealedPrompt{
		System:    []exec.Block{{Text: "Reply with exactly the word READY and nothing else."}},
		User:      []exec.Block{{Text: "Are you ready?"}},
		MaxTokens: 256, // the hard token cap
	}
	for _, tier := range []world.CareLevel{world.CareRoutine, world.CareNormal, world.CareHigh} {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		comp, err := s.Interp.Complete(ctx, p, tier)
		cancel()
		if err != nil {
			t.Errorf("%s: %v", tier, err)
			continue
		}
		t.Logf("%s: %s answered %q (stop %s, %d in, %d out, %v)", tier, comp.Model, comp.Text, comp.StopReason,
			comp.Usage.PromptTokens(), comp.Usage.OutputTokens, comp.Latency)
		if !strings.Contains(strings.ToUpper(comp.Text), "READY") {
			t.Errorf("%s: answer %q", tier, comp.Text)
		}
	}
}
