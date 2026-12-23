// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/fpl9000/nl-moo/internal/config"
	"github.com/fpl9000/nl-moo/internal/exec"
	"github.com/fpl9000/nl-moo/internal/store"
)

// smokeAPI stands in for the Messages API: it answers every request with
// status, echoing the model asked for, and records the models asked.
func smokeAPI(t *testing.T, status int) (*httptest.Server, *[]string) {
	var mu sync.Mutex
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model     string `json:"model"`
			MaxTokens int    `json:"max_tokens"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		asked = append(asked, body.Model)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"no such model"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"`+body.Model+`",
			"content":[{"type":"text","text":"{\"ok\": true}"}],"stop_reason":"end_turn","stop_sequence":null,
			"usage":{"input_tokens":30,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":6}}`)
	}))
	t.Cleanup(srv.Close)
	return srv, &asked
}

// newWorld makes a world database for a smoke test.
func newWorld(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "world.db")
	var out, errs bytes.Buffer
	if status := run([]string{"init", path}, testConsole(&out, &errs, nil)); status != 0 {
		t.Fatalf("init: %s", errs.String())
	}
	return path
}

var executionLine = regexp.MustCompile(`recorded as execution (\S+)`)

// interp-smoke sends one prompt per care level, to the configured model,
// and records an executions row for each (plan M8, "Done when").
func TestInterpSmoke(t *testing.T) {
	api, asked := smokeAPI(t, http.StatusOK)
	// The SDK reads the API's address from ANTHROPIC_BASE_URL, which points
	// it at the fake API; the key comes from the variable api_key_env names.
	t.Setenv("ANTHROPIC_BASE_URL", api.URL)
	db := newWorld(t)
	getenv := func(k string) string { return map[string]string{"ANTHROPIC_API_KEY": "sk-test"}[k] }

	var out, errs bytes.Buffer
	if status := interpSmoke(context.Background(), db, "", getenv, &out, &errs); status != exitOK {
		t.Fatalf("status %d: %s %s", status, out.String(), errs.String())
	}
	want := []string{config.DefaultRoutineModel, config.DefaultNormalModel, config.DefaultHighModel}
	if strings.Join(*asked, ",") != strings.Join(want, ",") {
		t.Errorf("models asked: %v", *asked)
	}
	if strings.Contains(out.String(), "sk-test") {
		t.Error("the output shows the key")
	}

	ids := executionLine.FindAllStringSubmatch(out.String(), -1)
	if len(ids) != 3 {
		t.Fatalf("output:\n%s", out.String())
	}
	ctx := context.Background()
	st, err := store.Open(ctx, db, store.Options{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var invocation string
	for i, m := range ids {
		row, err := st.Execution(ctx, m[1])
		if err != nil {
			t.Fatal(err)
		}
		if row.Model != want[i] || row.Verdict != "smoke" || row.RawOutput != `{"ok": true}` || row.MethodName != "interp-smoke" ||
			row.PromptTmpl != "interp-smoke-1" || row.Seq != int64(i) || row.InTokens == nil || *row.InTokens != 30 {
			t.Errorf("row %d: %+v", i, row)
		}
		if i == 0 {
			invocation = row.Invocation
		} else if row.Invocation != invocation {
			t.Errorf("row %d has invocation %s, want %s", i, row.Invocation, invocation)
		}
		if _, err := exec.LoadSnapshot(ctx, st, row.SnapshotRef); err != nil {
			t.Errorf("row %d's snapshot: %v", i, err)
		}
	}
}

// A model the API refuses is reported, recorded as a failed row, and makes
// the command fail.
func TestInterpSmokeFailure(t *testing.T) {
	api, _ := smokeAPI(t, http.StatusNotFound)
	t.Setenv("ANTHROPIC_BASE_URL", api.URL)
	db := newWorld(t)
	getenv := func(k string) string { return map[string]string{"ANTHROPIC_API_KEY": "sk-test"}[k] }
	var out, errs bytes.Buffer
	if status := interpSmoke(context.Background(), db, "", getenv, &out, &errs); status != exitFail {
		t.Fatalf("status %d", status)
	}
	if !strings.Contains(out.String(), "FAILED") || !strings.Contains(out.String(), "no such model") ||
		!strings.Contains(errs.String(), "3 of 3 care levels failed") {
		t.Errorf("output:\n%s\n%s", out.String(), errs.String())
	}
	ids := executionLine.FindAllStringSubmatch(out.String(), -1)
	st, _ := store.Open(context.Background(), db, store.Options{ReadOnly: true})
	defer st.Close()
	row, err := st.Execution(context.Background(), ids[0][1])
	if err != nil || row.Verdict != "smoke:failed" || row.InTokens != nil {
		t.Errorf("failed row %+v %v", row, err)
	}
}

// With no key, the command says so and sends nothing.
func TestInterpSmokeWithoutKey(t *testing.T) {
	db := newWorld(t)
	var out, errs bytes.Buffer
	if status := interpSmoke(context.Background(), db, "", func(string) string { return "" }, &out, &errs); status != exitFail {
		t.Fatalf("status %d", status)
	}
	if !strings.Contains(out.String(), "ANTHROPIC_API_KEY") || !strings.Contains(errs.String(), "no interpreter") {
		t.Errorf("output:\n%s\n%s", out.String(), errs.String())
	}
	// And the usage is reached through run.
	if status := run([]string{"interp-smoke"}, testConsole(&out, &errs, nil)); status != exitUsage {
		t.Errorf("no database: status %d", status)
	}
}
