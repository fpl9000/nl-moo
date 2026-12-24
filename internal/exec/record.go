// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package exec

// The executions log for natural-language methods (§5). Mechanical rows are
// written by the engine (M5); this file writes the rows of executions that
// asked a model, with their snapshots, and defines their inputs column.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/fpl9000/nl-moo/internal/store"
	"github.com/fpl9000/nl-moo/internal/world"
)

// MethodRef names one method body at one version: an entry of an
// execution's inputs that says which body was in its prompt.
type MethodRef struct {
	Obj     world.ObjID `json:"obj"`     // the object that defines the method
	Name    string      `json:"name"`    // the method's name
	Version int         `json:"version"` // the version whose body was used
}

// Inputs is the inputs column of an executions row (§5, "Rebuilding a past
// prompt"; plan B9): with the template, the snapshot and the method bodies
// it names, it is everything needed to rebuild the row's prompt exactly,
// with no inference.
//
// Its keys match the ones the engine writes for a mechanical row (M5), so
// one reader serves both kinds, and it adds Methods, which a mechanical row
// has no need for. ObjIDs are written as JSON numbers, as there.
type Inputs struct {
	// The resolved bindings (§7.7, item 5).
	This world.ObjID `json:"this"`
	// Player is the player whose command started the invocation, when
	// the prompt names one (§5 lists it among the bindings); mechanical
	// rows have no such key, and a run with no player leaves it out.
	Player *world.ObjID `json:"player,omitempty"`
	Caller world.ObjID  `json:"caller"`
	Dobj   world.ObjID  `json:"dobj"`
	Iobj   world.ObjID  `json:"iobj"`
	Prep   string       `json:"prep"`
	// Args are the method's arguments, such as {"for": "a wish"} (§16).
	Args map[string]any `json:"args"`
	// Event is a hook's event, when the method is a hook (§4.3).
	Event any `json:"event,omitempty"`
	// ActingAs is the typing player, for a method that acts as them (§4.4,
	// RunsAs: player).
	ActingAs *world.ObjID `json:"acting_as,omitempty"`
	// Draws are the random values the server supplied (§7.6).
	Draws []float64 `json:"draws,omitempty"`
	// Methods lists every method body in the prompt with its version: the
	// method that ran, and every callee inlined into its prompt, including
	// those offered and never called (§8.3).
	Methods []MethodRef `json:"methods"`
}

// JSON returns the inputs as the JSON the column holds. Args and Methods
// are written as {} and [] when empty, never null, so a reader need not
// tell "none" from "missing".
func (in Inputs) JSON() (json.RawMessage, error) {
	if in.Args == nil {
		in.Args = map[string]any{}
	}
	if in.Methods == nil {
		in.Methods = []MethodRef{}
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, fmt.Errorf("exec: writing an execution's inputs: %w", err)
	}
	return raw, nil
}

// NLRun describes one natural-language execution, for LogNL to write.
type NLRun struct {
	ID         string    // the execution's UUID
	Invocation string    // shared by every execution in the call tree (§8.6)
	Parent     string    // the calling execution's ID; "" for the root
	Seq        int64     // position in call order (§8.6)
	Time       time.Time // when it ran
	// Method is the method that ran, at the version that ran.
	Method MethodRef
	// Template is the prompt template's version (§5, prompt_tmpl).
	Template string
	// Snapshot is the state snapshot in the prompt, as JSON (§7.7 item 4).
	// LogNL stores it in canonical form under its hash.
	Snapshot json.RawMessage
	// Inputs are the bindings, arguments, draws and method versions.
	Inputs Inputs
	// Model is the model that answered, or, if no answer came, the model
	// that was asked.
	Model string
	// RawOutput is what the model returned, verbatim, or, if no answer
	// came, the error that stopped it (such as a timeout).
	RawOutput string
	// Effects are the validated effects committed, as JSON; "" means none
	// ([]).
	Effects string
	// Verdict is the execution's outcome, such as "committed" or
	// "rejected:contract" (§5).
	Verdict string
	// Usage and Latency come from the Completion, when there was one; nil
	// leaves the columns NULL.
	Usage   *Usage
	Latency *time.Duration
}

// FromCompletion fills in the fields of r that come from a completion: the
// model, the raw output, the token counts and the latency.
func (r *NLRun) FromCompletion(c Completion) {
	r.Model = c.Model
	r.RawOutput = c.Text
	u, l := c.Usage, c.Latency
	r.Usage, r.Latency = &u, &l
}

// LogNL writes one natural-language executions row and its snapshot (§5):
// the snapshot first, in canonical form, compressed, under its hash, and
// then the row naming that hash. Writing the snapshot first means a row
// never names a snapshot that is not there; a snapshot written for a row
// that then fails to be written is harmless, because snapshots are shared
// by hash. It returns the row as written.
func LogNL(ctx context.Context, st store.Store, r NLRun) (store.Execution, error) {
	switch {
	case r.ID == "" || r.Invocation == "":
		return store.Execution{}, errors.New("exec: an execution needs an ID and an invocation")
	case r.Method.Name == "":
		return store.Execution{}, errors.New("exec: an execution needs the method that ran")
	case r.Model == "":
		return store.Execution{}, errors.New("exec: a natural-language execution needs its model")
	case r.Template == "":
		return store.Execution{}, errors.New("exec: a natural-language execution needs its prompt template")
	case r.Verdict == "":
		return store.Execution{}, errors.New("exec: an execution needs a verdict")
	case len(r.Snapshot) == 0:
		return store.Execution{}, errors.New("exec: a natural-language execution needs its snapshot")
	}
	hash, err := PutSnapshot(ctx, st, r.Snapshot)
	if err != nil {
		return store.Execution{}, err
	}
	inputs, err := r.Inputs.JSON()
	if err != nil {
		return store.Execution{}, err
	}
	effects := r.Effects
	if effects == "" {
		effects = "[]"
	}
	rec := store.Execution{
		ID: r.ID, Invocation: r.Invocation, Parent: r.Parent, Seq: r.Seq, Time: r.Time,
		MethodObj: r.Method.Obj, MethodName: r.Method.Name, MethodVer: r.Method.Version,
		Model: r.Model, SnapshotRef: hash, PromptTmpl: r.Template,
		RawOutput: r.RawOutput, Effects: effects, Verdict: r.Verdict,
		Inputs: world.JSONValue(inputs),
	}
	if r.Usage != nil {
		in, out := r.Usage.PromptTokens(), r.Usage.OutputTokens
		rec.InTokens, rec.OutTokens = &in, &out
	}
	if r.Latency != nil {
		ms := r.Latency.Milliseconds()
		rec.LatencyMS = &ms
	}
	if err := st.AppendExecution(ctx, rec); err != nil {
		return store.Execution{}, fmt.Errorf("exec: logging execution %s: %w", r.ID, err)
	}
	return rec, nil
}
