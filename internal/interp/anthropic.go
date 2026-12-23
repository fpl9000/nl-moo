// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package interp

// The Sender for the Anthropic API, built on the official Go SDK
// (github.com/anthropics/anthropic-sdk-go, plan section 2). One Send is one
// POST /v1/messages request.

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/fpl9000/nl-moo/internal/exec"
)

// AnthropicSender sends prompts to the Anthropic Messages API.
type AnthropicSender struct {
	client anthropic.Client
}

// NewAnthropicSender returns a sender that authenticates with apiKey. The
// key is given to the SDK and kept nowhere else; no error or log line this
// package writes contains it.
//
// The SDK's own retries are turned off (option.WithMaxRetries(0)), because
// Client retries, on the injected clock and within the request's deadline.
// Passing the key with option.WithAPIKey also stops the SDK from looking for
// credentials of its own in the environment (ANTHROPIC_API_KEY,
// ANTHROPIC_AUTH_TOKEN or a saved profile), so the key always comes from
// the variable that nl-moo.toml's api_key_env names (§14.4) and from
// nowhere else. Extra options, such as option.WithBaseURL for a test
// server, are applied after these.
func NewAnthropicSender(apiKey string, extra ...option.RequestOption) *AnthropicSender {
	opts := append([]option.RequestOption{option.WithAPIKey(apiKey), option.WithMaxRetries(0)}, extra...)
	return &AnthropicSender{client: anthropic.NewClient(opts...)}
}

// Send makes one Messages API request for p with the given model.
//
// The request sets only the model, the output cap, the system prompt and
// one user message. It leaves thinking and effort at each model's defaults:
// the current models think adaptively by default, their effort defaults to
// medium, and how to tune either for NL methods is for M9 to measure, not
// for M8 to guess. Blocks marked CacheBreak carry a cache_control
// breakpoint (§15.3).
//
// A refusal or an answer cut off at the output cap is returned as a
// Completion with that StopReason, not an error.
func (s *AnthropicSender) Send(ctx context.Context, model string, p exec.SealedPrompt) (exec.Completion, error) {
	params := anthropic.MessageNewParams{
		Model:     anthropic.Model(model),
		MaxTokens: int64(p.OutputCap()),
	}
	for _, b := range p.System {
		tb := anthropic.TextBlockParam{Text: b.Text}
		if b.CacheBreak {
			tb.CacheControl = anthropic.NewCacheControlEphemeralParam()
		}
		params.System = append(params.System, tb)
	}
	var user []anthropic.ContentBlockParamUnion
	for _, b := range p.User {
		tb := &anthropic.TextBlockParam{Text: b.Text}
		if b.CacheBreak {
			tb.CacheControl = anthropic.NewCacheControlEphemeralParam()
		}
		user = append(user, anthropic.ContentBlockParamUnion{OfText: tb})
	}
	params.Messages = []anthropic.MessageParam{anthropic.NewUserMessage(user...)}

	msg, err := s.client.Messages.New(ctx, params)
	if err != nil {
		return exec.Completion{}, convertError(ctx, err)
	}
	var text strings.Builder
	for _, block := range msg.Content {
		if tb, ok := block.AsAny().(anthropic.TextBlock); ok {
			text.WriteString(tb.Text)
		}
	}
	return exec.Completion{
		Text:       text.String(),
		Model:      string(msg.Model),
		StopReason: string(msg.StopReason),
		Usage: exec.Usage{
			InputTokens:      msg.Usage.InputTokens,
			CacheReadTokens:  msg.Usage.CacheReadInputTokens,
			CacheWriteTokens: msg.Usage.CacheCreationInputTokens,
			OutputTokens:     msg.Usage.OutputTokens,
		},
	}, nil
}

// convertError turns an SDK error into an *APIError, keeping only the
// status, the retry-after header, the API's request ID and its error
// message. The context's own errors pass through unchanged.
func convertError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		msg := apiErr.Message
		if msg == "" {
			msg = http.StatusText(apiErr.StatusCode)
		}
		if apiErr.RequestID != "" {
			msg += " (request " + apiErr.RequestID + ")"
		}
		out := &APIError{Status: apiErr.StatusCode, Message: msg}
		if apiErr.Response != nil {
			out.RetryAfter = parseRetryAfter(apiErr.Response.Header.Get("Retry-After"))
		}
		return out
	}
	// No answer from the API: a failed connection, a reset, a timeout. The
	// net/http error names the request's URL and the network failure; it
	// does not include request headers, so not the key.
	var urlErr *url.Error
	var netErr net.Error
	if errors.As(err, &urlErr) || errors.As(err, &netErr) {
		return &APIError{Status: 0, Message: err.Error()}
	}
	// Anything else (a request the SDK refused to build, an answer it
	// could not read) would fail the same way again, so it is returned as
	// it is, and Client does not retry it.
	return err
}

// parseRetryAfter reads a retry-after header given in seconds, which is the
// form the Anthropic API sends, and returns 0 for anything else.
func parseRetryAfter(v string) time.Duration {
	secs, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || secs <= 0 {
		return 0
	}
	return time.Duration(secs * float64(time.Second))
}
