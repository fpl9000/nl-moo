// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package main

// This file is "nl-moo interp-smoke [-config <file>] <db>", a development
// subcommand (plan M8): it sends one fixed prompt through each care level's
// model and records an executions row for each, which shows that the API
// key, the [models] table, the interpreter and the executions log all work
// together. It costs three small inferences, so it runs only when someone
// types it; no test or CI job runs it against the real API.

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/fpl9000/nl-moo/internal/config"
	"github.com/fpl9000/nl-moo/internal/exec"
	"github.com/fpl9000/nl-moo/internal/interp"
	"github.com/fpl9000/nl-moo/internal/store"
	"github.com/fpl9000/nl-moo/internal/world"
)

// The smoke test's fixed prompt. It is small, so each inference costs a
// fraction of a cent, and its output cap is a hard limit on what one can
// cost. The cap leaves room for the models' thinking, which counts against
// it.
const (
	smokeTemplate   = "interp-smoke-1"
	smokeMethod     = "interp-smoke"
	smokeMaxTokens  = 1024
	smokeTimeout    = 60 * time.Second
	smokeVerdictOK  = "smoke"
	smokeVerdictBad = "smoke:failed"
	smokeSystem     = "You are the smoke test of an NL-MOO server's interpreter. " +
		`Reply with exactly the JSON object {"ok": true} and nothing else.`
)

// smokeTiers are the care levels tried, in order.
var smokeTiers = []world.CareLevel{world.CareRoutine, world.CareNormal, world.CareHigh}

// runInterpSmoke parses interp-smoke's arguments and runs it.
func runInterpSmoke(args []string, c *console) int {
	fs := flag.NewFlagSet("nl-moo interp-smoke", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	cfgPath := fs.String("config", "", "read the configuration from this `file` instead of nl-moo.toml beside the database")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: nl-moo interp-smoke [-config <file>] <db>\n\n"+
			"Sends one small fixed prompt to the model of each care level (routine, normal, high) and records\n"+
			"an executions row for each in the world database <db>. It needs the API key in the environment\n"+
			"variable that api_key_env names (ANTHROPIC_API_KEY unless the configuration says otherwise),\n"+
			"and it costs three small inferences.\n\nFlags:\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() != 1 {
		fmt.Fprintf(c.stderr, "nl-moo interp-smoke: want one database path, got %d arguments\n", fs.NArg())
		fs.Usage()
		return exitUsage
	}
	return interpSmoke(context.Background(), fs.Arg(0), *cfgPath, os.Getenv, c.stdout, c.stderr)
}

// interpSmoke does the work of interp-smoke, reading the key with getenv.
func interpSmoke(ctx context.Context, dbPath, cfgPath string, getenv func(string) string, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintf(stderr, "nl-moo interp-smoke: %v\n", err)
		return exitFail
	}
	cfg, err := config.Load(dbPath, cfgPath)
	if err != nil {
		return fail(err)
	}
	setup := interp.Open(cfg.Config, getenv)
	for _, n := range setup.Notes {
		fmt.Fprintln(stdout, n)
	}
	if setup.Interp == nil {
		return fail(errors.New("there is no interpreter to test"))
	}
	if setup.Manual != nil {
		setup.Manual.Announce = func(line string) { fmt.Fprintln(stdout, line) }
	}
	st, err := store.Open(ctx, dbPath, store.Options{})
	if err != nil {
		return fail(err)
	}
	defer st.Close()

	invocation := newUUID()
	failed := 0
	for i, tier := range smokeTiers {
		model, _ := setup.Interp.Client.ModelFor(tier)
		p := exec.SealedPrompt{
			Template:  smokeTemplate,
			System:    []exec.Block{{Text: smokeSystem}},
			User:      []exec.Block{{Text: fmt.Sprintf("Care level: %s.", tier)}},
			MaxTokens: smokeMaxTokens,
		}
		snapshot, _ := json.Marshal(map[string]any{"smoke": true, "tier": tier})
		run := exec.NLRun{
			ID: newUUID(), Invocation: invocation, Seq: int64(i), Time: time.Now().UTC(),
			Method:   exec.MethodRef{Obj: world.Nothing, Name: smokeMethod, Version: 0},
			Template: smokeTemplate, Snapshot: snapshot,
			Inputs: exec.Inputs{This: world.Nothing, Caller: world.Nothing, Dobj: world.Nothing, Iobj: world.Nothing,
				Methods: []exec.MethodRef{}},
		}
		cctx, cancel := context.WithTimeout(ctx, smokeTimeout)
		if setup.Manual != nil {
			// Answers written by hand take minutes (design §14.5).
			cancel()
			cctx, cancel = context.WithCancel(ctx)
		}
		comp, err := setup.Interp.Complete(cctx, p, tier)
		cancel()
		if err != nil {
			failed++
			run.Model, run.RawOutput, run.Verdict = model, err.Error(), smokeVerdictBad
			fmt.Fprintf(stdout, "%-7s %s: FAILED: %v\n", tier, model, err)
		} else {
			run.FromCompletion(comp)
			run.Verdict = smokeVerdictOK
			fmt.Fprintf(stdout, "%-7s %s: %s in %d ms, %d tokens in (%d from the cache), %d out, stop %s: %q\n",
				tier, comp.Model, "answered", comp.Latency.Milliseconds(), comp.Usage.PromptTokens(),
				comp.Usage.CacheReadTokens, comp.Usage.OutputTokens, comp.StopReason, comp.Text)
		}
		if _, err := exec.LogNL(ctx, st, run); err != nil {
			return fail(err)
		}
		fmt.Fprintf(stdout, "        recorded as execution %s\n", run.ID)
	}
	if failed > 0 {
		return fail(fmt.Errorf("%d of %d care levels failed", failed, len(smokeTiers)))
	}
	fmt.Fprintf(stdout, "all %d care levels answered; the rows share invocation %s\n", len(smokeTiers), invocation)
	return exitOK
}

// newUUID returns a random version-4 UUID for an execution or invocation ID,
// as the engine makes them.
func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("nl-moo: no randomness for an ID: %v", err))
	}
	b[6] = b[6]&0x0f | 0x40 // version 4
	b[8] = b[8]&0x3f | 0x80 // the RFC 4122 variant
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
