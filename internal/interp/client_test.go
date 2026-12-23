// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package interp_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/fpl9000/nl-moo/internal/config"
	"github.com/fpl9000/nl-moo/internal/exec"
	"github.com/fpl9000/nl-moo/internal/interp"
	"github.com/fpl9000/nl-moo/internal/testkit"
	"github.com/fpl9000/nl-moo/internal/world"
)

var t0 = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

// fakeSender answers each attempt from a list and records the model asked.
type fakeSender struct {
	mu      sync.Mutex
	answers []func() (exec.Completion, error)
	models  []string
	clock   *testkit.FakeClock
}

func (f *fakeSender) Send(ctx context.Context, model string, p exec.SealedPrompt) (exec.Completion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.models = append(f.models, model)
	if f.clock != nil {
		f.clock.Advance(500 * time.Millisecond) // each attempt takes half a second
	}
	if len(f.answers) == 0 {
		return exec.Completion{}, errors.New("fakeSender: no answer left")
	}
	a := f.answers[0]
	f.answers = f.answers[1:]
	return a()
}

func ok(text string, u exec.Usage) func() (exec.Completion, error) {
	return func() (exec.Completion, error) {
		return exec.Completion{Text: text, Model: "served-model", StopReason: "end_turn", Usage: u}, nil
	}
}

func fail(status int, retryAfter time.Duration) func() (exec.Completion, error) {
	return func() (exec.Completion, error) {
		return exec.Completion{}, &interp.APIError{Status: status, RetryAfter: retryAfter, Message: "test"}
	}
}

func models() config.Models {
	return config.Models{Routine: "m-routine", Normal: "m-normal", High: "m-high"}
}

// The care level picks the model from the [models] table (§7.5).
func TestClientChoosesModelByCare(t *testing.T) {
	f := &fakeSender{answers: []func() (exec.Completion, error){ok("1", exec.Usage{}), ok("2", exec.Usage{}), ok("3", exec.Usage{})}}
	c := interp.NewClient(models(), f, testkit.NewFakeClock(t0), nil)
	for _, tier := range []world.CareLevel{world.CareRoutine, world.CareNormal, world.CareHigh} {
		if _, err := c.Complete(context.Background(), prompt("p"), tier); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Join(f.models, ",") != "m-routine,m-normal,m-high" {
		t.Errorf("models asked: %v", f.models)
	}
	if _, err := c.Complete(context.Background(), prompt("p"), "urgent"); err == nil {
		t.Error("an unknown care level was served")
	}
	if _, err := c.Complete(context.Background(), exec.SealedPrompt{}, world.CareNormal); err == nil {
		t.Error("an empty prompt was sent")
	}
}

// Retryable failures are retried on the backoff schedule, honoring the
// API's retry-after, and latency covers every attempt.
func TestClientRetries(t *testing.T) {
	clock := testkit.NewFakeClock(t0)
	f := &fakeSender{clock: clock, answers: []func() (exec.Completion, error){
		fail(529, 0),             // overloaded: wait 1 s
		fail(429, 7*time.Second), // rate limited: wait what it asks
		ok("{}", exec.Usage{InputTokens: 10, CacheReadTokens: 90, OutputTokens: 5}),
	}}
	c := interp.NewClient(models(), f, clock, nil)
	comp, err := c.Complete(context.Background(), prompt("p"), world.CareNormal)
	if err != nil {
		t.Fatal(err)
	}
	if got := clock.Sleeps(); len(got) != 2 || got[0] != time.Second || got[1] != 7*time.Second {
		t.Errorf("sleeps %v", got)
	}
	// Three attempts of 0.5 s plus 8 s of waiting.
	if comp.Latency != 9500*time.Millisecond || comp.Model != "served-model" || comp.Text != "{}" {
		t.Errorf("completion %+v", comp)
	}
	tot := c.Accounting().Totals()
	if len(tot) != 1 || tot[0].Model != "m-normal" || tot[0].Calls != 1 || tot[0].Errors != 2 ||
		tot[0].Usage.CacheReadTokens != 90 || tot[0].Usage.PromptTokens() != 100 {
		t.Errorf("totals %+v", tot)
	}
}

// Retries stop after three attempts, at once for a failure that would
// repeat, and before a wait that would pass the context's deadline.
func TestClientGivesUp(t *testing.T) {
	cases := []struct {
		name     string
		answers  []func() (exec.Completion, error)
		deadline time.Duration
		attempts int
		status   int
	}{
		{"three strikes", []func() (exec.Completion, error){fail(500, 0), fail(502, 0), fail(503, 0), ok("never", exec.Usage{})}, 0, 3, 503},
		{"bad request", []func() (exec.Completion, error){fail(400, 0), ok("never", exec.Usage{})}, 0, 1, 400},
		{"bad key", []func() (exec.Completion, error){fail(401, 0)}, 0, 1, 401},
		{"deadline", []func() (exec.Completion, error){fail(429, 20*time.Second), ok("never", exec.Usage{})}, 10 * time.Second, 1, 429},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The context's deadline is real time, so the fake clock starts
			// at the real time.
			start := time.Now()
			clock := testkit.NewFakeClock(start)
			f := &fakeSender{answers: tc.answers}
			c := interp.NewClient(models(), f, clock, nil)
			ctx := context.Background()
			if tc.deadline > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithDeadline(ctx, start.Add(tc.deadline))
				defer cancel()
			}
			_, err := c.Complete(ctx, prompt("p"), world.CareHigh)
			var apiErr *interp.APIError
			if !errors.As(err, &apiErr) || apiErr.Status != tc.status {
				t.Fatalf("err = %v", err)
			}
			if len(f.models) != tc.attempts {
				t.Errorf("%d attempts, want %d", len(f.models), tc.attempts)
			}
			if tot := c.Accounting().Totals(); tot[0].Errors != int64(tc.attempts) || tot[0].Calls != 0 {
				t.Errorf("totals %+v", tot)
			}
		})
	}
}

// A cancelled request is reported as the context's error, not retried.
func TestClientCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	f := &fakeSender{answers: []func() (exec.Completion, error){func() (exec.Completion, error) {
		cancel()
		return exec.Completion{}, ctx.Err()
	}}}
	c := interp.NewClient(models(), f, testkit.NewFakeClock(t0), nil)
	_, err := c.Complete(ctx, prompt("p"), world.CareNormal)
	if !errors.Is(err, context.Canceled) || len(f.models) != 1 {
		t.Errorf("err %v after %d attempts", err, len(f.models))
	}
}

func TestAPIErrorRetryable(t *testing.T) {
	for status, want := range map[int]bool{0: true, 400: false, 401: false, 403: false, 404: false, 408: true, 409: true,
		413: false, 429: true, 500: true, 529: true} {
		if got := (&interp.APIError{Status: status}).Retryable(); got != want {
			t.Errorf("%d: retryable %v", status, got)
		}
	}
}

// fakeAPI is an httptest server standing in for the Messages API. It
// records each request and answers with the handler's status and body.
type fakeAPI struct {
	*httptest.Server
	mu       sync.Mutex
	bodies   []map[string]any
	headers  []http.Header
	status   []int
	response string
}

const messageResponse = `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-5-6",
 "content":[{"type":"thinking","thinking":"","signature":"x"},{"type":"text","text":"{\"result\":"},{"type":"text","text":"\"ok\"}"}],
 "stop_reason":"end_turn","stop_sequence":null,
 "usage":{"input_tokens":12,"cache_creation_input_tokens":300,"cache_read_input_tokens":4000,"output_tokens":40}}`

func newFakeAPI(t *testing.T, status ...int) *fakeAPI {
	f := &fakeAPI{status: status, response: messageResponse}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		f.mu.Lock()
		f.bodies = append(f.bodies, body)
		f.headers = append(f.headers, r.Header.Clone())
		code := http.StatusOK
		if len(f.status) > 0 {
			code, f.status = f.status[0], f.status[1:]
		}
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Request-Id", "req_test")
		if code != http.StatusOK {
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(code)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`)
			return
		}
		_, _ = io.WriteString(w, f.response)
	}))
	t.Cleanup(f.Close)
	return f
}

// The Anthropic sender builds the request §7.7 and §15.3 describe and reads
// the answer's text (not its thinking), model, stop reason and tokens.
func TestAnthropicSender(t *testing.T) {
	// The SDK must not take credentials or settings from the environment:
	// the key comes only from the variable api_key_env names.
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "env-token-must-not-be-used")
	api := newFakeAPI(t)
	s := interp.NewAnthropicSender("sk-test-key", option.WithBaseURL(api.URL))
	p := exec.SealedPrompt{
		System: []exec.Block{{Text: "fixed preamble", CacheBreak: true}},
		User:   []exec.Block{{Text: "method body", CacheBreak: true}, {Text: "snapshot"}},
	}
	comp, err := s.Send(context.Background(), "claude-sonnet-5-6", p)
	if err != nil {
		t.Fatal(err)
	}
	if comp.Text != `{"result":"ok"}` || comp.Model != "claude-sonnet-5-6" || comp.StopReason != "end_turn" ||
		comp.Usage != (exec.Usage{InputTokens: 12, CacheWriteTokens: 300, CacheReadTokens: 4000, OutputTokens: 40}) {
		t.Errorf("completion %+v", comp)
	}
	if len(api.bodies) != 1 {
		t.Fatalf("%d requests", len(api.bodies))
	}
	b := api.bodies[0]
	if b["model"] != "claude-sonnet-5-6" || b["max_tokens"] != float64(exec.DefaultMaxTokens) {
		t.Errorf("body %v", b)
	}
	if _, has := b["thinking"]; has {
		t.Errorf("thinking was set: %v", b["thinking"])
	}
	sys := b["system"].([]any)
	if len(sys) != 1 || sys[0].(map[string]any)["text"] != "fixed preamble" || sys[0].(map[string]any)["cache_control"] == nil {
		t.Errorf("system %v", sys)
	}
	msgs := b["messages"].([]any)
	content := msgs[0].(map[string]any)["content"].([]any)
	if msgs[0].(map[string]any)["role"] != "user" || len(content) != 2 ||
		content[0].(map[string]any)["cache_control"] == nil || content[1].(map[string]any)["cache_control"] != nil ||
		content[1].(map[string]any)["text"] != "snapshot" {
		t.Errorf("messages %v", msgs)
	}
	h := api.headers[0]
	if h.Get("X-Api-Key") != "sk-test-key" && h.Get("Authorization") != "Bearer sk-test-key" {
		t.Errorf("key not sent: %v", h)
	}
	for k, vs := range h {
		for _, v := range vs {
			if strings.Contains(v, "env-token-must-not-be-used") {
				t.Errorf("header %s carries the environment's token", k)
			}
		}
	}
}

// An error answer becomes an APIError with its status and retry-after,
// whose text holds the API's message but never the key; the sender itself
// makes one attempt only.
func TestAnthropicSenderErrors(t *testing.T) {
	api := newFakeAPI(t, 529)
	s := interp.NewAnthropicSender("sk-secret-key", option.WithBaseURL(api.URL))
	_, err := s.Send(context.Background(), "m", prompt("p"))
	var apiErr *interp.APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 529 || apiErr.RetryAfter != 3*time.Second || !apiErr.Retryable() {
		t.Fatalf("err = %#v", err)
	}
	if !strings.Contains(err.Error(), "Overloaded") || !strings.Contains(err.Error(), "req_test") ||
		strings.Contains(err.Error(), "sk-secret-key") {
		t.Errorf("message %q", err.Error())
	}
	if len(api.bodies) != 1 {
		t.Errorf("the SDK retried: %d requests", len(api.bodies))
	}

	// Through the Client, the retry follows the server's retry-after.
	api2 := newFakeAPI(t, 529)
	clock := testkit.NewFakeClock(t0)
	c := interp.NewClient(models(), interp.NewAnthropicSender("k", option.WithBaseURL(api2.URL)), clock, nil)
	comp, err := c.Complete(context.Background(), prompt("p"), world.CareNormal)
	if err != nil || comp.Text != `{"result":"ok"}` || len(api2.bodies) != 2 || clock.Sleeps()[0] != 3*time.Second {
		t.Errorf("client: %+v %v, %d requests, sleeps %v", comp, err, len(api2.bodies), clock.Sleeps())
	}

	// No answer at all (nothing listening) is retryable.
	api3 := newFakeAPI(t)
	api3.Close()
	_, err = interp.NewAnthropicSender("k", option.WithBaseURL(api3.URL)).Send(context.Background(), "m", prompt("p"))
	if !errors.As(err, &apiErr) || apiErr.Status != 0 || !apiErr.Retryable() {
		t.Errorf("no listener: %#v", err)
	}
}

// Open builds nothing when the world is mechanical_only, or when the key's
// variable is unset or empty (plan A3), and says why; otherwise it builds
// the queue and client with the configured models and limit.
func TestOpen(t *testing.T) {
	cfg := config.Default()
	env := func(vars map[string]string) func(string) string {
		return func(k string) string { return vars[k] }
	}

	off := cfg
	off.MechanicalOnly = true
	asked := false
	s := interp.Open(off, func(string) string { asked = true; return "key" })
	if s.Interp != nil || !s.MechanicalOnly || asked || !strings.Contains(s.Notes[0], "mechanical_only is on") {
		t.Errorf("mechanical_only: %+v, key read %v", s, asked)
	}

	for _, vars := range []map[string]string{{}, {"ANTHROPIC_API_KEY": ""}} {
		s = interp.Open(cfg, env(vars))
		if s.Interp != nil || !s.MechanicalOnly || !strings.Contains(s.Notes[0], "ANTHROPIC_API_KEY") ||
			!strings.Contains(s.Notes[0], "mechanical_only") {
			t.Errorf("no key %v: %+v", vars, s)
		}
	}

	// api_key_env names the variable; the default one is not consulted.
	named := cfg
	named.APIKeyEnv = "NLMOO_TEST_KEY"
	if s = interp.Open(named, env(map[string]string{"ANTHROPIC_API_KEY": "wrong"})); s.Interp != nil {
		t.Error("used ANTHROPIC_API_KEY when api_key_env names another variable")
	}

	api := newFakeAPI(t)
	named.MaxConcurrentInferences = 2
	s = interp.Open(named, env(map[string]string{"NLMOO_TEST_KEY": "sk-from-env"}), option.WithBaseURL(api.URL))
	if s.Interp == nil || s.MechanicalOnly {
		t.Fatalf("with a key: %+v", s)
	}
	for _, n := range s.Notes {
		if strings.Contains(n, "sk-from-env") {
			t.Errorf("a note holds the key: %q", n)
		}
	}
	if !strings.Contains(s.Notes[0], config.DefaultHighModel) || !strings.Contains(s.Notes[0], "at most 2") {
		t.Errorf("notes %v", s.Notes)
	}
	comp, err := s.Interp.Complete(context.Background(), prompt("p"), world.CareHigh)
	if err != nil || comp.Text != `{"result":"ok"}` || api.bodies[0]["model"] != config.DefaultHighModel {
		t.Errorf("complete: %+v %v %v", comp, err, api.bodies)
	}
	if tot := s.Interp.Client.Accounting().Totals(); len(tot) != 1 || tot[0].Usage.CacheReadTokens != 4000 {
		t.Errorf("totals %+v", tot)
	}
}
