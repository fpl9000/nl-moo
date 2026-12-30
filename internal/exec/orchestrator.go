// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package exec

// The orchestrator (§3.1, §16 steps 2 to 5): it runs one invocation of a
// natural-language method, off the writer goroutine.
//
//  1. It takes a published snapshot, builds the method's snapshot and read
//     set (build.go), and builds the sealed prompt (prompt.go).
//  2. It asks the interpreter, with a 30-second timeout (§14.3) and the
//     interactive priority (§15.4).
//  3. It parses the answer strictly (§7.4, step 1; plan C4, decided Dec
//     26, 2026: plain JSON, with one fenced block accepted) and hands the
//     document to the engine, which validates it against the snapshot and
//     again against the current world, checks freshness, and commits
//     (engine.CommitEffects, §7.4 steps 2 to 6).
//  4. When the read set has gone stale in a way that matters, it rebuilds
//     the prompt from a fresh snapshot and runs once more; a second stale
//     run fizzles (§6).
//  5. When the inference cannot happen, because there is no interpreter
//     (mechanical_only), the API fails, or the request times out, it runs
//     the method's fallback rule, or the nearest ancestor's rule of the
//     same name, through the engine (§4.3, "Fallback rules"). With no
//     rule, the player reads "Nothing happens right now.", except that a
//     timeout with no fallback is a failure and fizzles (§8.6).
//
// Every inference is logged as an executions row with its snapshot (§5),
// whatever its verdict, and so is every accept method the document's moves
// ran. A fizzle shows the player the object's fizzle_msg and sends a
// diagnostic to the owner of the object whose method failed (§7.4).
//
// M9 runs an NL method at the root of an invocation only. A document that
// calls another method is rejected, because calls from NL methods, with
// their sequence points and tool results, are M11's.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
	"unicode"

	"github.com/fpl9000/nl-moo/internal/contract"
	"github.com/fpl9000/nl-moo/internal/engine"
	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/parser"
	"github.com/fpl9000/nl-moo/internal/store"
	"github.com/fpl9000/nl-moo/internal/world"
)

// DefaultTimeout is how long one inference may take before the method's
// fallback runs (§14.3: "default 30 s").
const DefaultTimeout = 30 * time.Second

// NLDraws is how many random values the server supplies to an NL method
// whose contract sets random (§7.6). The design gives no number for NL
// methods; this is the most a rule may ask for (§4.5, "Limits").
const NLDraws = 8

// NoRuleText is what the player reads when an NL method cannot run and has
// no fallback rule anywhere on its chain (§4.3, "Fallback rules").
const NoRuleText = "Nothing happens right now."

// Verdicts of NL executions rows beyond the validator's (§5).
const (
	VerdictCommitted = "committed"
	VerdictRefused   = "refused"
	// VerdictStale: the run's read set had gone stale in a way that
	// matters, so it was not committed and the method ran again (§6).
	VerdictStale = "stale"
	// VerdictFizzledStale: the re-execution went stale too, and the
	// invocation fizzled (§6, "Fizzle on second conflict").
	VerdictFizzledStale = "fizzled:stale"
	// VerdictTimeout and VerdictError: no answer came, because the
	// request timed out or the API failed. The fallback ran in its place,
	// if there was one.
	VerdictTimeout = "failed:timeout"
	VerdictError   = "failed:error"
	// VerdictCancelled: the invocation was abandoned, as when the server
	// shut down while the inference was in flight.
	VerdictCancelled = "cancelled"
)

// Orchestrator runs natural-language methods.
type Orchestrator struct {
	// Engine is the single writer, which commits.
	Engine *engine.Engine
	// Interp is the interpreter. nil means there is none, because the
	// server runs mechanical_only (§14.4; plan A3): every NL method then
	// runs its fallback.
	Interp Interpreter
	// Store receives the executions rows and snapshots (§5).
	Store store.Store
	// Timeout is how long one inference may take; 0 means DefaultTimeout,
	// and a negative value means no limit, which the server uses with the
	// manual provider of design §14.5, whose answers take minutes.
	Timeout time.Duration
	// ModelFor names the model that serves a care level, for the rows of
	// inferences that got no answer, which have no model to report. nil
	// records the care level itself.
	ModelFor func(world.CareLevel) string
}

// Request is one invocation of an NL method: a typed command whose method
// the engine reported as needing the interpreter (mech.NeedsInference).
type Request struct {
	This    world.ObjID // the object the method was found through
	Definer world.ObjID // the object defining the method the parser chose; 0 for the nearest
	Method  string
	Caller  world.ObjID
	Dobj    world.ObjID
	Iobj    world.ObjID
	Prep    *string
	// Args are the command's arguments as JSON: for a typed command, the
	// words as typed, as strings.
	Args map[string]json.RawMessage
	// Typed marks a command a player typed (§9.1): RunsAs: player then
	// takes effect, and the fizzle goes to Caller.
	Typed bool
	// Actor is each event's actor, usually the typing player.
	Actor world.ObjID
	// Snapshot is the published state the parser matched the command
	// against (engine.InvokeResult.Snapshot from engine.Dispatch). The
	// first inference is built from it, and its read set records stamps
	// from it, so a commit that lands between the match and the start of
	// the run shows up as stale at commit time (design §6, step 1, and
	// §9.1, "When names are matched"), rather than being folded into the
	// starting state where nothing would notice it (issue #95). nil takes
	// the latest published snapshot when the run starts, for callers that
	// matched nothing. A re-execution after a stale first run always takes
	// a fresh snapshot.
	Snapshot *engine.Snapshot
}

// Outcome is how an invocation ended.
type Outcome int

const (
	// Committed: the document was committed, with its effects and
	// messages. A method that refused in the fiction is Refused instead.
	Committed Outcome = iota + 1
	// Refused: nothing changed and the refusal's messages were delivered:
	// the method refused (§7.3), a destination's accept refused a move
	// (§4.3), a method acting as the player tried what the player may not
	// do (§4.4), or there was no rule to fall back to.
	Refused
	// Fizzled: the invocation failed (§8.6): the player read the object's
	// fizzle_msg and the owner received a diagnostic.
	Fizzled
	// FellBack: the inference could not happen and a fallback rule ran
	// through the engine, which committed, refused or fizzled it; see
	// Result.Fallback.
	FellBack
	// Cancelled: the context ended first, as when the server shut down.
	Cancelled
)

func (o Outcome) String() string {
	switch o {
	case Committed:
		return "committed"
	case Refused:
		return "refused"
	case Fizzled:
		return "fizzled"
	case FellBack:
		return "fell back"
	case Cancelled:
		return "cancelled"
	}
	return fmt.Sprintf("Outcome(%d)", int(o))
}

// Result reports what Run did.
type Result struct {
	Outcome Outcome
	// Invocation is the ID every executions row of the invocation shares.
	Invocation string
	// Runs are the NL executions rows written, in order: one per
	// inference, so two when the first went stale.
	Runs []store.Execution
	// Detail says in one line why it refused, fizzled or fell back.
	Detail string
	// Fallback is the engine's result when a fallback rule ran.
	Fallback *engine.InvokeResult
}

// Run runs one invocation of an NL method. The error is non-nil only when
// the engine or the store failed; every failure of the method itself is a
// Result.
func (o *Orchestrator) Run(ctx context.Context, req Request) (*Result, error) {
	r := &run{o: o, req: req, res: &Result{Invocation: o.Engine.NewID()}}
	return r.res, r.start(ctx)
}

// run is the state of one Run.
type run struct {
	o   *Orchestrator
	req Request
	res *Result
	seq int64 // the seq of the next executions row

	m         world.Method
	def       world.ObjID
	c         *contract.EffectContract
	principal world.PlayerID
	acting    bool
	draws     []float64

	// reached are the objects of a typed command that were in the
	// player's reach in the snapshot the run started from (see
	// matchedInReach), and reachedIn is that snapshot's world, for their
	// names. Each commit checks they are still in reach (recheck).
	reached   []world.ObjID
	reachedIn *world.World
}

// start finds the method and runs it. The first attempt runs against the
// snapshot of the match, when the request carries one (see
// Request.Snapshot), and later attempts against a fresh one.
func (r *run) start(ctx context.Context) error {
	snap := r.req.Snapshot
	if snap == nil {
		snap = r.o.Engine.Snapshot()
	}
	w := snap.World
	m, def, err := lookupMethod(w, r.req)
	if err != nil {
		return r.fizzle(ctx, string(contract.RejectedPerms), err.Error(), "")
	}
	r.m, r.def = m, def
	r.reached, r.reachedIn = r.matchedInReach(w), w
	if k, kerr := m.Kind(); kerr != nil || k != world.NaturalLanguage {
		// Not an NL method after all (it changed since the parser saw
		// it, which can happen only when the request carries no snapshot
		// of the match): run it as the engine runs any method.
		ir, err := r.o.Engine.Invoke(ctx, r.invokeRequest(false))
		if err != nil {
			return err
		}
		r.res.Outcome, r.res.Fallback = FellBack, ir
		r.res.Detail = "the method is no longer a natural-language method"
		return nil
	}
	if r.c, err = contract.ParseContract(m.Contract); err != nil {
		return r.fizzle(ctx, string(contract.RejectedContract),
			fmt.Sprintf("the contract of %v:%s is malformed: %v", def, m.Name, err), "")
	}
	// Whose authority (§4.4): the method's owner, or the typing player for
	// a method that acts as that player.
	r.principal = m.Owner
	if r.c.RunsAs == contract.RunsAsPlayer {
		switch {
		case !r.req.Typed:
			return r.fizzle(ctx, string(contract.RejectedContract), fmt.Sprintf(
				"%v:%s acts as the typing player, so only a typed command may run it (§4.4)", r.req.This, m.Name), "")
		case !w.IsWizard(m.Owner):
			return r.fizzle(ctx, string(contract.RejectedPerms), fmt.Sprintf(
				"%v:%s acts as the typing player, and its owner %v is no longer a wizard (§4.4)", def, m.Name, m.Owner), "")
		}
		r.principal, r.acting = r.req.Caller, true
	}
	if r.o.Interp == nil {
		return r.fallback(ctx, false, "no interpreter is available (mechanical_only)", "")
	}
	if r.c.Random {
		for range NLDraws {
			r.draws = append(r.draws, r.o.Engine.Rand())
		}
	}
	for attempt := 1; ; attempt++ {
		done, err := r.attempt(ctx, snap, attempt)
		if done || err != nil {
			return err
		}
		snap = r.o.Engine.Snapshot()
	}
}

// matchedInReach returns the objects of a typed command that the match
// found in the player's reach: the object the method was found through,
// the direct object and the indirect object, each once, in that order,
// when it is in the player's reach in w, the world the match saw. An
// object a command named by number or $name from out of reach (§9.1, step
// 4) is left out, since it was never in reach. A command nobody typed has
// no match, and nothing is returned.
func (r *run) matchedInReach(w *world.World) []world.ObjID {
	if !r.req.Typed {
		return nil
	}
	var out []world.ObjID
	for _, id := range []world.ObjID{r.req.This, r.req.Dobj, r.req.Iobj} {
		if id == world.Nothing || id == 0 || slices.Contains(out, id) {
			continue
		}
		if parser.InReach(w, r.req.Caller, id) {
			out = append(out, id)
		}
	}
	return out
}

// recheck is the check of §9.1, "When names are matched", that runs on the
// writer goroutine when an execution commits (engine.EffectsRequest.Recheck):
// every object the match found in the player's reach must still be there.
// If one is not, as when Michelle took the lamp while Fran's rub was being
// interpreted, nothing commits and the player reads a refusal naming it.
// The read set cannot be relied on for this, because a method's Reads need
// not cover where the objects of the command are. It returns nil when there
// is nothing to check.
func (r *run) recheck() func(w *world.World) *contract.Outcome {
	if len(r.reached) == 0 {
		return nil
	}
	caller := r.req.Caller
	return func(w *world.World) *contract.Outcome {
		for _, id := range r.reached {
			if parser.InReach(w, caller, id) {
				continue
			}
			// Named as the player saw it when the command matched, since
			// the object may since have been renamed or recycled.
			name := mech.RenderThe(r.reachedIn, id)
			if name == "" {
				name = "that"
			}
			return &contract.Outcome{Verdict: contract.Refused,
				Detail:  fmt.Sprintf("%v left the reach of %v between the match and the commit (§9.1)", id, caller),
				Refusal: upperFirst(name) + " is no longer within your reach."}
		}
		return nil
	}
}

// upperFirst capitalizes the first letter of s, for a name that begins a
// sentence.
func upperFirst(s string) string {
	for i, c := range s {
		return string(unicode.ToUpper(c)) + s[i+len(string(c)):]
	}
	return s
}

// lookupMethod finds the method a request names: on Definer when the
// parser chose it there, which must be This or one of its ancestors, and
// otherwise the nearest one named Method on This's chain.
func lookupMethod(w *world.World, req Request) (world.Method, world.ObjID, error) {
	if req.Definer == 0 || req.Definer == world.Nothing || req.Definer == req.This {
		return w.LookupMethod(req.This, req.Method)
	}
	anc, err := w.Ancestors(req.This)
	if err != nil {
		return world.Method{}, world.Nothing, err
	}
	for _, a := range anc {
		if a == req.Definer {
			return w.LookupMethod(a, req.Method)
		}
	}
	return world.Method{}, world.Nothing, fmt.Errorf("%v has no method named %q on %v", req.This, req.Method, req.Definer)
}

// bindings are the request's roots for the validator and the snapshot.
func (r *run) bindings() contract.Bindings {
	args := r.req.Args
	if args == nil {
		args = map[string]json.RawMessage{}
	}
	return contract.Bindings{This: r.req.This, Caller: r.req.Caller, Dobj: r.req.Dobj, Iobj: r.req.Iobj, Args: args}
}

// inputs are the run's inputs column (§5).
func (r *run) inputs() Inputs {
	in := Inputs{This: r.req.This, Caller: r.req.Caller, Dobj: r.req.Dobj, Iobj: r.req.Iobj,
		Args: map[string]any{}, Draws: r.draws,
		Methods: []MethodRef{{Obj: r.def, Name: r.m.Name, Version: r.m.Version}}}
	if r.req.Prep != nil {
		in.Prep = *r.req.Prep
	}
	if r.req.Typed {
		p := r.req.Caller
		in.Player = &p
	}
	if r.acting {
		p := r.principal
		in.ActingAs = &p
	}
	for k, raw := range r.req.Args {
		if v, err := decode(raw); err == nil {
			in.Args[k] = v
		}
	}
	return in
}

// attempt runs one inference against snap and settles it. It reports done
// when the invocation is over, and false when it went stale on its first
// attempt and must run again.
func (r *run) attempt(ctx context.Context, snap *engine.Snapshot, attempt int) (bool, error) {
	reads := snap.NewReadSet()
	bd := r.bindings()
	player := world.Nothing
	if r.req.Typed {
		player = r.req.Caller
	}
	snapshot, err := BuildSnapshot(SnapshotInput{World: snap.World, Principal: r.principal, Bindings: bd,
		Player: player, Contract: r.c, Reads: r.m.Reads, Recorder: reads})
	if err != nil {
		return true, err
	}
	in := r.inputs()
	prompt, err := BuildPrompt(TemplateNL1, MethodForPrompt(r.def, r.m), snapshot, in)
	if err != nil {
		return true, err
	}
	row := NLRun{ID: r.o.Engine.NewID(), Invocation: r.res.Invocation, Seq: r.seq,
		Method:   MethodRef{Obj: r.def, Name: r.m.Name, Version: r.m.Version},
		Template: prompt.Template, Snapshot: snapshot, Inputs: in}
	r.seq++

	timeout := r.o.Timeout
	if timeout == 0 {
		timeout = DefaultTimeout
	}
	var ictx context.Context
	var cancel context.CancelFunc
	if pctx := WithPriority(ctx, PriorityInteractive); timeout > 0 {
		ictx, cancel = context.WithTimeout(pctx, timeout)
	} else {
		ictx, cancel = context.WithCancel(pctx) // no limit (Timeout < 0)
	}
	comp, err := r.o.Interp.Complete(ictx, prompt, r.m.Care)
	timedOut := errors.Is(ictx.Err(), context.DeadlineExceeded)
	cancel()

	if err != nil {
		row.Model = r.modelFor()
		row.RawOutput = err.Error()
		if ctx.Err() != nil {
			// The invocation itself was abandoned (the server is shutting
			// down, say); nobody is waiting for it.
			row.Verdict = VerdictCancelled
			r.res.Outcome, r.res.Detail = Cancelled, ctx.Err().Error()
			return true, r.log(context.WithoutCancel(ctx), &row, nil, "")
		}
		row.Verdict = VerdictError
		why := "the interpreter failed: " + err.Error()
		if timedOut {
			row.Verdict = VerdictTimeout
			why = fmt.Sprintf("the inference took longer than %v", timeout)
		}
		if err := r.log(ctx, &row, nil, ""); err != nil {
			return true, err
		}
		return true, r.fallback(ctx, timedOut, why, row.ID)
	}
	row.FromCompletion(comp)
	if row.Model == "" {
		row.Model = r.modelFor()
	}

	// Step 1: parse strictly (plan C4).
	doc, verdict, detail := parseAnswer(comp)
	if verdict != "" {
		row.Verdict = verdict
		if err := r.fizzle(ctx, verdict, detail, row.ID); err != nil {
			return true, err
		}
		return true, r.log(ctx, &row, nil, "")
	}

	// Steps 2 to 6.
	er, err := r.o.Engine.CommitEffects(ctx, engine.EffectsRequest{
		Input: contract.Input{Contract: r.c, Doc: doc, Bindings: bd, Principal: r.principal, ActingAsPlayer: r.acting, TypedRoot: r.req.Typed},
		Reads: reads, Actor: r.req.Actor, RunAccept: true, Recheck: r.recheck(),
	})
	if err != nil {
		return true, err
	}
	switch er.Status {
	case engine.StatusCommitted:
		row.Verdict, row.Effects = VerdictCommitted, effectsJSON(er.Outcome.Effects)
		r.res.Outcome = Committed
		if doc.Result == contract.ResultRefuse {
			row.Verdict, r.res.Outcome = VerdictRefused, Refused
			if doc.Reason != nil {
				r.res.Detail = *doc.Reason
			}
		}
		return true, r.log(ctx, &row, er.Accept, mech.VerdictCommitted)

	case engine.StatusRefused:
		row.Verdict = VerdictRefused
		r.res.Outcome, r.res.Detail = Refused, er.Outcome.Detail
		msgs := er.Outcome.RefusalMessages
		if msgs == nil && er.Outcome.Refusal != "" && r.req.Typed {
			p := r.req.Caller
			msgs = []contract.ResolvedMessage{{Message: contract.Message{Scope: p.String(), Text: er.Outcome.Refusal}, ScopeID: p}}
		}
		if len(msgs) > 0 {
			if _, err := r.o.Engine.Notify(ctx, engine.NoticeRequest{This: r.req.This, Messages: msgs, Actor: r.req.Actor}); err != nil {
				return true, err
			}
		}
		return true, r.log(ctx, &row, er.Accept, mech.VerdictCancelled)

	case engine.StatusStale:
		if attempt == 1 {
			row.Verdict = VerdictStale
			return false, r.log(ctx, &row, er.Accept, mech.VerdictCancelled)
		}
		row.Verdict = VerdictFizzledStale
		if err := r.fizzle(ctx, VerdictFizzledStale, "the world changed during the inference, twice: "+er.Reason, row.ID); err != nil {
			return true, err
		}
		return true, r.log(ctx, &row, er.Accept, mech.VerdictCancelled)

	default: // engine.StatusRejected
		row.Verdict = string(er.Outcome.Verdict)
		if er.Accept != nil && er.Accept.Failure() != nil {
			// An accept method failed: its owner gets the diagnostic,
			// because that is what is broken (§7.4).
			f := er.Accept.Failure()
			rows, err := r.logRows(ctx, &row, er.Accept, mech.VerdictCancelled)
			if err != nil {
				return true, err
			}
			execID := row.ID
			if f.Exec >= 0 && f.Exec < len(rows) {
				execID = rows[f.Exec]
			}
			r.res.Outcome, r.res.Detail = Fizzled, f.Detail
			_, err = r.o.Engine.Notify(ctx, engine.NoticeRequest{Fizzle: true, Typed: r.req.Typed, Caller: r.req.Caller,
				FizzleThis: r.req.This, Diagnostic: f, ExecID: execID, Actor: r.req.Actor})
			return true, err
		}
		if err := r.fizzle(ctx, string(er.Outcome.Verdict), er.Outcome.Detail, row.ID); err != nil {
			return true, err
		}
		return true, r.log(ctx, &row, er.Accept, mech.VerdictCancelled)
	}
}

// parseAnswer runs step 1 of the validator on the model's answer: it
// extracts the document (the answer alone, or one fenced block in prose),
// parses it strictly, and rejects what M9 cannot run. It returns the
// document, or a rejection verdict and its detail.
func parseAnswer(comp Completion) (*contract.EffectsDoc, string, string) {
	why := ""
	switch comp.StopReason {
	case "", "end_turn", "stop_sequence":
	case "max_tokens":
		why = " (the model stopped at its output cap)"
	case "refusal":
		why = " (the model declined to answer)"
	default:
		why = fmt.Sprintf(" (the model stopped with %q)", comp.StopReason)
	}
	data, err := contract.ExtractJSON([]byte(comp.Text))
	if err != nil {
		return nil, string(contract.RejectedParse), err.Error() + why
	}
	doc, err := contract.ParseEffectsDoc(data)
	if err != nil {
		return nil, string(contract.RejectedParse), err.Error() + why
	}
	for i, e := range doc.Effects {
		if e.Op == contract.OpCall {
			return nil, string(contract.RejectedContract), fmt.Sprintf(
				"effects[%d] calls %s on %s, but a natural-language method cannot call other methods in this version", i, e.Method, e.Obj)
		}
	}
	return doc, "", ""
}

// effectsJSON writes committed effects for the executions log, with every
// target resolved to the object number the commit used.
func effectsJSON(effects []contract.ResolvedEffect) string {
	out := make([]map[string]any, 0, len(effects))
	for _, e := range effects {
		m := map[string]any{"op": e.Op}
		switch e.Op {
		case contract.OpSetProp:
			m["obj"], m["prop"], m["value"] = e.Target.String(), e.Prop, e.Value
		case contract.OpMove:
			m["obj"], m["to"] = e.Target.String(), e.Dest.String()
		case contract.OpCreate:
			m["ref"], m["obj"], m["parent"], m["name"], m["owner"] = e.Ref, e.NewID.String(), e.Parent.String(), e.Name, e.Owner.String()
		}
		out = append(out, m)
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "[]"
	}
	return string(b)
}

// modelFor names the model for a row with no answer.
func (r *run) modelFor() string {
	if r.o.ModelFor != nil {
		if m := r.o.ModelFor(r.m.Care); m != "" {
			return m
		}
	}
	return "care:" + string(r.m.Care)
}

// failure builds the failure whose diagnostic goes to the owner of the
// object whose method failed: the object it was found through (§7.4).
func (r *run) failure(verdict, detail string) *mech.Failure {
	owner := world.Nothing
	if o, ok := r.o.Engine.Snapshot().World.Object(r.req.This); ok {
		owner = o.Owner
	}
	name := r.req.Method
	if r.m.Name != "" {
		name = r.m.Name
	}
	return &mech.Failure{Exec: -1, This: r.req.This, Method: name, Owner: owner, Verdict: verdict, Detail: detail}
}

// fizzle ends the invocation as a failure: the player reads the object's
// fizzle_msg and the owner a diagnostic naming the executions row execID
// (§7.4).
func (r *run) fizzle(ctx context.Context, verdict, detail, execID string) error {
	r.res.Outcome, r.res.Detail = Fizzled, detail
	_, err := r.o.Engine.Notify(ctx, engine.NoticeRequest{Fizzle: true, Typed: r.req.Typed, Caller: r.req.Caller,
		FizzleThis: r.req.This, Diagnostic: r.failure(verdict, detail), ExecID: execID, Actor: r.req.Actor})
	return err
}

// invokeRequest is the request for the engine to run the method itself,
// or, with fallback, its fallback rule.
func (r *run) invokeRequest(fallback bool) engine.InvokeRequest {
	return engine.InvokeRequest{This: r.req.This, Definer: r.req.Definer, Method: r.req.Method, Caller: r.req.Caller,
		Dobj: r.req.Dobj, Iobj: r.req.Iobj, Prep: r.req.Prep, Args: r.req.Args, Typed: r.req.Typed, Actor: r.req.Actor,
		Fallback: fallback, Invocation: r.res.Invocation, SeqBase: r.seq}
}

// fallback runs when the inference cannot happen (§4.3, "Fallback rules"):
// the method's fallback rule, or the nearest ancestor's rule of the same
// name, through the engine; with neither, the terse refusal, or for a
// timeout a fizzle (§8.6). A high-care method never falls back (§4.3).
// why says why the inference could not happen, and execID names its row,
// if one was written.
func (r *run) fallback(ctx context.Context, timedOut bool, why, execID string) error {
	r.res.Detail = why
	if r.m.Care != world.CareHigh {
		ir, err := r.o.Engine.Invoke(ctx, r.invokeRequest(true))
		if err != nil {
			return err
		}
		switch ir.Status {
		case mech.NoRule:
			// Nothing to fall back to; below.
		case mech.NeedsInference:
			// The fallback rule called an NL method, which a fallback
			// cannot run until M11 (§4.5, "Calls").
			r.res.Fallback = ir
			return r.fizzle(ctx, mech.VerdictEval, why+"; the fallback rule calls a natural-language method, which a fallback cannot run in this version", execID)
		default:
			r.res.Outcome, r.res.Fallback = FellBack, ir
			return nil
		}
	}
	if timedOut {
		return r.fizzle(ctx, VerdictTimeout, why+", and the method has no fallback rule", execID)
	}
	r.res.Outcome = Refused
	if !r.req.Typed {
		return nil
	}
	p := r.req.Caller
	if o, ok := r.o.Engine.Snapshot().World.Object(p); !ok || !o.Flags.Has(world.FlagPlayer) {
		return nil
	}
	_, err := r.o.Engine.Notify(ctx, engine.NoticeRequest{This: r.req.This, Actor: r.req.Actor,
		Messages: []contract.ResolvedMessage{{Message: contract.Message{Scope: p.String(), Text: NoRuleText}, ScopeID: p}}})
	return err
}

// log writes an NL row and the rows of the accept methods its document's
// moves ran, whose verdict, when they have none of their own, is rest.
func (r *run) log(ctx context.Context, row *NLRun, acc *mech.Acceptor, rest string) error {
	_, err := r.logRows(ctx, row, acc, rest)
	return err
}

// logRows is log, returning the accept rows' IDs in order.
func (r *run) logRows(ctx context.Context, row *NLRun, acc *mech.Acceptor, rest string) ([]string, error) {
	row.Time = r.o.Engine.Now()
	rec, err := LogNL(ctx, r.o.Store, *row)
	if err != nil {
		return nil, err
	}
	r.res.Runs = append(r.res.Runs, rec)
	if acc == nil {
		return nil, nil
	}
	execs := acc.Executions(rest)
	ids := make([]string, len(execs))
	for i := range execs {
		ids[i] = r.o.Engine.NewID()
	}
	for i, x := range execs {
		parent := row.ID
		if x.Parent >= 1 && x.Parent-1 < len(ids) {
			parent = ids[x.Parent-1]
		}
		effects := string(x.Effects)
		if effects == "" {
			effects = "[]"
		}
		inputs := world.JSONValue(x.Inputs)
		if len(inputs) == 0 {
			inputs = world.JSONValue("{}")
		}
		err := r.o.Store.AppendExecution(ctx, store.Execution{
			ID: ids[i], Invocation: r.res.Invocation, Parent: parent, Seq: r.seq, Time: row.Time,
			MethodObj: x.Definer, MethodName: x.Name, MethodVer: x.Version, Model: engine.ModelMechanical,
			RawOutput: x.Raw, Effects: effects, Verdict: x.Verdict, Inputs: inputs,
		})
		if err != nil {
			return nil, fmt.Errorf("exec: logging an accept execution: %w", err)
		}
		r.seq++
	}
	return ids, nil
}
