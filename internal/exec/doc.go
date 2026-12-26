// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

// Package exec is the orchestrator of design §3.1: it turns "invoke method M
// on object O" into inferences, validates what they propose and commits it.
// M9 builds the orchestrator itself (orchestrator.go), the snapshot builder
// (build.go) and prompt.go, the one place sealed prompts are built (§7.7).
//
// M8 added what the orchestrator shares with the interpreter and with the
// execution log, so that internal/interp can be built and tested first:
//
//   - interpreter.go: the Interpreter interface of §14.2, the SealedPrompt it
//     completes and the Completion it returns, and the priority a request
//     carries in its context (§15.4).
//   - snapshot.go: the canonical form of a snapshot, its SHA-256 hash, and
//     its zstd compression for the content-addressed snapshots table (§5).
//   - record.go: an execution's inputs (§5, "Rebuilding a past prompt"; plan
//     B9) and the code that writes a natural-language executions row and
//     its snapshot.
//
// Why the interface lives here and not in internal/interp: the orchestrator
// calls the interpreter, so exec is the interface's consumer, and Go
// interfaces conventionally belong to their consumers. internal/interp
// implements it and imports exec for the types; exec never imports interp,
// so the two packages cannot form an import cycle when M9's orchestrator
// arrives. §14.2's sketch writes exec.SealedPrompt for the same reason.
package exec
