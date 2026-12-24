// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

// Package interp is the interpreter of design §3.1: the only component that
// talks to a model. It implements exec.Interpreter (§14.2) in two layers:
//
//   - Client (client.go) chooses the model for a care level from
//     nl-moo.toml's [models] table (§7.5), sends one prompt through a
//     Sender, retries what is worth retrying, and counts tokens
//     (accounting.go).
//   - Queue (queue.go) sits in front of the client and lets at most a fixed
//     number of requests reach the API at once; the rest wait in priority
//     order, players first and housekeeping last (§15.4).
//
// The Sender that reaches the Anthropic API is in anthropic.go, built on the
// official Go SDK (plan section 2). Everything above the Sender is tested
// without a network; tests of the layers above the interpreter use the
// scripted and replaying interpreters in internal/testkit (plan section 4).
//
// Open (open.go) builds the whole stack from the configuration and the API
// key, or builds nothing when the world is to run mechanical_only (§14.4;
// plan A3).
package interp
