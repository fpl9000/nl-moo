// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package contract

// This file is the validator of §7.4, steps 1 to 4, through which every
// effects document passes, whether an interpreter or a mechanical rule wrote
// it ("one enforcement path, not two"):
//
//  1. Parse strictly (ParseEffectsDoc, or ValidateText for raw output).
//  2. Contract check: every effect and message is covered by the contract,
//     and the returned value matches Returns.
//  3. Permission check: every effect is legal for the principal under
//     §4.4, computed from scratch, never inherited from step 2.
//  4. Invariant and schema check: the engine invariants of §6, property
//     schemas, the types of built-in properties, and that a write keeps a
//     property's type, which its definition records (§4.2).
//
// Steps 5 and 6, the freshness check and the commit, belong to the engine
// (internal/engine, M4), which runs Validate again against the current
// world at commit. Validate is a pure function, as §14.2 requires: it reads the world
// it is given and never changes it, does no I/O, and reads no clock and no
// random source, so the same input always gives the same outcome.
//
// Since M5 the validator also checks the permission rules of a call (the
// callee exists, is not a system: method, and passes the x check or, for a
// callee that acts as the typing player, is called by an execution acting as
// that player; §4.4), and asks the destination's accept method before a move
// (§4.3) through Input.Accept, which the evaluator supplies so that this
// package need not run rules itself. Validate checks a whole document whose
// callees changed nothing, which is right for a document checked on its own;
// a call tree, whose callees run between the runs of their caller, is
// validated one run at a time with a Session (session.go). The recount of
// the quota at commit and the read-set stamps belong to the engine (M4),
// which validates again against the current world.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/fpl9000/nl-moo/internal/world"
)

// Verdict is the validator's answer about a document. The rejection
// verdicts use the words of the executions log (§5).
type Verdict string

const (
	// Accepted: the document passed steps 1 to 4. If its result is
	// "refuse", the method itself refused, which is a successful execution
	// that changes nothing (§7.3).
	Accepted Verdict = "accepted"
	// Refused: a method acting as the typing player tried something the
	// player may not do (§4.4, "When the player lacks the right"). Nothing
	// commits, the player sees Outcome.Refusal, and nobody receives a
	// diagnostic.
	Refused Verdict = "refused"
	// The rejections, by step. Each fizzles the execution, and the object's
	// owner receives a diagnostic built from Outcome.Detail (§7.4).
	RejectedParse     Verdict = "rejected:parse"
	RejectedContract  Verdict = "rejected:contract"
	RejectedPerms     Verdict = "rejected:perms"
	RejectedInvariant Verdict = "rejected:invariant"
)

// IsRejection reports whether v is one of the rejection verdicts.
func (v Verdict) IsRejection() bool { return strings.HasPrefix(string(v), "rejected:") }

// Input is everything Validate needs.
type Input struct {
	// State is the world as it stood at the start of the execution: the
	// snapshot or the invocation's overlay. Validate never changes it.
	State *world.World
	// Contract is the pinned method version's contract. nil is the empty
	// contract, which allows only a refusal.
	Contract *EffectContract
	// Doc is the parsed document. ValidateText parses raw output first.
	Doc *EffectsDoc
	// Bindings are the values of this, caller, dobj, iobj, args and event.
	Bindings Bindings
	// Principal is the identity whose authority every permission check and
	// every read uses: the method's owner, or the typing player for a
	// command whose contract sets RunsAs: player (§4.4).
	Principal world.PlayerID
	// ActingAsPlayer is true when Principal is the typing player because of
	// RunsAs: player. A failed permission check is then a refusal rather
	// than a rejection. It must agree with Contract.RunsAs.
	ActingAsPlayer bool
	// TypedRoot is true when the execution is the root method of a command
	// a player typed, so that Bindings.Caller is the typing player. It
	// decides whether a wizard-owned method's moves ask the destination's
	// accept method (§4.3, "Refusing a move"): the wizard's skip holds
	// only when the typing player is a wizard too.
	TypedRoot bool
	// Quotas supplies players' object quotas for the quota check of a
	// create (§7.3, check 3). nil means State, whose accounts hold the
	// players table (§5); a test may supply a FixedQuota instead.
	Quotas QuotaSource
	// Accept, if set, runs the destination's accept method before a move
	// into anything but #-1 (§4.3, "Refusing a move"), except when the
	// principal is a wizard and, for the root of a typed command, the
	// typing player is a wizard too (see skipsAccept). nil skips the
	// check, as M2 did; the evaluator (internal/mech) always sets it.
	Accept AcceptFunc
}

// AcceptFunc asks dest's accept method whether obj may move into it (§4.3).
// state is the overlay as it stands just before the move. caller is the
// caller of the execution making the move, and by is that execution's this
// (accept's event.by). It returns nil to allow the move, an *AcceptRefusal
// to refuse it, or an error when accept itself failed, which is a failure of
// the invocation, not a refusal. It must not change state.
type AcceptFunc func(state *world.World, obj, dest, caller, by world.ObjID) (*AcceptRefusal, error)

// AcceptRefusal is accept's refusal of a move: its reason, and the messages
// the caller of the moving execution receives in place of that execution's
// own (§4.3, "What a refusal does"), already resolved.
type AcceptRefusal struct {
	Reason   string
	Messages []ResolvedMessage
}

// Outcome is the validator's verdict on a document, with the document
// resolved against the world when it is accepted.
type Outcome struct {
	Verdict Verdict
	// Detail says in one line what failed, for every verdict but Accepted:
	// the diagnostic of a rejection (§7.4, "Diagnostics"), or the reason
	// for a refusal, which goes to the executions log only.
	Detail string
	// Refusal is what the typing player reads when the verdict is Refused,
	// such as "You may not change the description of the brass lamp."
	Refusal string
	// RefusalMessages are the messages of a refusal by the destination's
	// accept method (§4.3), which the caller receives in place of the
	// refused execution's own. They are set only when the verdict is
	// Refused because accept refused a move.
	RefusalMessages []ResolvedMessage

	// The rest is set only when the verdict is Accepted.

	// Effects are the document's effects, in order, with every target
	// resolved to an object number.
	Effects []ResolvedEffect
	// Messages are the messages that someone will hear, with their scopes
	// resolved. A message whose scope is exactly #-1, such as one to the
	// caller of an engine-caused hook, is dropped (§4.3).
	Messages []ResolvedMessage
	// Value is the document's returned value, with placeholders replaced by
	// numbers, or nil when it returns none.
	Value json.RawMessage
	// Created maps each placeholder to the provisional object number it
	// stands for. The server may assign different numbers when it commits
	// (§7.3), so these are valid only within After.
	Created map[string]world.ObjID
	// After is the world with the document's effects applied: a fork of
	// Input.State, which the caller may use as the next overlay (§8.6),
	// and which the engine (M4) commits. Since M4 it includes the names
	// and aliases the document writes.
	After *world.World
}

// ResolvedEffect is an effect with its targets resolved.
type ResolvedEffect struct {
	Effect
	Target world.ObjID     // set_prop, move, call: the object
	Dest   world.ObjID     // move: the destination, #-1 for nowhere
	Parent world.ObjID     // create: the new object's parent
	Owner  world.PlayerID  // create: who owns the new object
	NewID  world.ObjID     // create: its provisional object number
	Adds   bool            // set_prop: the write adds the property
	Value  json.RawMessage // set_prop: the value, placeholders replaced by numbers
	// Args are a call's arguments, placeholders replaced by numbers.
	Args map[string]json.RawMessage
	// MayRefuse is set on a call that some CallRule marked may_refuse
	// covers, so that its caller sees a refusal and goes on (§8.6).
	MayRefuse bool
}

// ResolvedMessage is a message with its scope and exclusions resolved.
type ResolvedMessage struct {
	Message
	ScopeID    world.ObjID
	ExcludeIDs []world.ObjID
}

// ValidateText runs step 1 on raw interpreter output, extracting a fenced
// document if the model wrapped it in prose, and then Validate. in.Doc is
// ignored.
func ValidateText(in Input, raw []byte) *Outcome {
	data, err := ExtractJSON(raw)
	if err == nil {
		in.Doc, err = ParseEffectsDoc(data)
	}
	if err != nil {
		return &Outcome{Verdict: RejectedParse, Detail: err.Error()}
	}
	return Validate(in)
}

// failure is how the steps report a verdict other than Accepted; run turns
// it into the Outcome.
type failure struct {
	verdict  Verdict
	detail   string
	refusal  string
	messages []ResolvedMessage // accept's messages, for a refused move
}

func (f *failure) Error() string { return f.detail }

func reject(v Verdict, format string, args ...any) *failure {
	return &failure{verdict: v, detail: fmt.Sprintf(format, args...)}
}

// validation holds the state of one Validate call.
type validation struct {
	in        Input
	c         *EffectContract
	principal world.PlayerID
	quotas    QuotaSource

	// scratch is the world the effects are applied to, in order. view is
	// the state at the most recent sequence point plus the objects that the
	// current run's creates make: selectors are resolved against it, so
	// effects between two calls do not see each other (§4.5, "Evaluation").
	scratch, view *world.World

	ph      map[string]world.ObjID // placeholder -> provisional ID
	created map[world.ObjID]bool   // provisional IDs, for the selector created
	counts  []int                  // creates matched so far, per CreateRule
	cache   map[string]resolution  // contract selectors resolved against view

	out *Outcome
}

type resolution struct {
	id  world.ObjID
	err error
}

// Validate runs steps 2 to 4 of §7.4 on in.Doc and returns the verdict.
func Validate(in Input) *Outcome {
	v := newValidation(in)
	return v.outcome(v.run())
}

// newValidation prepares the state of one validation.
func newValidation(in Input) *validation {
	v := &validation{
		in:        in,
		c:         in.Contract,
		principal: in.Principal,
		quotas:    in.Quotas,
		ph:        map[string]world.ObjID{},
		created:   map[world.ObjID]bool{},
		cache:     map[string]resolution{},
		out:       &Outcome{Created: map[string]world.ObjID{}},
	}
	if v.c == nil {
		v.c = &EffectContract{RunsAs: RunsAsOwner}
	}
	if v.quotas == nil && in.State != nil {
		// The world keeps the players table, and players.quota is the
		// only record of each quota (§4.1, §5), so it is the source to use
		// unless a test supplies another.
		v.quotas = in.State
	}
	v.counts = make([]int, len(v.c.Creates))
	return v
}

// outcome turns the error that ended a validation, or nil, into its
// Outcome.
func (v *validation) outcome(err error) *Outcome {
	if err != nil {
		var f *failure
		if !errors.As(err, &f) {
			f = &failure{verdict: RejectedInvariant, detail: err.Error()}
		}
		return &Outcome{Verdict: f.verdict, Detail: f.detail, Refusal: f.refusal, RefusalMessages: f.messages}
	}
	v.out.Verdict = Accepted
	v.out.After = v.scratch
	return v.out
}

// start checks what every validation needs before its first effect, and
// sets the scratch world and the view to the input state.
func (v *validation) start() error {
	in := v.in
	if in.State == nil {
		return reject(RejectedParse, "no world state to validate against")
	}
	if in.ActingAsPlayer != (v.c.RunsAs == RunsAsPlayer) {
		return reject(RejectedContract, "the method acts as the typing player only when its contract sets runs_as \"player\" and it runs for a typed command")
	}
	v.scratch = in.State.Fork()
	v.view = in.State
	return nil
}

func (v *validation) run() error {
	if v.in.Doc == nil {
		return reject(RejectedParse, "no world state or no document to validate")
	}
	if err := v.start(); err != nil {
		return err
	}
	effects := v.in.Doc.Effects
	for start := 0; start < len(effects); {
		// A run is the effects up to and including the next call: the call
		// is a sequence point, and what follows it sees the state the
		// callee left (§8.6). A document checked on its own treats each
		// callee as changing nothing.
		end := start
		for end < len(effects)-1 && effects[end].Op != OpCall {
			end++
		}
		if err := v.runEffects(start, effects[start:end+1]); err != nil {
			return err
		}
		start = end + 1
	}
	// A call at the very end is a sequence point too, so the messages see
	// the state it left. (Nothing changes scratch after this, so reading it
	// as the view is safe.)
	if n := len(effects); n > 0 && effects[n-1].Op == OpCall {
		v.resume(v.scratch)
	}
	if err := v.messages(0, v.in.Doc.Messages); err != nil {
		return err
	}
	// The returned value is checked last, so that a placeholder in it has
	// been replaced by the new object's number first.
	return v.checkReturn(v.in.Doc.Result, v.in.Doc.Value)
}

// runEffects checks one run of effects, the effects from one sequence point
// up to and including the next call, and applies them to scratch. first is
// the index of the run's first effect in the whole execution, for
// diagnostics.
func (v *validation) runEffects(first int, run []Effect) error {
	// Freeze the state at this sequence point. view adds the run's new
	// objects, so that selectors may name them, and scratch goes on from
	// the frozen state; neither changes the frozen world, which is what
	// Fork requires.
	frozen := v.scratch
	v.view = frozen.Fork()
	v.scratch = frozen.Fork()
	v.cache = map[string]resolution{}
	v.precreate(run)
	for i, e := range run {
		if e.Op == OpCall && i != len(run)-1 {
			return reject(RejectedParse, "effects[%d]: internal error: a run of effects may hold a call only at its end", first+i)
		}
		if err := v.effect(first+i, e); err != nil {
			return err
		}
	}
	return nil
}

// resume makes w, the world a callee left, the state at the new sequence
// point: the next run starts from it, and messages are resolved against it
// until then.
func (v *validation) resume(w *world.World) {
	v.scratch = w
	v.view = w
	v.cache = map[string]resolution{}
}

// messages checks a list of messages against the view, numbering them from
// first for diagnostics.
func (v *validation) messages(first int, msgs []Message) error {
	for i, m := range msgs {
		if err := v.message(first+i, m); err != nil {
			return err
		}
	}
	return nil
}

// resolver returns a resolver over world w with the principal's read rights.
func (v *validation) resolver(w *world.World) *resolver {
	return &resolver{w: w, who: v.principal, b: &v.in.Bindings, placeholders: v.ph, quotas: v.quotas}
}

// precreate makes the run's new objects in view, in order, so that later
// effects in the run can name them by placeholder. scratch makes the same
// objects in the same order when it reaches each create, and since only
// creates allocate numbers, both get the same numbers. It stops at the first
// create that fails; the main pass rejects the document there.
func (v *validation) precreate(run []Effect) {
	r := v.resolver(v.view)
	for _, e := range run {
		if e.Op != OpCreate {
			continue
		}
		parent, err := r.object(e.parent, false)
		if err != nil {
			return
		}
		owner := v.principal
		if e.owner != nil {
			if owner, err = r.object(e.owner, false); err != nil {
				return
			}
		}
		id, err := v.view.Create(parent, owner, e.Name, 0)
		if err != nil {
			return
		}
		v.ph[e.Ref] = id
		v.created[id] = true
	}
}

// matches reports whether the contract selector s covers object x, resolved
// against view (§7.8, "Matching a contract"): the wildcard * covers any
// object, created covers what this execution created, and any other
// selector covers the object it resolves to. A selector that does not
// resolve covers nothing.
func (v *validation) matches(s *Selector, x world.ObjID, allowNothing bool) bool {
	switch s.Root {
	case RootWildcard:
		return true
	case RootCreated:
		return len(s.Steps) == 0 && v.created[x]
	}
	key := s.Text
	if allowNothing {
		key += " (or nowhere)"
	}
	res, ok := v.cache[key]
	if !ok {
		res.id, res.err = v.resolver(v.view).object(s, allowNothing)
		v.cache[key] = res
	}
	return res.err == nil && res.id == x
}

// effect checks effect number i through steps 2 to 4 and applies it to
// scratch.
func (v *validation) effect(i int, e Effect) error {
	what := fmt.Sprintf("effects[%d] (%s)", i, e.Op)
	r := v.resolver(v.view)
	res := ResolvedEffect{Effect: e, Target: world.Nothing, Dest: world.Nothing,
		Parent: world.Nothing, Owner: world.Nothing, NewID: world.Nothing}
	var err error
	if e.Op != OpCreate {
		if res.Target, err = r.object(e.obj, false); err != nil {
			return reject(RejectedContract, "%s: %v", what, err)
		}
	}
	switch e.Op {
	case OpSetProp:
		err = v.setProp(what, &res)
	case OpMove:
		if res.Dest, err = r.object(e.to, true); err != nil {
			return reject(RejectedContract, "%s: %v", what, err)
		}
		err = v.move(what, &res)
	case OpCreate:
		err = v.create(what, r, &res)
	case OpCall:
		err = v.call(what, &res)
	default:
		err = reject(RejectedParse, "%s: unknown op", what)
	}
	if err != nil {
		return err
	}
	v.out.Effects = append(v.out.Effects, res)
	return nil
}

// setProp checks and applies a set_prop.
func (v *validation) setProp(what string, res *ResolvedEffect) error {
	x, name := res.Target, res.Prop
	where := fmt.Sprintf("%v.%s", x, name)
	what = fmt.Sprintf("%s %s", what, where)
	if world.IsReadOnlyName(name) {
		return reject(RejectedContract, "%s: %s cannot be written by any method; it is kept by the server", what, name)
	}
	res.Value = v.substitute(res.Effect.Value)

	// Step 2: some WriteRule must cover the property and the value.
	covered := false
	var valueErr error
	for _, w := range v.c.Writes {
		if w.Prop.Prop != "*" && w.Prop.Prop != name {
			continue
		}
		if !v.matches(w.Prop.ObjectPart(), x, false) {
			continue
		}
		covered = true
		if err := w.checkValue(res.Value); err != nil {
			valueErr = err
			continue
		}
		valueErr = nil
		break
	}
	if !covered {
		return reject(RejectedContract, "%s: the contract allows no write to %s", what, where)
	}
	if valueErr != nil {
		return reject(RejectedContract, "%s: %v", what, valueErr)
	}

	// Step 3, against the state the effect will apply to. A write to a
	// property the object does not have adds it, which needs the right to
	// add properties (§4.4).
	_, _, lerr := v.scratch.LookupProp(x, name)
	switch {
	case world.IsObjectField(name): // name or aliases: an Object field
	case lerr == nil:
	case errors.Is(lerr, world.ErrNoSuchProperty):
		res.Adds = true
	default:
		return reject(RejectedInvariant, "%s: %v", what, lerr)
	}
	if res.Adds {
		if err := v.scratch.CheckDefineProp(v.principal, x); err != nil {
			return v.denied(what, err, fmt.Sprintf("You may not add %s to %s.", name, v.the(x)))
		}
	} else if err := v.scratch.CheckWriteProp(v.principal, x, name); err != nil {
		msg := fmt.Sprintf("You may not change the %s of %s.", name, v.the(x))
		if o, ok := v.scratch.Object(x); ok && o.Flags.Has(world.FlagPlayer) && world.IsObjectField(name) {
			// Only wizards rename players (§4.4, "Players' names"), so
			// say that, rather than suggest the player lacks some right
			// over their own object.
			msg = fmt.Sprintf("Only a wizard may change a player's %s.", name)
		}
		return v.denied(what, err, msg)
	}

	// Step 4: the built-in properties' types, the property's existing
	// type, one definition per name, schemas, and live references.
	if err := checkBuiltinValue(name, res.Value); err != nil {
		return reject(RejectedInvariant, "%s: %v", what, err)
	}
	if lerr == nil && !world.IsObjectField(name) {
		// The property's type is recorded on its definition and never
		// changes, so null clears a value and keeps the type (§4.2, "A
		// property's type"). SetProp enforces this too; checking here gives
		// the clearer diagnostic.
		typ, _ := v.scratch.PropType(x, name)
		if nk := kindOf(res.Value); typ != "" && nk != "null" && nk != typ {
			return reject(RejectedInvariant, "%s: %s is a %s property, so %s cannot be written to it",
				what, where, typ, describeKind(res.Value))
		}
	}
	switch {
	case name == "name":
		s, _ := decodeString(res.Value) // checkBuiltinValue made sure it is one
		if err := v.playerNames(what, x, []string{s}); err != nil {
			return err
		}
		if err := v.scratch.SetName(x, s); err != nil {
			return reject(RejectedInvariant, "%s: %v", what, err)
		}
	case name == "aliases":
		var list []string
		if err := json.Unmarshal(res.Value, &list); err != nil {
			return reject(RejectedInvariant, "%s: %v", what, err)
		}
		if err := v.playerNames(what, x, list); err != nil {
			return err
		}
		if err := v.scratch.SetAliases(x, list); err != nil {
			return reject(RejectedInvariant, "%s: %v", what, err)
		}
	case res.Adds:
		if d, ok := v.scratch.DescendantDefining(x, name); ok {
			return reject(RejectedInvariant, "%s: %s was not added: %s, a descendant of %s, already defines %s",
				what, where, v.describe(d), v.describe(x), name)
		}
		o, _ := v.scratch.Object(x)
		err := v.scratch.DefineProp(x, name, world.Property{Value: res.Value, Owner: o.Owner, Perms: world.NewPropPerms})
		if err != nil {
			return reject(RejectedInvariant, "%s: %v", what, err)
		}
	default:
		if err := v.scratch.SetProp(x, name, res.Value); err != nil {
			return reject(RejectedInvariant, "%s: %v", what, err)
		}
	}
	return nil
}

// playerNames checks the names that a write gives to x, its new name or
// its new aliases, against the rules for players' names when x is a player
// (§9.2, "Names"; §4.4, "Players' names"). They apply to every such write,
// a wizard's included. A name that breaks them is a refusal with the rule's
// own words when the method acts as the typing player, as @set does, since
// the player then asked for the name; for a method acting with its owner's
// authority it is a rejection, like any other broken invariant. world's
// SetName and SetAliases enforce the same rules; checking here first gives
// the player the reason.
func (v *validation) playerNames(what string, x world.ObjID, names []string) error {
	o, ok := v.scratch.Object(x)
	if !ok || !o.Flags.Has(world.FlagPlayer) {
		return nil
	}
	for _, n := range names {
		if why := v.scratch.PlayerNameProblem(x, n); why != "" {
			if v.in.ActingAsPlayer {
				return &failure{verdict: Refused, detail: fmt.Sprintf("%s: %s", what, why), refusal: why}
			}
			return reject(RejectedInvariant, "%s: %s", what, why)
		}
	}
	return nil
}

// move checks and applies a move.
func (v *validation) move(what string, res *ResolvedEffect) error {
	x, d := res.Target, res.Dest
	what = fmt.Sprintf("%s %v to %v", what, x, d)
	covered := false
	for _, m := range v.c.Moves {
		if !v.matches(m.Object, x, false) {
			continue
		}
		for _, t := range m.To {
			if v.matches(t, d, true) {
				covered = true
				break
			}
		}
		if covered {
			break
		}
	}
	if !covered {
		return reject(RejectedContract, "%s: the contract allows no move of %v to %v", what, x, d)
	}
	if err := v.scratch.CheckMove(v.principal, x); err != nil {
		return v.denied(what, err, fmt.Sprintf("You may not move %s.", v.the(x)))
	}
	// The destination may refuse the move (§4.3, "Refusing a move"),
	// unless the move is into #-1 or skipsAccept says the mover is a
	// wizard.
	if v.in.Accept != nil && d != world.Nothing && !v.skipsAccept() {
		ref, err := v.in.Accept(v.scratch, x, d, v.in.Bindings.Caller, v.in.Bindings.This)
		if err != nil {
			return reject(RejectedPerms, "%s: the accept method of %v failed: %v", what, d, err)
		}
		if ref != nil {
			return &failure{verdict: Refused, refusal: ref.Reason, messages: ref.Messages,
				detail: fmt.Sprintf("%s: %v refused the move: %s", what, d, ref.Reason)}
		}
	}
	if err := v.scratch.Move(x, d); err != nil {
		return reject(RejectedInvariant, "%s: %v", what, err)
	}
	return nil
}

// skipsAccept reports whether this execution's moves skip the destination's
// accept method (§4.3, "Refusing a move"; nl-moo issue 85). As in
// LambdaMOO, a wizard's move skips it, so the identity the move is checked
// against must be a wizard: the method's owner, or the typing player for a
// method that acts as that player. The root method of a typed command also
// needs the typing player to be a wizard, because the shipped commands that
// move things (go, take, drop, give, put, remove) are wizard-owned and run
// for every player; were the owner enough, no lock could ever refuse an
// ordinary walk through an exit. A wizard-owned callee or hook keeps the
// skip, as the engine's own moves do.
func (v *validation) skipsAccept() bool {
	if !v.scratch.IsWizard(v.principal) {
		return false
	}
	if v.in.TypedRoot && !v.in.ActingAsPlayer {
		return v.scratch.IsWizard(world.PlayerID(v.in.Bindings.Caller))
	}
	return true
}

// create checks and applies a create (§7.3, "Creating objects").
func (v *validation) create(what string, r *resolver, res *ResolvedEffect) error {
	e := res.Effect
	what = fmt.Sprintf("%s %s", what, e.Ref)
	var err error
	if res.Parent, err = r.object(e.parent, false); err != nil {
		return reject(RejectedContract, "%s: parent: %v", what, err)
	}
	res.Owner = v.principal
	if e.owner != nil {
		if res.Owner, err = r.object(e.owner, false); err != nil {
			return reject(RejectedContract, "%s: owner: %v", what, err)
		}
		if o, _ := v.scratch.Object(res.Owner); o == nil || !o.Flags.Has(world.FlagPlayer) {
			return reject(RejectedContract, "%s: the owner %v is not a player", what, res.Owner)
		}
	}

	// Check 1 (step 2): a CreateRule for the parent with room left. When
	// several rules name the parent, the first with room is used.
	matched, slot := false, -1
	for i, cr := range v.c.Creates {
		if v.matches(cr.Parent, res.Parent, false) {
			matched = true
			if v.counts[i] < cr.Max {
				slot = i
				break
			}
		}
	}
	switch {
	case !matched:
		return reject(RejectedContract, "%s: the contract allows no child of %v to be created", what, res.Parent)
	case slot < 0:
		return reject(RejectedContract, "%s: the contract allows no more children of %v in one execution", what, res.Parent)
	}
	v.counts[slot]++

	// Check 2 (step 3): another owner only by a wizard, and the parent
	// must be fertile, the principal's, or the principal a wizard.
	if e.owner != nil && !v.scratch.IsWizard(v.principal) {
		return v.denied(what, fmt.Errorf("only a wizard's method may give a new object another owner"),
			"You may not give a new object to someone else.")
	}
	if err := v.scratch.CheckCreateChild(v.principal, res.Parent); err != nil {
		return v.denied(what, err, fmt.Sprintf("You may not create children of %s.", v.the(res.Parent)))
	}

	// Check 3 (step 3): the new object uses one unit of its owner's quota.
	// The quota is the most objects a player may own at once, and how many
	// they own is counted, not stored (§12.5). Wizards have no quota,
	// because they bypass every check (§4.4).
	if !v.scratch.IsWizard(res.Owner) {
		q, err := v.quotas.Quota(res.Owner)
		if err != nil {
			return reject(RejectedPerms, "%s: cannot read the quota of %v: %v", what, res.Owner, err)
		}
		if n := v.scratch.OwnedCount(res.Owner); n >= q {
			msg := "You have no quota left."
			if res.Owner != v.principal {
				msg = fmt.Sprintf("%s has no quota left.", capitalize(v.the(res.Owner)))
			}
			return v.denied(what, fmt.Errorf("%v owns %d objects and has a quota of %d", res.Owner, n, q), msg)
		}
	}

	// Step 4: make the object. It gets the number precreate gave it in
	// view, since both worlds allocate the same numbers in the same order.
	id, err := v.scratch.Create(res.Parent, res.Owner, e.Name, 0)
	if err != nil {
		return reject(RejectedInvariant, "%s: %v", what, err)
	}
	if want, ok := v.ph[e.Ref]; !ok || want != id {
		return reject(RejectedInvariant, "%s: internal error: %s became %v, expected %v", what, e.Ref, id, want)
	}
	res.NewID = id
	v.out.Created[e.Ref] = id
	return nil
}

// call checks a call: against the contract (step 2), and against the
// rules on who may call what (step 3, §4.4 "Who may call a method" and
// "Acting as the typing player"). Every failure of step 3 here is a
// rejection, even for a method acting as the typing player, because a call
// that can never be allowed is a broken method, not the world saying no
// (§7.4, step 3). The callee's own execution is the caller's business: a
// Session resumes from the state it left.
func (v *validation) call(what string, res *ResolvedEffect) error {
	x := res.Target
	what = fmt.Sprintf("%s %v:%s", what, x, res.Method)
	covered := false
	for _, cr := range v.c.Calls {
		if strings.EqualFold(cr.Method, res.Method) && v.matches(cr.Object, x, false) {
			covered = true
			// One CallRule marked may_refuse is enough (§8.6).
			res.MayRefuse = res.MayRefuse || cr.MayRefuse
		}
	}
	if !covered {
		return reject(RejectedContract, "%s: the contract allows no call to %v:%s", what, x, res.Method)
	}

	// Step 3. The callee must exist, defined on x or inherited (§9.3,
	// "Removing a method").
	m, _, err := v.scratch.LookupMethod(x, res.Method)
	if err != nil {
		return reject(RejectedPerms, "%s: %s has no method named %q, defined or inherited", what, v.describe(x), res.Method)
	}
	// No call reaches a hook or accept.
	if strings.HasPrefix(m.Signature, SystemSignaturePrefix) {
		return reject(RejectedPerms, "%s: %v:%s has the signature %q, and no call may reach a method with a system: signature", what, x, m.Name, m.Signature)
	}
	cc, err := ParseContract(m.Contract)
	if err != nil {
		return reject(RejectedPerms, "%s: the contract of %v:%s is malformed: %v", what, x, m.Name, err)
	}
	if cc.RunsAs == RunsAsPlayer {
		// Only an execution that acts as the typing player may call a
		// method that does, whatever its x bit and whoever the caller is.
		if !v.in.ActingAsPlayer {
			return reject(RejectedPerms, "%s: %v:%s acts as the typing player, so only a method acting as that player may call it", what, x, m.Name)
		}
	} else if err := v.scratch.CheckExecMethod(v.principal, x, res.Method); err != nil {
		return reject(RejectedPerms, "%s: the x bit of %v:%s is clear, and %v neither owns it nor is a wizard", what, x, m.Name, v.principal)
	}
	if len(res.Effect.Args) > 0 {
		res.Args = make(map[string]json.RawMessage, len(res.Effect.Args))
		for k, a := range res.Effect.Args {
			res.Args[k] = v.substitute(a)
		}
	}
	return nil
}

// message checks message number i (§7.3, "Who hears a message").
func (v *validation) message(i int, m Message) error {
	what := fmt.Sprintf("messages[%d]", i)
	r := v.resolver(v.view)
	x, err := r.object(m.scope, true)
	if err != nil {
		return reject(RejectedContract, "%s: scope: %v", what, err)
	}
	if x == world.Nothing {
		// Addressed to #-1, as a hook's message to the caller of an
		// engine-caused event is: dropped, not an error (§4.3).
		return nil
	}
	covered := false
	for _, s := range v.c.Messages {
		if v.matches(s, x, false) {
			covered = true
			break
		}
	}
	if !covered {
		return reject(RejectedContract, "%s: the contract allows no message to %v", what, x)
	}
	xo, _ := v.view.Object(x)
	isPlayer := xo.Flags.Has(world.FlagPlayer)
	if m.Kind != "" && isPlayer {
		return reject(RejectedContract, "%s: speech is said in a place, so a message of kind %q may not be addressed to the player %v (§7.3)", what, m.Kind, x)
	}
	rm := ResolvedMessage{Message: m, ScopeID: x}
	excluded := map[world.ObjID]bool{}
	for j, s := range m.exclude {
		id, err := r.object(s, true)
		if err != nil {
			return reject(RejectedContract, "%s: exclude[%d]: %v", what, j, err)
		}
		excluded[id] = true
		rm.ExcludeIDs = append(rm.ExcludeIDs, id)
	}
	for _, k := range sortedKeys(m.Personal) {
		id, _ := world.ParseObjID(k) // the parse checked it
		hears := false
		if o, ok := v.view.Object(id); ok && o.Flags.Has(world.FlagPlayer) && !excluded[id] {
			hears = id == x || (!isPlayer && o.Location == x)
		}
		if !hears {
			return reject(RejectedContract, "%s: personal text for %s, who does not hear the message", what, k)
		}
	}
	v.out.Messages = append(v.out.Messages, rm)
	return nil
}

// checkReturn checks the document's value against Returns (§7.3, "Return
// values"): present on every ok result when Returns is declared, absent
// otherwise, and of the declared type and range.
func (v *validation) checkReturn(result string, value json.RawMessage) error {
	switch {
	case result == ResultRefuse && value != nil:
		return reject(RejectedParse, "value: a refusal carries no value (§7.3, \"Return values\")")
	case v.c.Returns == nil && value != nil:
		return reject(RejectedContract, "value: the contract declares no return value")
	case v.c.Returns != nil && result == ResultOK && value == nil:
		return reject(RejectedContract, "value: the contract declares a return value, so an ok result must carry one")
	case v.c.Returns != nil && value != nil:
		val := v.substitute(value)
		if err := v.c.Returns.checkValue(val); err != nil {
			return reject(RejectedContract, "value: %v", err)
		}
		v.out.Value = val
	}
	return nil
}

// denied reports a failed permission check (step 3): a refusal with the
// player's message when the method acts as the typing player, and a
// rejection otherwise (§4.4, "When the player lacks the right").
func (v *validation) denied(what string, err error, playerMsg string) error {
	if v.in.ActingAsPlayer {
		return &failure{verdict: Refused, detail: fmt.Sprintf("%s: %v", what, err), refusal: playerMsg}
	}
	return reject(RejectedPerms, "%s: %v", what, err)
}

// substitute replaces every JSON string in raw that is exactly a placeholder
// of this execution with the object number it stands for, so that a value
// or argument may name a new object (§7.3). Anything else is unchanged.
func (v *validation) substitute(raw json.RawMessage) json.RawMessage {
	if len(v.ph) == 0 || !bytes.Contains(raw, []byte("#new")) {
		return raw
	}
	val, err := decodeValue(raw)
	if err != nil {
		return raw
	}
	var walk func(any) any
	walk = func(x any) any {
		switch t := x.(type) {
		case string:
			if id, ok := v.ph[t]; ok {
				return id.String()
			}
		case []any:
			for i := range t {
				t[i] = walk(t[i])
			}
		case map[string]any:
			for k := range t {
				t[k] = walk(t[k])
			}
		}
		return x
	}
	out, err := json.Marshal(walk(val))
	if err != nil {
		return raw
	}
	return out
}

// checkBuiltinValue checks a value written to one of §4.2's built-in
// properties, which are engine-validated, against the type the engine
// relies on. Names that are not built-in pass.
func checkBuiltinValue(name string, val json.RawMessage) error {
	k := kindOf(val)
	ok := true
	var want string
	switch name {
	case "name":
		s, isStr := decodeString(val)
		ok, want = isStr && strings.TrimSpace(s) != "", "a non-empty string"
	case "aliases":
		want = "a list of strings"
		var list []json.RawMessage
		ok = k == "list" && json.Unmarshal(val, &list) == nil
		for _, e := range list {
			ok = ok && kindOf(e) == "string"
		}
	case "description":
		ok, want = k == "string", "a string"
	case "proper", "plural":
		ok, want = k == "boolean", "true or false"
	case "article":
		ok, want = k == "string" || k == "null", "a string or null"
	case "pronouns":
		ok, want = k == "map" || k == "null", "a map of pronoun forms or null"
	case "home":
		ok, want = checkType(TypeObject, val) == nil, "an object number"
	}
	if !ok {
		return fmt.Errorf("the built-in property %s must be %s, not %s", name, want, describeValue(val))
	}
	return nil
}

// the renders an object for a player's message the way §4.5's the() does
// in its simplest form: the name alone for a proper name, or "the" and the
// name. A player's name is proper unless its proper property says
// otherwise. M5's template renderer replaces this with the full rules.
func (v *validation) the(id world.ObjID) string {
	o, ok := v.scratch.Object(id)
	if !ok {
		return id.String()
	}
	proper := o.Flags.Has(world.FlagPlayer)
	if p, _, err := v.scratch.LookupProp(id, "proper"); err == nil {
		proper = kindOf(p.Value) == "boolean" && bytes.Equal(bytes.TrimSpace(p.Value), []byte("true"))
	}
	if proper {
		return o.Name
	}
	return "the " + o.Name
}

// describe renders an object for a diagnostic: its name and number, as in
// "the cracked lamp (#2081)".
func (v *validation) describe(id world.ObjID) string {
	return fmt.Sprintf("%s (%v)", v.the(id), id)
}

// capitalize upper-cases the first letter of s, for a sentence that starts
// with "the".
func capitalize(s string) string {
	if strings.HasPrefix(s, "the ") {
		return "The " + s[4:]
	}
	return s
}
