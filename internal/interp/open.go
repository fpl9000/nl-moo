// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package interp

import (
	"fmt"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/fpl9000/nl-moo/internal/config"
	"github.com/fpl9000/nl-moo/internal/exec"
)

// Interpreter is what Open builds: the queue in front of the client, and
// the client itself for its accounting and its model map.
type Interpreter struct {
	*Queue
	Client *Client
}

// Setup is the result of Open.
type Setup struct {
	// Interp is the interpreter, or nil when MechanicalOnly is true.
	Interp *Interpreter
	// MechanicalOnly is true when the world must run with no inference
	// (§14.4): either the configuration's mechanical_only switch is on, or
	// the API key's variable is unset or empty (plan A3).
	MechanicalOnly bool
	// Notes are lines for the server's log saying which, and which model
	// serves each care level. They never contain the key.
	Notes []string
	// Manual is the manual provider (design §14.5) when the configuration
	// chooses it, and nil otherwise. The server turns off the inference
	// timeout when it is set, and points its Announce at the log.
	Manual *ManualSender
}

// Open builds the interpreter that the configuration describes, reading the
// API key from the environment variable that api_key_env names, once, with
// getenv (os.Getenv in the server, a map in tests). extra options go to the
// SDK client, after the ones Open sets; the server passes none.
//
// The rules (§14.4; plan A3, decided Nov 16, 2026):
//
//   - mechanical_only = true builds no interpreter, and the API key is not
//     read at all.
//   - An unset or empty key variable builds no interpreter either, and the
//     world starts mechanical_only, with a note in the log, rather than the
//     server refusing to start.
//   - inference_provider = "manual" builds the stack on the manual
//     provider of design §14.5 instead of the API's, and reads no key.
//   - Otherwise the stack is the Anthropic API sender, the retrying,
//     counting Client, and the Queue in front of it, which lets
//     max_concurrent_inferences requests reach the API at once.
func Open(cfg config.Config, getenv func(string) string, extra ...option.RequestOption) Setup {
	if cfg.MechanicalOnly {
		return Setup{MechanicalOnly: true, Notes: []string{
			"mechanical_only is on in the configuration, so no natural-language method will be interpreted (§14.4)",
		}}
	}
	if cfg.InferenceProvider == config.ProviderManual {
		manual := NewManualSender(cfg.ManualInferenceDir)
		client := NewClient(cfg.Models, manual, nil, nil)
		return Setup{
			Interp: &Interpreter{Queue: NewQueue(client, cfg.MaxConcurrentInferences), Client: client},
			Manual: manual,
			Notes: []string{fmt.Sprintf(
				"inference_provider is \"manual\": natural-language methods are answered by hand, not by a model. "+
					"Each prompt is written to %s as req-NNNN.txt, and the server waits, with no timeout, for resp-NNNN.txt "+
					"(design §14.5). This is for testing, not for a real world; no API key is read",
				cfg.ManualInferenceDir)},
		}
	}
	key := getenv(cfg.APIKeyEnv)
	if key == "" {
		return Setup{MechanicalOnly: true, Notes: []string{fmt.Sprintf(
			"the environment variable %s, which api_key_env names, is unset or empty, so the server runs mechanical_only: no natural-language method will be interpreted until it is set and the server restarted",
			cfg.APIKeyEnv)}}
	}
	client := NewClient(cfg.Models, NewAnthropicSender(key, extra...), nil, nil)
	return Setup{
		Interp: &Interpreter{Queue: NewQueue(client, cfg.MaxConcurrentInferences), Client: client},
		Notes: []string{fmt.Sprintf(
			"natural-language methods are interpreted by %s (routine), %s (normal) and %s (high), at most %d at once; the API key comes from %s",
			cfg.Models.Routine, cfg.Models.Normal, cfg.Models.High, cfg.MaxConcurrentInferences, cfg.APIKeyEnv)},
	}
}

// Interpreter satisfies exec.Interpreter through its embedded Queue.
var _ exec.Interpreter = (*Interpreter)(nil)
