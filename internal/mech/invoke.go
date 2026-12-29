// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package mech

// This file runs a call tree of mechanical methods (§4.5, "Evaluation" and
// "Calls"; §8.6). Invoke is a pure function of the world it is given: it
// never changes that world, and it returns the world to commit, the events'
// raw material in call order, and a record of every execution. The engine
// (internal/engine) runs it on the writer goroutine against live state and
// commits the result, so a mechanical tree never conflicts with another
// write and needs no freshness check (§4.5).
//
// One execution goes like this (§4.5, "Evaluation"):
//
//  1. Bind this, caller, dobj, iobj, prep, args and event.
//  2. Draw the rule's server random values, if it asks for any (§7.6).
//  3. Select the first case whose guard is true, else the else outcome,
//     else the default refusal ("You can't do that." to caller).
//  4. Instantiate the outcome's effects and messages, in order, against the
//     state at the most recent sequence point. A call is a sequence point:
//     the effects before it are checked by the validator and applied to the
//     invocation's overlay, the callee runs against the overlay, and what
//     follows the call, its then branches included, sees the state the
//     callee left (§8.6).
//  5. The instantiated effects and messages form an effects document of
//     exactly the shape an inference produces, which the validator checks
//     run by run (contract.Session), so there is one enforcement path
//     (§7.4).
//
// The tree is all-or-nothing (§8.6). A refusal anywhere cancels it and
// delivers only the refusing execution's messages, unless the call that
// reached the refusing callee matched a CallRule marked may_refuse, in which
// case the caller's then branches see result.status "refuse" and go on. A
// failure (a rejection by the validator, an evaluation error, an exceeded
// limit) cancels the tree even under may_refuse, and is a fizzle with a
// diagnostic to the owner of the object whose method failed (§7.4).
//
// A tree that reaches a natural-language method is abandoned, and the engine
// reports that it needs the interpreter, which arrives with M8; M8 reruns
// the whole tree in the orchestrator (§4.5, "Calls"). Nothing about an
// abandoned attempt is kept.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fpl9000/nl-moo/internal/contract"
	"github.com/fpl9000/nl-moo/internal/world"
)

// Request is one invocation of a method.
type Request struct {
	// World is the state the invocation runs against: the live world, on
	// the engine's writer goroutine. Invoke never changes it.
	World *world.World
	// This is the object the method was found through, and Method its name.
	This   world.ObjID
	Method string
	// Caller is who invoked it: the player, for a typed command.
	Caller world.ObjID
	// Dobj, Iobj, Prep and Args are the command's bindings (§9.1). Prep is
	// nil when the command has no preposition, and Args holds named
	// values: for a typed command the words as typed, which stay strings
	// even when they look like object numbers; for anything else, JSON
	// values, where a string that is an object number is a reference.
	Dobj, Iobj world.ObjID
	Prep       *string
	Args       map[string]json.RawMessage
	// Typed marks a command that a player typed and stage 1 of the parser
	// matched (§9.1). Only then does a method whose contract sets RunsAs:
	// player act as that player, Caller (§4.4).
	Typed bool
	// Definer, when not zero or Nothing, is the object on This's parent
	// chain (This itself included) that defines the method the parser
	// chose. A typed command needs it because the parser picks a method by
	// its name or alias and its signature (§9.1, step 5), and a nearer
	// method of the same name with a signature that does not fit must not
	// be run in its place. Zero means the nearest method named Method.
	Definer world.ObjID
	// Rand supplies the server's random draws (§7.6), uniform in [0, 1).
	// It is one of the plan's determinism seams; nil makes a rule that
	// asks for draws an evaluation error.
	Rand func() float64
	// Fallback runs the root method's fallback rule in place of its body,
	// for an NL method whose inference cannot happen (§4.3, "Fallback
	// rules"): the method's own rule, or else the nearest ancestor's rule
	// of the same name, run with this still bound to This and with that
	// ancestor method's contract. When there is no such rule, Invoke
	// returns the status NoRule and runs nothing. A mechanical root runs
	// as usual.
	Fallback bool
}

// Status is how an invocation ended.
type Status int

const (
	// Done: the tree ran to the end and its result is ok. Commit After.
	Done Status = iota + 1
	// Refused: a refusal cancelled the tree (§8.6). Nothing changes, and
	// Segments holds the refusing execution's messages, to deliver.
	Refused
	// Failed: the tree failed (§8.6, "Refusals and failures"). Nothing
	// changes; the typing player sees the fizzle and the owner of
	// Failure.This receives a diagnostic (§7.4).
	Failed
	// NeedsInference: the tree reached a natural-language method, so the
	// attempt was abandoned and must be rerun in the orchestrator (§4.5,
	// "Calls"). Nothing changes and nothing is logged.
	NeedsInference
	// NoRule: a Fallback request found no rule to run, neither the
	// method's own nor an ancestor's (§4.3). Nothing changes and nothing
	// is logged; the caller shows the terse refusal or fizzles.
	NoRule
)

func (s Status) String() string {
	switch s {
	case Done:
		return "done"
	case Refused:
		return "refused"
	case Failed:
		return "failed"
	case NeedsInference:
		return "needs inference"
	case NoRule:
		return "no rule"
	}
	return fmt.Sprintf("Status(%d)", int(s))
}

// Verdicts of the executions log (§5) beyond the validator's: an evaluation
// error and an exceeded limit are rejections of their own kinds, and an
// execution whose tree something else cancelled is "cancelled".
const (
	VerdictCommitted = "committed"
	VerdictRefused   = "refused"
	VerdictCancelled = "cancelled"
	VerdictEval      = "rejected:eval"
	VerdictLimit     = "rejected:limit"
)

// Segment is what one stretch of one execution produced, in call order:
// effects and messages resolved by the validator, and the object whose
// method produced them, which is the speaker of its speech and the "by" of
// its moves (§4.3, §7.3).
type Segment struct {
	This     world.ObjID
	Effects  []contract.ResolvedEffect
	Messages []contract.ResolvedMessage
}

// Execution is one execution's row of the executions log (§5), less what
// the engine adds (its ID, invocation, time and sequence).
type Execution struct {
	Parent  int         // the index of the calling execution, -1 for the root
	Definer world.ObjID // the object that defines the method
	Name    string      // the method's name
	Version int         // the method version that ran
	This    world.ObjID // the object it was found through
	Verdict string      // committed, refused, cancelled, or a rejection
	Raw     string      // the effects document the rule produced, or the error
	Effects json.RawMessage
	Inputs  json.RawMessage // bindings, the typing player, random draws
}

// Failure describes the execution whose failure failed the tree.
type Failure struct {
	Exec    int         // its index in Result.Executions, or -1 before any ran
	This    world.ObjID // the object whose method failed
	Method  string
	Owner   world.PlayerID // the owner of This, who receives the diagnostic
	Verdict string
	Detail  string // one line saying what failed, for the diagnostic
}

// Result is the outcome of Invoke.
type Result struct {
	Status Status
	// After is the world to commit when Status is Done: a fork derived from
	// Request.World, which is unchanged.
	After *world.World
	// Segments are the effects and messages to emit, in call order: for
	// Done, everything the tree committed; for Refused, the refusing
	// execution's messages only.
	Segments []Segment
	// Executions are the tree's executions in call order, for the log.
	// Empty when Status is NeedsInference.
	Executions []Execution
	// Reason is the root's reason (Done) or the refusing execution's
	// (Refused).
	Reason string
	// Value is the root's returned value, or nil. A typed command discards
	// it, but the log keeps it (§7.3).
	Value json.RawMessage
	// Failure is set when Status is Failed.
	Failure *Failure
}

// lookupRoot finds the method an invocation starts with: the one named
// req.Method on req.Definer when the parser chose it there, which must be
// req.This or one of its ancestors, and otherwise the nearest one named
// req.Method on req.This's parent chain.
func lookupRoot(req Request) (world.Method, world.ObjID, error) {
	if req.Definer == 0 || req.Definer == world.Nothing || req.Definer == req.This {
		return req.World.LookupMethod(req.This, req.Method)
	}
	anc, err := req.World.Ancestors(req.This)
	if err != nil {
		return world.Method{}, world.Nothing, err
	}
	for _, a := range anc {
		if a == req.Definer {
			return req.World.LookupMethod(a, req.Method)
		}
	}
	return world.Method{}, world.Nothing, fmt.Errorf("%v is not an ancestor of %v", req.Definer, req.This)
}

// Invoke runs one invocation's call tree against req.World.
func Invoke(req Request) *Result {
	t := &tree{req: req, rules: map[string]*Rule{}, acceptSegs: map[int][]Segment{}}
	m, def, err := lookupRoot(req)
	if err != nil {
		return t.result(execOut{status: stFail}, &Failure{Exec: -1, This: req.This, Method: req.Method,
			Owner: ownerOf(req.World, req.This), Verdict: string(contract.RejectedPerms),
			Detail: fmt.Sprintf("%v has no method named %q, defined or inherited", req.This, req.Method)})
	}
	b := &binding{this: req.This, caller: req.Caller, dobj: req.Dobj, iobj: req.Iobj, args: map[string]any{}}
	if req.Prep != nil {
		b.prep = *req.Prep
	}
	for k, raw := range req.Args {
		v, err := fromJSON(raw)
		if req.Typed {
			// A typed command's args are the words as typed (§9.1), so a
			// phrase such as "#2077" stays a string, for match() to find.
			var s string
			if json.Unmarshal(raw, &s) == nil {
				v = s
			}
		}
		if err != nil {
			return t.result(execOut{status: stFail}, &Failure{Exec: -1, This: req.This, Method: req.Method,
				Owner: ownerOf(req.World, req.This), Verdict: string(contract.RejectedParse),
				Detail: fmt.Sprintf("args.%s: %v", k, err)})
		}
		b.args[k] = v
	}
	if strings.HasPrefix(m.Signature, contract.SystemSignaturePrefix) && req.Typed {
		return t.result(execOut{status: stFail}, &Failure{Exec: -1, This: req.This, Method: req.Method,
			Owner: ownerOf(req.World, req.This), Verdict: string(contract.RejectedPerms),
			Detail: fmt.Sprintf("%v:%s has a system: signature, which no typed command reaches", req.This, m.Name)})
	}
	ref := methodRef{m: m, definer: def}
	if req.Fallback {
		var ok bool
		if ref, ok = lookupFallback(req.World, m, def); !ok {
			return &Result{Status: NoRule}
		}
	}
	out := t.execute(req.World, ref, b, req.Typed, -1, false)
	return t.result(out, t.failure)
}

// lookupFallback finds the rule an NL method falls back to (§4.3,
// "Fallback rules"): its own fallback rule, or else the nearest method of
// the same name above def on the parent chain that has a rule, whether a
// mechanical method or another NL method's fallback. A mechanical m is its
// own rule. It reports false when there is none.
func lookupFallback(w *world.World, m world.Method, def world.ObjID) (methodRef, bool) {
	hasRule := func(x world.Method) bool {
		k, err := x.Kind()
		return err == nil && (k == world.Mechanical || x.HasFallback())
	}
	if hasRule(m) {
		return methodRef{m: m, definer: def, rule: true}, true
	}
	seen := map[world.ObjID]bool{}
	cur := def
	for !seen[cur] {
		seen[cur] = true
		o, ok := w.Object(cur)
		if !ok || o.Parent == world.Nothing {
			return methodRef{}, false
		}
		am, adef, err := w.LookupMethod(o.Parent, m.Name)
		if err != nil {
			return methodRef{}, false
		}
		if hasRule(am) {
			return methodRef{m: am, definer: adef, rule: true}, true
		}
		cur = adef
	}
	return methodRef{}, false
}

// result builds the Result from the root's outcome.
func (t *tree) result(out execOut, f *Failure) *Result {
	r := &Result{Failure: f}
	finish := func(rest string) {
		for i := range t.execs {
			if t.execs[i].Verdict == "" {
				t.execs[i].Verdict = rest
			}
		}
		r.Executions = t.execs
	}
	switch out.status {
	case stOK:
		r.Status, r.After, r.Segments, r.Reason, r.Value = Done, out.after, out.segs, out.reason, out.value
		finish(VerdictCommitted)
	case stRefuse:
		r.Status, r.Segments, r.Reason = Refused, out.segs, out.reason
		finish(VerdictCancelled)
	case stAbandon:
		r.Status = NeedsInference
		r.Executions = nil
	default:
		r.Status = Failed
		if r.Failure == nil {
			r.Failure = &Failure{Exec: -1, This: t.req.This, Method: t.req.Method, Owner: ownerOf(t.req.World, t.req.This),
				Verdict: VerdictEval, Detail: "the invocation failed"}
		}
		finish(VerdictCancelled)
		// The effects of a failed tree were never committed.
		for i := range t.execs {
			t.execs[i].Effects = nil
		}
	}
	if r.Status == Refused {
		for i := range t.execs {
			if t.execs[i].Verdict != VerdictCommitted {
				t.execs[i].Effects = nil
			}
		}
	}
	return r
}

// ownerOf returns the owner of id in w, or Nothing.
func ownerOf(w *world.World, id world.ObjID) world.PlayerID {
	if o, ok := w.Object(id); ok {
		return o.Owner
	}
	return world.Nothing
}

// tree is the state of one invocation.
type tree struct {
	req     Request
	m       meter
	execs   []Execution
	rules   map[string]*Rule // parsed rules, by their source
	failure *Failure         // the first failure, which is the deepest
	// acceptSegs holds the messages of an accept method that allowed a
	// move, keyed by the moving execution, to be delivered after the run
	// that made the move.
	acceptSegs map[int][]Segment
}

// execStatus is how one execution ended.
type execStatus int

const (
	stOK execStatus = iota + 1
	stRefuse
	stFail
	stAbandon
)

// execOut is how one execution ended, and what it leaves.
type execOut struct {
	status execStatus
	after  *world.World // stOK: the overlay after the execution and its callees
	segs   []Segment    // stOK: its segments and its callees'; stRefuse: the refusal's
	reason string
	value  json.RawMessage
}

// methodRef is a method found by lookup, with the object that defines it.
// rule is set when the method's rule is to be run although it has a prose
// body: an NL method's fallback rule (§4.3, "Fallback rules").
type methodRef struct {
	m       world.Method
	definer world.ObjID
	rule    bool
}

// fail records a failure of execution idx and returns the failed outcome. The
// first failure recorded wins, because it is the deepest: a caller that sees
// its callee fail only passes the failure up.
func (t *tree) fail(idx int, this world.ObjID, method, verdict, detail string) execOut {
	if idx >= 0 {
		t.execs[idx].Verdict = verdict
		t.execs[idx].Raw = detail
	}
	if t.failure == nil {
		t.failure = &Failure{Exec: idx, This: this, Method: method, Owner: ownerOf(t.req.World, this),
			Verdict: verdict, Detail: detail}
	}
	return execOut{status: stFail}
}

// evalFail records an evaluation error, or an exceeded limit, of execution
// idx.
func (t *tree) evalFail(idx int, this world.ObjID, method, where string, err error) execOut {
	verdict := VerdictEval
	if isLimit(err) {
		verdict = VerdictLimit
	}
	return t.fail(idx, this, method, verdict, fmt.Sprintf("%s: %v", where, err))
}

// parse parses a rule, once per invocation.
func (t *tree) parse(src json.RawMessage) (*Rule, error) {
	if r, ok := t.rules[string(src)]; ok {
		return r, nil
	}
	r, err := ParseRule(src)
	if err != nil {
		return nil, err
	}
	t.rules[string(src)] = r
	return r, nil
}

// defaultRefusal is the outcome of a rule none of whose guards is true and
// which has no else (§4.5, "Evaluation", step 3).
var defaultRefusal = func() *Outcome {
	scope, _ := contract.Parse("caller", contract.ObjectSel)
	text, _ := ParseTemplate("You can't do that.")
	return &Outcome{Result: contract.ResultRefuse, where: "the default refusal",
		Messages: []*MessageTmpl{{Scope: scope, Text: text, where: "the default refusal"}}}
}()

// execute runs one execution against state, the overlay as the caller left
// it, which it never changes. acting says whether the execution may act as
// the typing player: for the root, whether the command was typed; for a
// callee, whether its contract sets RunsAs: player, which the validator has
// already allowed. mustBeMechanical is set for accept (§4.3).
func (t *tree) execute(state *world.World, ref methodRef, b *binding, acting bool, parent int, mustBeMechanical bool) execOut {
	m := ref.m
	kind, kerr := m.Kind()
	if kerr == nil && kind == world.NaturalLanguage && !mustBeMechanical && !ref.rule {
		// The tree reaches an NL method: abandon the attempt (§4.5,
		// "Calls"). The orchestrator of M8 reruns it.
		return execOut{status: stAbandon}
	}
	idx := len(t.execs)
	t.execs = append(t.execs, Execution{Parent: parent, Definer: ref.definer, Name: m.Name, Version: m.Version, This: b.this})
	fail := func(verdict contract.Verdict, format string, args ...any) execOut {
		return t.fail(idx, b.this, m.Name, string(verdict), fmt.Sprintf(format, args...))
	}
	t.m.executions++
	if t.m.executions > MaxExecutions {
		return t.fail(idx, b.this, m.Name, VerdictLimit,
			fmt.Sprintf("the call tree ran more than %d executions, the limit (§4.5)", MaxExecutions))
	}
	if kerr != nil || (kind != world.Mechanical && !ref.rule) {
		return fail(contract.RejectedContract, "%v:%s must be mechanical, because accept runs inside every move (§4.3)", b.this, m.Name)
	}
	rule, err := t.parse(m.Rule)
	if err != nil {
		return t.evalFail(idx, b.this, m.Name, "the rule", err)
	}
	c, err := contract.ParseContract(m.Contract)
	if err != nil {
		return fail(contract.RejectedContract, "the contract of %v:%s is malformed: %v", ref.definer, m.Name, err)
	}

	// Whose authority (§4.4): the method's owner, or the typing player for a
	// method that acts as that player.
	principal := m.Owner
	if c.RunsAs == contract.RunsAsPlayer {
		switch {
		case !acting:
			return fail(contract.RejectedContract, "%v:%s acts as the typing player, so only a typed command or a method acting as that player may run it (§4.4)", b.this, m.Name)
		case !state.IsWizard(m.Owner):
			return fail(contract.RejectedPerms, "%v:%s acts as the typing player, and its owner %v is no longer a wizard (§4.4, \"Who may set it\")", ref.definer, m.Name, m.Owner)
		}
		principal = t.req.Caller
	} else {
		acting = false
	}

	// Draw (§7.6).
	var draws []float64
	if rule.Draws > 0 {
		if !c.Random {
			return fail(contract.RejectedContract, "the rule makes %d random draws, but its contract does not set random", rule.Draws)
		}
		if t.req.Rand == nil {
			return t.evalFail(idx, b.this, m.Name, "the rule", evalErr("no random source is available for its draws"))
		}
		for range rule.Draws {
			draws = append(draws, t.req.Rand())
		}
	}
	t.execs[idx].Inputs = inputsJSON(b, acting, principal, draws)

	e := &env{w: state.Fork(), who: principal, acting: acting, b: b, ph: map[string]world.ObjID{}, draws: draws, m: &t.m}
	sess, bad := contract.NewSession(contract.Input{
		State: state, Contract: c, Bindings: b.contractBindings(), Principal: principal,
		ActingAsPlayer: acting, TypedRoot: parent < 0 && t.req.Typed, Accept: t.acceptFunc(idx),
	})
	if bad != nil {
		return fail(bad.Verdict, "%s", bad.Detail)
	}

	// Select (§4.5, "Evaluation", step 3). An error in a guard stops
	// evaluation at once.
	out := rule.Else
	for i, cs := range rule.Cases {
		ok, err := e.guard(cs.When)
		if err != nil {
			return t.evalFail(idx, b.this, m.Name, fmt.Sprintf("cases[%d].when %q", i, cs.When.Src), err)
		}
		if ok {
			out = cs.Outcome
			break
		}
	}
	if out == nil {
		out = defaultRefusal
	}

	r := &runner{t: t, idx: idx, this: b.this, method: m.Name, e: e, sess: sess, state: state}
	if out.Result == contract.ResultOK {
		if st := r.block(out.Effects, out.Messages, out.where); st != nil {
			return *st
		}
	} else if st := r.messages(out.Messages); st != nil {
		return *st
	}
	if st := r.flush(); st != nil {
		return *st
	}
	var value json.RawMessage
	if out.Return != nil {
		v, err := e.eval(out.Return.n)
		if err != nil {
			return t.evalFail(idx, b.this, m.Name, out.where+".return", err)
		}
		if value, err = toJSON(v); err != nil {
			return t.evalFail(idx, b.this, m.Name, out.where+".return", err)
		}
	}
	var reason *string
	if out.Reason != "" {
		reason = &out.Reason
	}
	o := sess.Finish(out.Result, reason, value)
	t.execs[idx].Raw = r.raw(out.Result, out.Reason, value)
	if o.Verdict != contract.Accepted {
		return r.failed(o)
	}
	t.execs[idx].Effects = r.effectsJSON()
	if out.Result == contract.ResultRefuse {
		t.execs[idx].Verdict = VerdictRefused
		return execOut{status: stRefuse, segs: r.segs, reason: out.Reason}
	}
	return execOut{status: stOK, after: o.After, segs: r.segs, reason: out.Reason, value: o.Value}
}

// inputsJSON records an execution's inputs for the log (§5): its bindings,
// the typing player it acts as, if any, and its random draws.
func inputsJSON(b *binding, acting bool, principal world.PlayerID, draws []float64) json.RawMessage {
	m := map[string]any{
		"this": b.this, "caller": b.caller, "dobj": b.dobj, "iobj": b.iobj,
		"prep": b.prep, "args": b.args,
	}
	if b.event != nil {
		m["event"] = b.event
	}
	if acting {
		m["acting_as"] = principal
	}
	if len(draws) > 0 {
		list := make([]any, len(draws))
		for i, d := range draws {
			list[i] = d
		}
		m["draws"] = list
	}
	raw, err := toJSON(m)
	if err != nil {
		return json.RawMessage("{}")
	}
	return raw
}

// contractBindings converts a binding to the validator's form.
func (b *binding) contractBindings() contract.Bindings {
	cb := contract.Bindings{This: b.this, Caller: b.caller, Dobj: b.dobj, Iobj: b.iobj,
		Args: map[string]json.RawMessage{}}
	for k, v := range b.args {
		if raw, err := toJSON(v); err == nil {
			cb.Args[k] = raw
		}
	}
	if ev, ok := b.event.(map[string]any); ok {
		cb.Event = map[string]json.RawMessage{}
		for k, v := range ev {
			if raw, err := toJSON(v); err == nil {
				cb.Event[k] = raw
			}
		}
	}
	return cb
}

// runner instantiates one execution's outcome, run by run.
type runner struct {
	t      *tree
	idx    int
	this   world.ObjID
	method string
	e      *env
	sess   *contract.Session
	state  *world.World

	// The effects and messages instantiated since the last flush, as JSON
	// objects of an effects document.
	pendingEffects  []map[string]any
	pendingMessages []map[string]any
	// Everything this execution produced, for the log.
	allEffects  []map[string]any
	allMessages []map[string]any

	segs []Segment
}

// block instantiates a list of effects and then a list of messages: an
// outcome's, or a then branch's. It returns nil, or the outcome that ends
// the execution early (a failure, an abandoned tree, or a refusal that
// cancels it).
func (r *runner) block(effects []*EffectTmpl, msgs []*MessageTmpl, where string) *execOut {
	for _, et := range effects {
		if st := r.effect(et); st != nil {
			return st
		}
	}
	return r.messages(msgs)
}

// messages renders messages against the state at the most recent sequence
// point.
func (r *runner) messages(msgs []*MessageTmpl) *execOut {
	for _, mt := range msgs {
		m, err := r.message(mt)
		if err != nil {
			st := r.t.evalFail(r.idx, r.this, r.method, mt.where, err)
			return &st
		}
		if m != nil {
			r.pendingMessages = append(r.pendingMessages, m)
		}
	}
	return nil
}

// effect instantiates one effect. A call flushes the run it ends, runs the
// callee and its then branches.
func (r *runner) effect(et *EffectTmpl) *execOut {
	e := r.e
	evalFail := func(err error) *execOut {
		st := r.t.evalFail(r.idx, r.this, r.method, et.where, err)
		return &st
	}
	j := map[string]any{"op": et.Op}
	switch et.Op {
	case contract.OpSetProp:
		var obj world.ObjID
		var err error
		if et.Obj != nil {
			obj, err = e.selector(et.Obj, false)
		} else {
			obj, err = e.computedObject(et.ObjExpr)
		}
		if err != nil {
			return evalFail(err)
		}
		prop := et.Prop
		if et.PropExpr != nil {
			if prop, err = e.computedName(et.PropExpr); err != nil {
				return evalFail(err)
			}
		}
		var value json.RawMessage = et.Value
		if et.Expr != nil {
			v, err := e.eval(et.Expr.n)
			if err != nil {
				return evalFail(err)
			}
			if value, err = toJSON(v); err != nil {
				return evalFail(err)
			}
		}
		j["obj"], j["prop"], j["value"] = obj.String(), prop, value
	case contract.OpMove:
		var obj world.ObjID
		var err error
		if et.Obj != nil {
			obj, err = e.selector(et.Obj, false)
		} else {
			obj, err = e.computedObject(et.ObjExpr)
		}
		if err != nil {
			return evalFail(err)
		}
		to, err := e.selector(et.To, true)
		if err != nil {
			return evalFail(err)
		}
		j["obj"], j["to"] = obj.String(), to.String()
	case contract.OpCreate:
		parent, err := e.selector(et.Parent, false)
		if err != nil {
			return evalFail(err)
		}
		owner := e.who
		if et.Owner != nil {
			if owner, err = e.selector(et.Owner, false); err != nil {
				return evalFail(err)
			}
			j["owner"] = owner.String()
		}
		name := et.Name
		if et.NameExpr != nil {
			v, err := e.eval(et.NameExpr.n)
			if err != nil {
				return evalFail(err)
			}
			s, ok := v.(string)
			if n := len([]rune(s)); !ok || strings.TrimSpace(s) == "" || n > contract.MaxNameLength {
				return evalFail(evalErr("name_expr must give a name of 1 to %d characters, not %s", contract.MaxNameLength, kindName(v)))
			}
			name = s
		}
		// Make the object in the evaluator's view, so that later effects of
		// this outcome can name it by its placeholder. The validator makes
		// it in its own view in the same order, so it gets the same
		// provisional number.
		id, err := e.w.Create(parent, owner, name, 0)
		if err != nil {
			return evalFail(evalErr("%s cannot be created: %v", et.Ref, err))
		}
		e.ph[et.Ref] = id
		j["ref"], j["parent"], j["name"] = et.Ref, parent.String(), name
	case contract.OpCall:
		obj, err := e.selector(et.Obj, false)
		if err != nil {
			return evalFail(err)
		}
		args := map[string]any{}
		for _, a := range et.Args {
			v, err := e.eval(a.Expr.n)
			if err != nil {
				return evalFail(err)
			}
			raw, err := toJSON(v)
			if err != nil {
				return evalFail(err)
			}
			args[a.Name] = raw
		}
		j["obj"], j["method"] = obj.String(), et.Method
		if len(args) > 0 {
			j["args"] = args
		}
		r.pendingEffects = append(r.pendingEffects, j)
		return r.call(et)
	}
	r.pendingEffects = append(r.pendingEffects, j)
	return nil
}

// call flushes the run that a call ends, runs the callee against the
// overlay, and then the call's then branches (§4.5, "Calls"; §8.6).
func (r *runner) call(et *EffectTmpl) *execOut {
	resolved, st := r.flushRun()
	if st != nil {
		return st
	}
	ce := resolved[len(resolved)-1]
	state := r.sess.State()
	cm, def, err := state.LookupMethod(ce.Target, ce.Method)
	if err != nil { // the validator checked this; a defense in depth
		st := r.t.fail(r.idx, r.this, r.method, string(contract.RejectedPerms), fmt.Sprintf("%s: %v", et.where, err))
		return &st
	}
	cb := &binding{this: ce.Target, caller: r.this, dobj: world.Nothing, iobj: world.Nothing, args: map[string]any{}}
	for _, k := range sortedKeys(ce.Args) {
		v, err := fromJSON(ce.Args[k])
		if err != nil {
			return r.evalFailAt(et.where+".args."+k, err)
		}
		switch k {
		case "dobj", "iobj":
			id, ok := v.(world.ObjID)
			if !ok {
				return r.evalFailAt(et.where+".args."+k, evalErr("a call's %s must be an object, not %s", k, kindName(v)))
			}
			if k == "dobj" {
				cb.dobj = id
			} else {
				cb.iobj = id
			}
		case "prep":
			if v != nil {
				s, ok := v.(string)
				if !ok {
					return r.evalFailAt(et.where+".args.prep", evalErr("a call's prep must be a string or null, not %s", kindName(v)))
				}
				cb.prep = s
			}
		default:
			cb.args[k] = v
		}
	}
	calleeActs := false
	if cc, err := contract.ParseContract(cm.Contract); err == nil {
		calleeActs = cc.RunsAs == contract.RunsAsPlayer
	}

	sub := r.t.execute(state, methodRef{m: cm, definer: def}, cb, calleeActs, r.idx, false)
	result := map[string]any{"status": contract.ResultOK, "reason": nilIfEmpty(sub.reason), "value": nil}
	switch sub.status {
	case stOK:
		r.sess.Resume(sub.after)
		r.segs = append(r.segs, sub.segs...)
		if sub.value != nil {
			v, err := fromJSON(sub.value)
			if err != nil {
				return r.evalFailAt(et.where, err)
			}
			result["value"] = v
		}
	case stRefuse:
		if !ce.MayRefuse {
			// The refusal cancels the whole tree, and only the refusing
			// callee's messages are delivered (§8.6).
			r.t.execs[r.idx].Verdict = VerdictCancelled
			return &sub
		}
		// The caller opted in to seeing the refusal: the callee changed
		// nothing, its messages are delivered, and the caller goes on.
		r.segs = append(r.segs, sub.segs...)
		r.sess.Resume(state)
		result["status"] = contract.ResultRefuse
	default: // a failure or an abandoned tree passes up unchanged
		return &sub
	}
	r.e.w = r.sess.State().Fork()

	// The then branches see result and the state the callee left.
	prev := r.e.result
	r.e.result = result
	defer func() { r.e.result = prev }()
	for i, b := range et.Then {
		ok, err := r.e.guard(b.When)
		if err != nil {
			return r.evalFailAt(fmt.Sprintf("%s.then[%d].when %q", et.where, i, b.When.Src), err)
		}
		if ok {
			return r.block(b.Effects, b.Messages, b.where)
		}
	}
	return nil
}

func (r *runner) evalFailAt(where string, err error) *execOut {
	st := r.t.evalFail(r.idx, r.this, r.method, where, err)
	return &st
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// flush checks whatever has been instantiated since the last flush.
func (r *runner) flush() *execOut {
	_, st := r.flushRun()
	return st
}

// flushRun checks the pending run of effects, which ends with a call if
// there is one, and the pending messages, through the validator, and
// records them as a segment. It returns the run's resolved effects.
func (r *runner) flushRun() ([]contract.ResolvedEffect, *execOut) {
	if len(r.pendingEffects) == 0 && len(r.pendingMessages) == 0 {
		return nil, nil
	}
	doc := map[string]any{"result": contract.ResultOK, "effects": []map[string]any{}, "messages": []map[string]any{}}
	if len(r.pendingEffects) > 0 {
		doc["effects"] = r.pendingEffects
	}
	if len(r.pendingMessages) > 0 {
		doc["messages"] = r.pendingMessages
	}
	r.allEffects = append(r.allEffects, r.pendingEffects...)
	r.allMessages = append(r.allMessages, r.pendingMessages...)
	r.pendingEffects, r.pendingMessages = nil, nil
	raw, err := json.Marshal(doc)
	if err == nil {
		raw = bytes.TrimSpace(raw)
	}
	parsed, perr := contract.ParseEffectsDoc(raw)
	if err != nil || perr != nil {
		if perr != nil {
			err = perr
		}
		st := r.t.fail(r.idx, r.this, r.method, string(contract.RejectedParse), fmt.Sprintf("internal error: the rule produced a malformed document: %v", err))
		return nil, &st
	}
	var resolved []contract.ResolvedEffect
	if len(parsed.Effects) > 0 {
		if resolved, err = r.sess.Run(parsed.Effects); err != nil {
			st := r.failed(r.sess.Finish(contract.ResultOK, nil, nil))
			return nil, &st
		}
	}
	msgs, err := r.sess.Messages(parsed.Messages)
	if err != nil {
		st := r.failed(r.sess.Finish(contract.ResultOK, nil, nil))
		return nil, &st
	}
	r.segs = append(r.segs, Segment{This: r.this, Effects: resolved, Messages: msgs})
	// An accept that allowed a move may have spoken to the caller.
	if s := r.t.acceptSegs[r.idx]; len(s) > 0 {
		r.segs = append(r.segs, s...)
		delete(r.t.acceptSegs, r.idx)
	}
	return resolved, nil
}

// failed turns a validator outcome other than Accepted into the execution's
// outcome: a refusal, when the destination's accept refused a move or a
// method acting as the typing player tried what the player may not do
// (§4.3, §4.4), and otherwise a failure.
func (r *runner) failed(o *contract.Outcome) execOut {
	if r.t.failure != nil {
		// The failure happened inside, in an accept method; it is
		// already recorded.
		r.t.execs[r.idx].Verdict = VerdictCancelled
		return execOut{status: stFail}
	}
	if o.Verdict != contract.Refused {
		return r.t.fail(r.idx, r.this, r.method, string(o.Verdict), o.Detail)
	}
	r.t.execs[r.idx].Verdict = VerdictRefused
	r.t.execs[r.idx].Raw = o.Detail
	msgs := o.RefusalMessages
	if msgs == nil && o.Refusal != "" && r.t.req.Typed {
		// A refusal of a method acting as the typing player names what the
		// player may not change, and goes to that player (§4.4).
		p := r.t.req.Caller
		msgs = []contract.ResolvedMessage{{Message: contract.Message{Scope: p.String(), Text: o.Refusal}, ScopeID: p}}
	}
	return execOut{status: stRefuse, reason: o.Refusal, segs: []Segment{{This: r.this, Messages: msgs}}}
}

// raw renders the document the execution produced, for the log.
func (r *runner) raw(result, reason string, value json.RawMessage) string {
	doc := map[string]any{"result": result, "effects": r.allEffects, "messages": r.allMessages}
	if r.allEffects == nil {
		doc["effects"] = []any{}
	}
	if r.allMessages == nil {
		doc["messages"] = []any{}
	}
	if reason != "" {
		doc["reason"] = reason
	} else {
		doc["reason"] = nil
	}
	if value != nil {
		doc["value"] = value
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return fmt.Sprintf("internal error: %v", err)
	}
	return string(b)
}

// effectsJSON renders the execution's validated effects, for the log.
func (r *runner) effectsJSON() json.RawMessage {
	if len(r.allEffects) == 0 {
		return json.RawMessage("[]")
	}
	b, err := json.Marshal(r.allEffects)
	if err != nil {
		return json.RawMessage("[]")
	}
	return b
}

// message instantiates a message template: its scope and exclusions
// resolved, its text rendered for everyone, and for each object named with
// you(), your() or yourself() that hears it, rendered again for that reader
// (§4.5, "One message, rendered for each reader"). A message whose scope is
// #-1, such as one to the caller of an engine-caused event, is dropped
// (§4.3).
func (r *runner) message(mt *MessageTmpl) (map[string]any, error) {
	e := r.e
	scope, err := e.selector(mt.Scope, true)
	if err != nil {
		return nil, err
	}
	if scope == world.Nothing {
		return nil, nil
	}
	m := map[string]any{"scope": scope.String()}
	excluded := map[world.ObjID]bool{}
	if len(mt.Exclude) > 0 {
		ex := []string{}
		for _, s := range mt.Exclude {
			id, err := e.selector(s, true)
			if err != nil {
				return nil, err
			}
			excluded[id] = true
			ex = append(ex, id.String())
		}
		m["exclude"] = ex
	}
	text, err := e.render(mt.Text, world.Nothing)
	if err != nil {
		return nil, err
	}
	m["text"] = text
	personal := map[string]string{}
	for _, n := range mt.Text.readers {
		v, err := e.eval(n)
		if err != nil {
			return nil, err
		}
		id, ok := v.(world.ObjID)
		if !ok || !hears(e.w, id, scope, excluded) {
			continue
		}
		p, err := e.render(mt.Text, id)
		if err != nil {
			return nil, err
		}
		personal[id.String()] = p
	}
	if len(personal) > 0 {
		m["personal"] = personal
	}
	if mt.Kind != "" {
		v, err := e.eval(mt.Words.n)
		if err != nil {
			return nil, err
		}
		s, ok := v.(string)
		if !ok {
			return nil, evalErr("words must be a string, not %s", kindName(v))
		}
		m["kind"], m["words"] = mt.Kind, s
	}
	return m, nil
}

// hears reports whether player id hears a message addressed to scope (§7.3,
// "Who hears a message"): the player itself when the scope is a player, and
// otherwise every player directly inside the scope, less the excluded.
func hears(w *world.World, id, scope world.ObjID, excluded map[world.ObjID]bool) bool {
	o, ok := w.Object(id)
	if !ok || !o.Flags.Has(world.FlagPlayer) || excluded[id] {
		return false
	}
	if s, ok := w.Object(scope); ok && s.Flags.Has(world.FlagPlayer) {
		return id == scope
	}
	return o.Location == scope
}

// selector resolves an object selector against the evaluator's view, with
// its read rights, counting each step as work. allowNothing lets the result
// be #-1, as a move's destination and a message's scope may be.
func (e *env) selector(s *contract.Selector, allowNothing bool) (world.ObjID, error) {
	var v any
	steps := s.Steps
	switch s.Root {
	case contract.RootThis:
		v = e.b.this
	case contract.RootCaller:
		v = e.b.caller
	case contract.RootDobj:
		v = e.b.dobj
	case contract.RootIobj:
		v = e.b.iobj
	case contract.RootObjID:
		v = s.ID
	case contract.RootPlaceholder:
		id, ok := e.ph[s.Ref]
		if !ok {
			return world.Nothing, evalErr("%s names no object created by an earlier create of this outcome", s.Ref)
		}
		v = id
	case contract.RootSystem:
		id, err := e.system(s.Ref)
		if err != nil {
			return world.Nothing, err
		}
		v = id
	case contract.RootArgs, contract.RootEvent:
		var m map[string]any
		if s.Root == contract.RootArgs {
			m = e.b.args
		} else {
			m, _ = e.b.event.(map[string]any)
			if m == nil {
				return world.Nothing, evalErr("%s: event is bound only in hooks", s.Text)
			}
		}
		x, ok := m[steps[0].Name]
		if !ok {
			return world.Nothing, evalErr("%s: there is no %s", s.Text, steps[0].Name)
		}
		v, steps = x, steps[1:]
	default:
		return world.Nothing, evalErr("%s cannot be used in an effect or a message", s.Text)
	}
	for _, st := range steps {
		if err := e.charge(1); err != nil {
			return world.Nothing, err
		}
		next, err := e.step(v, st.Name)
		if err != nil {
			return world.Nothing, fmt.Errorf("%s: %w", s.Text, err)
		}
		v = next
	}
	id, ok := v.(world.ObjID)
	if !ok {
		return world.Nothing, evalErr("%s is %s, not an object", s.Text, kindName(v))
	}
	if id == world.Nothing {
		if allowNothing {
			return id, nil
		}
		return world.Nothing, evalErr("%s is #-1, which is no object", s.Text)
	}
	if !e.w.IsLive(id) {
		return world.Nothing, evalErr("%s is %v, which is not a live object", s.Text, id)
	}
	return id, nil
}

// computedObject evaluates an obj_expr: a live object other than #-1 (§4.5,
// "Computed names").
func (e *env) computedObject(x *Expr) (world.ObjID, error) {
	v, err := e.eval(x.n)
	if err != nil {
		return world.Nothing, err
	}
	id, ok := v.(world.ObjID)
	if !ok || id == world.Nothing || !e.w.IsLive(id) {
		return world.Nothing, evalErr("obj_expr %q must give a live object, not %s", x.Src, kindName(v))
	}
	return id, nil
}

// computedName evaluates a prop_expr: a valid property name (§4.5,
// "Computed names"). Whether the name may be written is the validator's
// question.
func (e *env) computedName(x *Expr) (string, error) {
	v, err := e.eval(x.n)
	if err != nil {
		return "", err
	}
	s, ok := v.(string)
	if !ok || !contract.IsName(s) {
		return "", evalErr("prop_expr %q must give a property name (a letter or underscore, then letters, digits or underscores), not %s", x.Src, kindName(v))
	}
	return s, nil
}

// acceptFunc returns the validator's hook for asking a destination's accept
// method about a move made by execution idx (§4.3, "Refusing a move").
func (t *tree) acceptFunc(idx int) contract.AcceptFunc {
	return func(state *world.World, obj, dest, caller, by world.ObjID) (*contract.AcceptRefusal, error) {
		m, def, err := state.LookupMethod(dest, "accept")
		if err != nil || m.Signature != contract.SystemSignaturePrefix+"accept" {
			// No accept method anywhere on the destination's chain, which
			// happens only outside the bootstrap hierarchy, whose root
			// defines one: nothing objects.
			return nil, nil
		}
		from := world.Nothing
		if o, ok := state.Object(obj); ok {
			from = o.Location
		}
		b := &binding{this: dest, caller: caller, dobj: world.Nothing, iobj: world.Nothing, args: map[string]any{},
			event: map[string]any{"object": obj, "from": from, "by": by}}
		sub := t.execute(state, methodRef{m: m, definer: def}, b, false, idx, true)
		switch sub.status {
		case stOK:
			if len(sub.segs) > 0 {
				t.acceptSegs[idx] = append(t.acceptSegs[idx], sub.segs...)
			}
			return nil, nil
		case stRefuse:
			var msgs []contract.ResolvedMessage
			for _, s := range sub.segs {
				msgs = append(msgs, s.Messages...)
			}
			if len(msgs) == 0 && caller != world.Nothing && state.IsLive(caller) {
				msgs = []contract.ResolvedMessage{{Message: contract.Message{Scope: caller.String(), Text: "You can't put that there."}, ScopeID: caller}}
			}
			reason := sub.reason
			if reason == "" {
				reason = fmt.Sprintf("%v refused to hold %v", dest, obj)
			}
			return &contract.AcceptRefusal{Reason: reason, Messages: msgs}, nil
		}
		detail := "accept failed"
		if t.failure != nil {
			detail = t.failure.Detail
		}
		return nil, fmt.Errorf("%s", detail)
	}
}

// fizzleFallback is what the player reads when an object's fizzle_msg cannot
// be rendered: #1's own text (§7.4).
const fizzleFallback = "Nothing seems to happen."

// RenderFizzle renders the fizzle_msg of this, the object whose method the
// player invoked, for the player (§7.4, "What the player sees"). fizzle_msg
// is a template defined on #1, so every object has it, and a builder may
// override it. It is read with the read rights of this's owner. If it cannot
// be read or rendered, the player reads "Nothing seems to happen.", because a
// fizzle must never fail in its turn.
func RenderFizzle(w *world.World, this, player world.ObjID) string {
	o, ok := w.Object(this)
	if !ok {
		return fizzleFallback
	}
	e := &env{w: w, who: o.Owner, m: &meter{},
		b: &binding{this: this, caller: player, dobj: world.Nothing, iobj: world.Nothing, args: map[string]any{}}}
	v, found, err := e.optionalProp(this, "fizzle_msg")
	s, isString := v.(string)
	if err != nil || !found || !isString {
		return fizzleFallback
	}
	t, err := ParseTemplate(s)
	if err != nil {
		return fizzleFallback
	}
	text, err := e.render(t, player)
	if err != nil || strings.TrimSpace(text) == "" {
		return fizzleFallback
	}
	return text
}

// RenderNotice renders one of the engine's own fixed templates (§10, item
// 4, "Engine notices"), such as "{you(this)} {conj(this, 'have')}
// connected.", for reader, with this and caller both bound to subject. A
// reader of Nothing gets the text that everyone but the readers of
// personal texts reads. It uses the renderer and text properties that
// rules use, with the subject's own read rights, and gives "" if the
// template cannot be rendered, which only a bug in a fixed template could
// cause.
func RenderNotice(w *world.World, src string, subject, reader world.ObjID) string {
	who := subject
	if o, ok := w.Object(subject); ok && !o.Flags.Has(world.FlagPlayer) {
		who = o.Owner
	}
	e := &env{w: w, who: who, m: &meter{},
		b: &binding{this: subject, caller: subject, dobj: world.Nothing, iobj: world.Nothing, args: map[string]any{}}}
	t, err := ParseTemplate(src)
	if err != nil {
		return ""
	}
	text, err := e.render(t, reader)
	if err != nil {
		return ""
	}
	return text
}
