// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package mech

// This file is the save-time checks of §4.5 ("Save-time checks"), which
// @program, M7's @program/raw and the bootstrap loader run when they save a
// method, together with the contract checks of §7.2 and §7.8 that M2 wrote
// (contract.EffectContract.Check) and the rules on RunsAs: player of §4.4.
//
// A failed check stops the save with a message that names what is wrong.
// The checks that need no world state come first; those on calls resolve
// the targets they can (this, an object number, a $name) against the world,
// as §8.2 asks, and leave the rest to run time, where the validator checks
// every effect anyway ("one enforcement path"). The proof that a rule stays
// inside its contract is a comparison of text (§7.8, "Matching a contract"):
// a rule's selectors must equal the contract's, a placeholder matches
// created, and the wildcard * matches anything.
//
// Save also produces warnings, which do not block it (§4.5): a then branch
// that tests for "refuse" on a call not marked may_refuse, a rule that can
// fall through to the default refusal, a this.p path naming a property the
// object does not have, a move with no message for anyone but the caller,
// and the warnings on calls of §4.4 and §4.5 (a call that the owner cannot
// make, an x bit set on a command, a call that reaches a natural-language
// method).

import (
	"fmt"
	"sort"
	"strings"

	"github.com/fpl9000/nl-moo/internal/contract"
	"github.com/fpl9000/nl-moo/internal/world"
)

// Report is what a successful check returns.
type Report struct {
	// Rule is the parsed rule, or nil for a method with none.
	Rule *Rule
	// Reads, for a mechanical method, are the paths its rule reads,
	// computed at save time and stored in place of anything the builder
	// supplied (§4.5, "How the other Method fields apply"). nil for any
	// other method, whose Reads stay the builder's.
	Reads []string
	// Warnings do not block the save.
	Warnings []string
}

// CheckMethod runs the save-time checks on method m, to be saved on object
// obj of world w. It returns an error, and no report, if the method may not
// be saved.
func CheckMethod(w *world.World, obj world.ObjID, m world.Method) (*Report, error) {
	ck := &checker{w: w, obj: obj, m: m, rep: &Report{}}
	if err := ck.run(); err != nil {
		return nil, fmt.Errorf("%v:%s: %w", obj, m.Name, err)
	}
	return ck.rep, nil
}

type checker struct {
	w   *world.World
	obj world.ObjID
	m   world.Method
	rep *Report

	c           *contract.EffectContract
	ctx         contract.SaveContext
	hook        bool // the signature begins with system:
	accept      bool // the method is accept
	wizardOwned bool
	rule        *Rule
}

func (ck *checker) warn(format string, args ...any) {
	ck.rep.Warnings = append(ck.rep.Warnings, fmt.Sprintf(format, args...))
}

func (ck *checker) run() error {
	m := ck.m
	if _, err := m.Kind(); err != nil {
		return err
	}
	var err error
	if ck.c, err = contract.ParseContract(m.Contract); err != nil {
		return fmt.Errorf("contract: %v", err)
	}
	ck.hook = strings.HasPrefix(m.Signature, contract.SystemSignaturePrefix)
	ck.accept = m.Signature == contract.SystemSignaturePrefix+"accept"
	ck.wizardOwned = ck.w.IsWizard(m.Owner)
	ck.ctx = contract.SaveContext{WizardOwned: ck.wizardOwned, Hook: ck.hook}
	if err := ck.c.Check(ck.ctx); err != nil {
		return fmt.Errorf("contract: %v", err)
	}

	// RunsAs: player (§4.4, "Who may set it").
	if ck.c.RunsAs == contract.RunsAsPlayer {
		switch {
		case !ck.wizardOwned:
			return fmt.Errorf("only a wizard-owned method may set runs_as \"player\"; a non-wizard's method acting as whoever typed it would lend its author their rights (§4.4)")
		case ck.hook:
			return fmt.Errorf("a method with a system: signature cannot set runs_as \"player\", because no player typed anything (§4.4)")
		case m.Perms&world.MethodExec != 0:
			return fmt.Errorf("a method that sets runs_as \"player\" keeps its x bit clear, because only a method acting as the typing player may call it (§4.4)")
		}
	}
	if ck.hook && ck.c.Returns != nil {
		return fmt.Errorf("accept and the hooks may not declare returns (§7.3)")
	}
	if ck.accept && m.Body != "" {
		return fmt.Errorf("accept must be mechanical, because it runs inside every move (§4.3)")
	}
	if !ck.hook && m.Perms&world.MethodExec != 0 {
		ck.warn("%s has its x bit set and a command signature, so it can be reached both by typing and by calls, and caller names the typing player in one and the calling object in the other (§4.4)", m.Name)
	}

	kind, _ := m.Kind()
	if len(m.Rule) == 0 || string(m.Rule) == "null" {
		return nil // an NL method with no fallback: nothing more to check
	}
	if ck.rule, err = ParseRule(m.Rule); err != nil {
		return fmt.Errorf("rule: %v", err)
	}
	ck.rep.Rule = ck.rule
	if err := ck.checkRule(); err != nil {
		return err
	}
	if err := ck.checkCalls(kind == world.NaturalLanguage); err != nil {
		return err
	}
	ck.warnings()
	if kind == world.Mechanical {
		ck.rep.Reads = ck.reads()
	}
	return nil
}

// checkRule checks the rule against the contract and the kind of method.
func (ck *checker) checkRule() error {
	r := ck.rule
	if r.Draws > 0 && !ck.c.Random {
		return fmt.Errorf("rule: it makes %d random draws, so its contract must set random (§4.5)", r.Draws)
	}
	for _, c := range r.Cases {
		if err := ck.exprRoots(c.When, false, c.where+".when"); err != nil {
			return err
		}
	}
	for _, o := range r.all {
		if o.Result == contract.ResultRefuse && len(o.Effects) > 0 {
			return fmt.Errorf("%s: a refusal has no effects (§4.5)", o.where)
		}
		if o.Result == contract.ResultOK {
			switch {
			case ck.c.Returns != nil && o.Return == nil:
				return fmt.Errorf("%s: the contract declares returns, so every ok outcome must have a return", o.where)
			case ck.c.Returns == nil && o.Return != nil:
				return fmt.Errorf("%s.return: the contract declares no returns", o.where)
			case o.Return != nil:
				if err := ck.exprRoots(o.Return, false, o.where+".return"); err != nil {
					return err
				}
				if k := evidentKind(o.Return.n); k != "" && !ck.c.Returns.AllowsKind(k) {
					return fmt.Errorf("%s.return: the contract returns %s, but this is a %s", o.where, ck.c.Returns.Type, k)
				}
			}
		}
		if err := ck.block(o.Effects, o.Messages, false); err != nil {
			return err
		}
	}
	return nil
}

// block checks a block of effects and messages. inThen says whether it is
// inside a then branch, where the root result is bound.
func (ck *checker) block(effects []*EffectTmpl, msgs []*MessageTmpl, inThen bool) error {
	for _, e := range effects {
		if ck.accept {
			return fmt.Errorf("%s: accept has no effects in any outcome (§4.3)", e.where)
		}
		if err := ck.effect(e, inThen); err != nil {
			return err
		}
	}
	for _, m := range msgs {
		if err := ck.message(m, inThen); err != nil {
			return err
		}
	}
	return nil
}

// selector checks a rule's selector for its place (§7.8): an effect's
// object, destination, parent or owner, or a message's scope or exclusion.
func (ck *checker) selector(s *contract.Selector, where string) error {
	if _, err := contract.Check(s.Text, contract.ObjectSel, contract.InEffect, ck.ctx); err != nil {
		return fmt.Errorf("%s: %v", where, err)
	}
	return nil
}

// covers reports whether contract selector cs covers rule selector s, as
// text (§7.8, "Matching a contract").
func covers(cs, s *contract.Selector) bool {
	switch {
	case cs.Root == contract.RootWildcard:
		return true
	case cs.Root == contract.RootCreated && len(cs.Steps) == 0:
		return s.Root == contract.RootPlaceholder && len(s.Steps) == 0
	}
	return cs.Text == s.Text
}

func (ck *checker) effect(e *EffectTmpl, inThen bool) error {
	for _, x := range []*Expr{e.ObjExpr, e.PropExpr, e.Expr, e.NameExpr} {
		if x != nil {
			if err := ck.exprRoots(x, inThen, e.where); err != nil {
				return err
			}
		}
	}
	for _, a := range e.Args {
		if err := ck.exprRoots(a.Expr, inThen, e.where+".args."+a.Name); err != nil {
			return err
		}
	}
	for _, s := range []*contract.Selector{e.Obj, e.To, e.Parent, e.Owner} {
		if s != nil {
			if err := ck.selector(s, e.where); err != nil {
				return err
			}
		}
	}
	switch e.Op {
	case contract.OpMove:
		for _, mr := range ck.c.Moves {
			// A computed object (obj_expr) is covered only by a MoveRule
			// for the wildcard * (§4.5, "Computed names").
			if e.ObjExpr != nil {
				if mr.Object.Root != contract.RootWildcard {
					continue
				}
			} else if !covers(mr.Object, e.Obj) {
				continue
			}
			for _, to := range mr.To {
				if covers(to, e.To) {
					return nil
				}
			}
		}
		what := "obj_expr (which needs a move rule for *)"
		if e.Obj != nil {
			what = e.Obj.Text
		}
		return fmt.Errorf("%s: the contract has no move of %s to %s (§4.5, \"Save-time checks\")", e.where, what, e.To.Text)
	case contract.OpSetProp:
		return ck.setProp(e)
	case contract.OpCreate:
		if e.Owner != nil && !ck.wizardOwned {
			return fmt.Errorf("%s: only a wizard-owned method may give a new object another owner (§7.3)", e.where)
		}
		for _, cr := range ck.c.Creates {
			if covers(cr.Parent, e.Parent) {
				return nil
			}
		}
		return fmt.Errorf("%s: the contract allows no child of %s to be created", e.where, e.Parent.Text)
	case contract.OpCall:
		covered := false
		for _, cr := range ck.c.Calls {
			if covers(cr.Object, e.Obj) && strings.EqualFold(cr.Method, e.Method) {
				covered = true
			}
		}
		if !covered {
			return fmt.Errorf("%s: the contract allows no call to %s:%s", e.where, e.Obj.Text, e.Method)
		}
		for _, b := range e.Then {
			if err := ck.exprRoots(b.When, true, b.where+".when"); err != nil {
				return err
			}
			if err := ck.block(b.Effects, b.Messages, true); err != nil {
				return err
			}
		}
	}
	return nil
}

// setProp checks a set_prop against the contract's Writes (§4.5, "Computed
// names"; §7.8).
func (ck *checker) setProp(e *EffectTmpl) error {
	if e.Prop != "" && world.IsReadOnlyName(e.Prop) {
		return fmt.Errorf("%s: %s cannot be written by any method; it is kept by the server", e.where, e.Prop)
	}
	matches := func(w contract.WriteRule) bool {
		obj := w.Prop.ObjectPart()
		objOK := false
		switch {
		case e.ObjExpr != nil:
			objOK = obj.Root == contract.RootWildcard // only *.* or *.prop
		default:
			objOK = covers(obj, e.Obj)
		}
		if !objOK {
			return false
		}
		if e.PropExpr != nil {
			return w.Prop.Prop == "*"
		}
		return w.Prop.Prop == "*" || w.Prop.Prop == e.Prop
	}
	var rule *contract.WriteRule
	for i := range ck.c.Writes {
		if matches(ck.c.Writes[i]) {
			rule = &ck.c.Writes[i]
			break
		}
	}
	if rule == nil {
		target := "obj_expr"
		if e.Obj != nil {
			target = e.Obj.Text
		}
		prop := e.Prop
		if e.PropExpr != nil {
			prop = "*"
		}
		return fmt.Errorf("%s: the contract allows no write to %s.%s (§4.5, \"Save-time checks\")", e.where, target, prop)
	}
	switch {
	case e.Value != nil:
		if err := rule.CheckValue(e.Value); err != nil {
			return fmt.Errorf("%s.value: %v", e.where, err)
		}
	case e.Expr != nil:
		if k := evidentKind(e.Expr.n); k != "" && !rule.AllowsKind(k) {
			return fmt.Errorf("%s.expr: the contract writes %s, but this is a %s", e.where, rule.Type, k)
		}
	}
	return nil
}

func (ck *checker) message(m *MessageTmpl, inThen bool) error {
	if err := ck.selector(m.Scope, m.where+".scope"); err != nil {
		return err
	}
	for _, s := range m.Exclude {
		if err := ck.selector(s, m.where+".exclude"); err != nil {
			return err
		}
	}
	if ck.accept && m.Scope.Text != "caller" {
		return fmt.Errorf("%s: accept's messages go only to caller (§4.3)", m.where)
	}
	covered := false
	for _, s := range ck.c.Messages {
		if covers(s, m.Scope) {
			covered = true
		}
	}
	if !covered {
		return fmt.Errorf("%s: the contract's messages do not include %s", m.where, m.Scope.Text)
	}
	if m.Words != nil {
		if err := ck.exprRoots(m.Words, inThen, m.where+".words"); err != nil {
			return err
		}
	}
	for _, p := range m.Text.parts {
		if p.ph != nil {
			if err := ck.nodeRoots(p.ph, inThen, m.where+".text"); err != nil {
				return err
			}
		}
	}
	return nil
}

// exprRoots checks the roots an expression uses: result only inside then
// branches, and event, dobj and iobj as §7.8 allows them for the kind of
// method.
func (ck *checker) exprRoots(x *Expr, inThen bool, where string) error {
	return ck.nodeRoots(x.n, inThen, where)
}

func (ck *checker) nodeRoots(n node, inThen bool, where string) error {
	var err error
	walkNodes(n, func(n node) {
		p, ok := n.(*pathNode)
		if !ok || err != nil {
			return
		}
		switch {
		case p.root == rootResult && !inThen:
			err = fmt.Errorf("%s: result is bound only inside a call's then branches", where)
		case (p.root == rootDobj || p.root == rootIobj) && ck.hook:
			err = fmt.Errorf("%s: %s is always #-1 in a method with a system: signature", where, p.text)
		case p.root == rootEvent && !ck.hook && len(p.steps) > 0:
			err = fmt.Errorf("%s: event is bound only in hooks and accept; here it is null", where)
		}
	})
	return err
}

// evidentKind returns the JSON kind of a value when its expression makes it
// evident (§4.5, "Save-time checks"): a comparison or a logical operator is
// boolean, "-" is a number, a literal is its own kind. "" means it cannot be
// known before run time.
func evidentKind(n node) string {
	switch t := n.(type) {
	case *litNode:
		switch t.v.(type) {
		case bool:
			return contract.TypeBoolean
		case float64:
			return contract.TypeNumber
		case string:
			return contract.TypeString
		case nil:
			return contract.TypeNull
		case []any:
			return contract.TypeList
		}
	case *unaryNode:
		return contract.TypeBoolean
	case *binNode:
		switch t.op {
		case "-":
			return contract.TypeNumber
		case "+":
			if l, r := evidentKind(t.l), evidentKind(t.r); l == r {
				return l
			}
			return ""
		}
		return contract.TypeBoolean
	case *callNode:
		switch t.name {
		case "valid", "has", "has_flag", "inside", "is_json":
			return contract.TypeBoolean
		case "len", "min", "max", "random":
			return contract.TypeNumber
		case "names", "trim", "lower", "id":
			return contract.TypeString
		case "list", "without", "with_flag", "without_flag", "split":
			return contract.TypeList
		case "dict":
			return contract.TypeMap
		}
	}
	return ""
}

// calls lists every call of the rule, with whether its then branches test
// for a refusal.
func (ck *checker) calls() []*EffectTmpl {
	var out []*EffectTmpl
	var walk func(effects []*EffectTmpl)
	walk = func(effects []*EffectTmpl) {
		for _, e := range effects {
			if e.Op == contract.OpCall {
				out = append(out, e)
				for _, b := range e.Then {
					walk(b.Effects)
				}
			}
		}
	}
	for _, o := range ck.rule.all {
		walk(o.Effects)
	}
	return out
}

// target resolves a call's object at save time, when it can (§8.2): this is
// the object being programmed, and an object number and a $name with no
// steps name their objects.
func target(w *world.World, this world.ObjID, s *contract.Selector) (world.ObjID, bool) {
	if len(s.Steps) > 0 {
		return world.Nothing, false
	}
	switch s.Root {
	case contract.RootThis:
		return this, true
	case contract.RootObjID:
		return s.ID, w.IsLive(s.ID)
	case contract.RootSystem:
		p, _, err := w.LookupProp(world.SystemObject, s.Ref)
		if err != nil {
			return world.Nothing, false
		}
		v, err := fromJSON(p.Value)
		if err != nil {
			return world.Nothing, false
		}
		id, ok := v.(world.ObjID)
		return id, ok && w.IsLive(id)
	}
	return world.Nothing, false
}

// checkCalls makes the checks on calls that need the world (§4.4, §4.5,
// §8.2): no call reaches a system: method, no call closes a cycle among the
// calls whose targets resolve, and a fallback reaches no NL method. It warns
// about calls the owner cannot make and calls that reach NL methods.
func (ck *checker) checkCalls(fallback bool) error {
	type key struct {
		obj  world.ObjID
		name string
	}
	self := key{ck.obj, world.MethodKey(ck.m.Name)}
	var nl []string
	visited := map[key]bool{}
	// visit follows the resolvable calls of a rule that runs with this
	// bound to `this`, depth first.
	var visit func(rule *Rule, this world.ObjID, depth int) error
	visit = func(rule *Rule, this world.ObjID, depth int) error {
		var walk func(effects []*EffectTmpl) error
		walk = func(effects []*EffectTmpl) error {
			for _, e := range effects {
				if e.Op != contract.OpCall {
					continue
				}
				for _, b := range e.Then {
					if err := walk(b.Effects); err != nil {
						return err
					}
				}
				t, ok := target(ck.w, this, e.Obj)
				if !ok {
					continue
				}
				k := key{t, world.MethodKey(e.Method)}
				if k == self {
					// The call reaches the method being saved, directly
					// or through the methods it calls.
					return fmt.Errorf("%s: the call to %v:%s closes a cycle of calls back to %s (§8.2)", e.where, t, e.Method, ck.m.Name)
				}
				cm, _, err := ck.w.LookupMethod(t, e.Method)
				found := err == nil
				if !found {
					if depth == 0 {
						ck.warn("%s: %v has no method %s yet, so the call will fail unless one is added", e.where, t, e.Method)
					}
					continue
				}
				if strings.HasPrefix(cm.Signature, contract.SystemSignaturePrefix) {
					return fmt.Errorf("%s: %v:%s has a system: signature, and no call may reach one (§4.4)", e.where, t, cm.Name)
				}
				if depth == 0 {
					cc, _ := contract.ParseContract(cm.Contract)
					if cc != nil && cc.RunsAs == contract.RunsAsPlayer {
						if ck.c.RunsAs != contract.RunsAsPlayer {
							ck.warn("%s: %v:%s acts as the typing player, so only a method that also does may call it (§4.4)", e.where, t, cm.Name)
						}
					} else if err := ck.w.CheckExecMethod(ck.m.Owner, t, e.Method); err != nil {
						ck.warn("%s: the x bit of %v:%s is clear and %v neither owns it nor is a wizard, so the call will be rejected unless that changes (§4.4)", e.where, t, cm.Name, ck.m.Owner)
					}
				}
				kind, _ := cm.Kind()
				if kind == world.NaturalLanguage {
					nl = append(nl, fmt.Sprintf("%v:%s", t, cm.Name))
					continue
				}
				if visited[k] || depth >= MaxExecutions {
					continue
				}
				visited[k] = true
				cr, err := ParseRule(cm.Rule)
				if err != nil {
					continue
				}
				if err := visit(cr, t, depth+1); err != nil {
					return err
				}
			}
			return nil
		}
		for _, o := range rule.all {
			if err := walk(o.Effects); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(ck.rule, ck.obj, 0); err != nil {
		return err
	}
	switch {
	case len(nl) > 0 && fallback:
		return fmt.Errorf("a fallback rule may not reach a natural-language method, because it runs exactly when an inference cannot, and this one reaches %s (§4.5, \"Calls\")", strings.Join(nl, ", "))
	case len(nl) == 1:
		ck.warn("the rule's calls reach the natural-language method %s, so this method can take seconds and cost an inference (§4.5, \"Calls\")", nl[0])
	case len(nl) > 1:
		ck.warn("the rule's calls reach the natural-language methods %s, each a separate inference that waits for the one before it (§4.5, \"Calls\")", strings.Join(nl, ", "))
	}
	return nil
}

// warnings adds §4.5's four save-time warnings.
func (ck *checker) warnings() {
	r := ck.rule
	// 1. A then branch that tests for "refuse" on a call not marked
	//    may_refuse can never be taken.
	for _, e := range ck.calls() {
		mayRefuse := false
		for _, cr := range ck.c.Calls {
			if covers(cr.Object, e.Obj) && strings.EqualFold(cr.Method, e.Method) && cr.MayRefuse {
				mayRefuse = true
			}
		}
		if mayRefuse {
			continue
		}
		for _, b := range e.Then {
			if testsRefuse(b.When.n) {
				ck.warn("%s: this branch tests for a refusal, but the call to %s:%s is not marked may_refuse, so a refusal cancels the whole invocation and the branch can never be taken (§8.6)", b.where, e.Obj.Text, e.Method)
			}
		}
	}
	// 2. A rule whose last case is not true and that has no else can fall
	//    through to the default refusal.
	if r.Else == nil {
		last := len(r.Cases) - 1
		if last < 0 || !isTrue(r.Cases[last].When.n) {
			ck.warn("the rule has no else and its last case is not true, so it can fall through to the default refusal, \"You can't do that.\"")
		}
	}
	// 3. A this.p path naming a property the object does not define or
	//    inherit is probably a typo.
	seen := map[string]bool{}
	ck.paths(func(root rootKind, first, where string) {
		if root != rootThis || first == "" || seen[first] || world.IsObjectField(first) || first == "quota" {
			return
		}
		seen[first] = true
		if _, _, err := ck.w.LookupProp(ck.obj, first); err != nil {
			ck.warn("%s: %v has no property %q, defined or inherited; is this.%s a typo?", where, ck.obj, first, first)
		}
	})
	// 4. An outcome that moves something but has no message for anyone
	//    other than the caller makes a change others cannot see, because
	//    the engine narrates no moves (§10).
	for _, o := range r.all {
		moves, others := false, false
		var walk func(effects []*EffectTmpl, msgs []*MessageTmpl)
		walk = func(effects []*EffectTmpl, msgs []*MessageTmpl) {
			for _, e := range effects {
				if e.Op == contract.OpMove {
					moves = true
				}
				for _, b := range e.Then {
					walk(b.Effects, b.Messages)
				}
			}
			for _, m := range msgs {
				if m.Scope.Text != "caller" {
					others = true
				}
			}
		}
		walk(o.Effects, o.Messages)
		if moves && !others {
			ck.warn("%s: it moves something but tells no one but the caller, and the engine narrates no moves, so others in the room will not see it (§10)", o.where)
		}
	}
}

// testsRefuse reports whether a guard compares result.status with "refuse".
func testsRefuse(n node) bool {
	found := false
	walkNodes(n, func(n node) {
		b, ok := n.(*binNode)
		if !ok || (b.op != "==" && b.op != "!=") {
			return
		}
		isStatus := func(n node) bool {
			p, ok := n.(*pathNode)
			return ok && p.root == rootResult && len(p.steps) == 1 && p.steps[0] == "status"
		}
		isRefuse := func(n node) bool {
			l, ok := n.(*litNode)
			return ok && l.v == contract.ResultRefuse
		}
		if (isStatus(b.l) && isRefuse(b.r)) || (isRefuse(b.l) && isStatus(b.r)) {
			found = true
		}
	})
	return found
}

func isTrue(n node) bool {
	l, ok := n.(*litNode)
	return ok && l.v == true
}

// paths calls f with the root and first step of every path the rule reads,
// in expressions, templates and selectors.
func (ck *checker) paths(f func(root rootKind, first, where string)) {
	exprNode := func(n node, where string) {
		walkNodes(n, func(n node) {
			if p, ok := n.(*pathNode); ok {
				first := ""
				if len(p.steps) > 0 {
					first = p.steps[0]
				}
				f(p.root, first, where)
			}
		})
	}
	expr := func(x *Expr, where string) {
		if x != nil {
			exprNode(x.n, where)
		}
	}
	sel := func(s *contract.Selector, where string) {
		if s == nil || s.Root != contract.RootThis {
			return
		}
		first := ""
		if len(s.Steps) > 0 {
			first = s.Steps[0].Name
		}
		f(rootThis, first, where)
	}
	var block func(effects []*EffectTmpl, msgs []*MessageTmpl)
	block = func(effects []*EffectTmpl, msgs []*MessageTmpl) {
		for _, e := range effects {
			for _, x := range []*Expr{e.ObjExpr, e.PropExpr, e.Expr, e.NameExpr} {
				expr(x, e.where)
			}
			for _, a := range e.Args {
				expr(a.Expr, e.where)
			}
			for _, s := range []*contract.Selector{e.Obj, e.To, e.Parent, e.Owner} {
				sel(s, e.where)
			}
			for _, b := range e.Then {
				expr(b.When, b.where)
				block(b.Effects, b.Messages)
			}
		}
		for _, m := range msgs {
			sel(m.Scope, m.where)
			for _, s := range m.Exclude {
				sel(s, m.where)
			}
			expr(m.Words, m.where)
			for _, p := range m.Text.parts {
				if p.ph != nil {
					exprNode(p.ph, m.where)
				}
			}
		}
	}
	for _, c := range ck.rule.Cases {
		expr(c.When, c.where)
	}
	for _, o := range ck.rule.all {
		expr(o.Return, o.where)
		block(o.Effects, o.Messages)
	}
}

// reads computes a mechanical method's Reads: the paths its rule reads, as
// read selectors, sorted and without repeats (§4.5, "How the other Method
// fields apply"; §7.8). A path that is not a valid read selector, such as
// one through result or a placeholder, is left out, because nothing reads it
// from the world.
func (ck *checker) reads() []string {
	set := map[string]bool{}
	add := func(text string) {
		if _, err := contract.Check(text, contract.ReadSel, contract.InReads, ck.ctx); err == nil {
			set[text] = true
		}
	}
	exprNode := func(n node) {
		walkNodes(n, func(n node) {
			p, ok := n.(*pathNode)
			if !ok {
				return
			}
			switch p.root {
			case rootResult, rootPlaceholder, rootPrep:
				return
			case rootSystem:
				add(p.text)
			default:
				if len(p.steps) > 0 {
					add(p.text)
				}
			}
		})
	}
	expr := func(x *Expr) {
		if x != nil {
			exprNode(x.n)
		}
	}
	sel := func(s *contract.Selector) {
		if s != nil && (len(s.Steps) > 0 || s.Root == contract.RootSystem) && s.Root != contract.RootPlaceholder {
			add(s.Text)
		}
	}
	var block func(effects []*EffectTmpl, msgs []*MessageTmpl)
	block = func(effects []*EffectTmpl, msgs []*MessageTmpl) {
		for _, e := range effects {
			for _, x := range []*Expr{e.ObjExpr, e.PropExpr, e.Expr, e.NameExpr} {
				expr(x)
			}
			for _, a := range e.Args {
				expr(a.Expr)
			}
			for _, s := range []*contract.Selector{e.Obj, e.To, e.Parent, e.Owner} {
				sel(s)
			}
			for _, b := range e.Then {
				expr(b.When)
				block(b.Effects, b.Messages)
			}
		}
		for _, m := range msgs {
			sel(m.Scope)
			for _, s := range m.Exclude {
				sel(s)
			}
			expr(m.Words)
			for _, p := range m.Text.parts {
				if p.ph != nil {
					exprNode(p.ph)
				}
			}
		}
	}
	for _, c := range ck.rule.Cases {
		expr(c.When)
	}
	for _, o := range ck.rule.all {
		expr(o.Return)
		block(o.Effects, o.Messages)
	}
	out := make([]string, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
