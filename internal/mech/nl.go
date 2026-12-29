// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package mech

// This file holds what the orchestrator of M9 (internal/exec) borrows from
// the evaluator when it runs a natural-language method:
//
//   - Acceptor runs a destination's mechanical accept method (§4.3,
//     "Refusing a move") for each move an NL effects document makes, as the
//     evaluator does for a rule's moves, and keeps what those accept
//     executions said and did, so that the engine can deliver their
//     messages and log them.
//   - TextProperties reads an object's name and text properties with the
//     derived pronoun set, for the snapshot an NL prompt carries (§7.7,
//     item 4), with the same defaults the template functions use, so that
//     the prose a model writes and the prose a rule writes agree.
//   - RenderThe renders "the lamp" for an object, for the deterministic
//     beat the session prints when it starts an inference (§9.2).

import (
	"strings"

	"github.com/fpl9000/nl-moo/internal/contract"
	"github.com/fpl9000/nl-moo/internal/world"
)

// Acceptor runs accept methods for the moves of one validation of an NL
// effects document. Make a new one for each validation, because a document
// is validated twice, against its snapshot and again at commit (engine
// CommitEffects), and only the second validation's accept executions are
// the ones that count. It is not safe for concurrent use.
type Acceptor struct {
	t *tree
}

// NewAcceptor returns an Acceptor for a validation against w. rand supplies
// the random draws of any accept rule that asks for them (§7.6).
//
// The accept executions are recorded as callees of execution 0, which
// stands for the NL execution whose moves they check: the evaluator's tree
// numbers its executions from the root, and the NL execution is the root
// here, though it is not a rule and is logged by the orchestrator, not by
// this tree.
func NewAcceptor(w *world.World, rand func() float64) *Acceptor {
	t := &tree{req: Request{World: w, Rand: rand}, rules: map[string]*Rule{}, acceptSegs: map[int][]Segment{}}
	t.execs = []Execution{{Parent: -1}}
	return &Acceptor{t: t}
}

// Func is the contract.AcceptFunc to put in the validator's Input.
func (a *Acceptor) Func() contract.AcceptFunc { return a.t.acceptFunc(0) }

// Admits asks dest's accept method whether obj may move into it, for a move
// the engine makes on its own, such as the trip home of a disconnected
// player (§4.3, "Refusing a move"; nl-moo issue 86), so that caller and by
// are both #-1 and any message accept sends is dropped. It is false when
// accept refuses the move or fails: a move that cannot be checked must not
// happen. The run is recorded for Executions and, when it failed, Failure.
func (a *Acceptor) Admits(state *world.World, obj, dest world.ObjID) bool {
	ref, err := a.t.acceptFunc(0)(state, obj, dest, world.Nothing, world.Nothing)
	return ref == nil && err == nil
}

// Segments returns the messages of the accept methods that allowed a move,
// in order, to deliver after the NL execution's own effects and messages,
// as the evaluator delivers them after the run that made the move.
func (a *Acceptor) Segments() []Segment { return a.t.acceptSegs[0] }

// Executions returns the accept executions, in call order, for the log.
// Each has Parent 0, meaning the NL execution, or the index of another
// entry plus one when an accept method's own run made calls; entry i of
// the result is execution i+1 of the tree. rest is the verdict of every
// execution that has none of its own yet: "committed" when the document
// committed, "cancelled" otherwise.
func (a *Acceptor) Executions(rest string) []Execution {
	out := make([]Execution, 0, len(a.t.execs)-1)
	for _, x := range a.t.execs[1:] {
		if x.Verdict == "" {
			x.Verdict = rest
		}
		if rest != VerdictCommitted && x.Verdict != VerdictRefused {
			x.Effects = nil
		}
		out = append(out, x)
	}
	return out
}

// Failure is the failure of an accept method, when one failed (rather than
// refused): the validator then rejects the document, and the diagnostic
// goes to the owner of the accept method's object, which is what failed,
// not to the NL method's owner. nil when no accept method failed.
func (a *Acceptor) Failure() *Failure {
	if a.t.failure == nil {
		return nil
	}
	f := *a.t.failure
	if f.Exec > 0 {
		f.Exec-- // the index into Executions' result
	} else {
		f.Exec = -1
	}
	return &f
}

// TextProperties returns x's name and text properties as a snapshot shows
// them (§7.7, item 4): "name", "proper", "plural" and "article" (a string,
// or null for the default), and "pronouns", a map of the forms subj, obj,
// poss, possp and refl plus plural_verbs, which is the derived set (they
// for players and plural things, it otherwise) when the object has none of
// its own. The properties are read with who's read rights. A text property
// that who may not read, or that holds a value of the wrong type, is an
// error, as it is for a rule's templates.
func TextProperties(w *world.World, who world.PlayerID, x world.ObjID) (map[string]any, error) {
	e := &env{w: w, who: who, m: &meter{},
		b: &binding{this: x, caller: x, dobj: world.Nothing, iobj: world.Nothing, args: map[string]any{}}}
	t, err := e.textProps(x)
	if err != nil {
		return nil, err
	}
	p, err := e.pronounsOf(x)
	if err != nil {
		return nil, err
	}
	var article any
	if t.article != nil {
		article = *t.article
	}
	return map[string]any{
		"name": t.name, "proper": t.proper, "plural": t.plural, "article": article,
		"pronouns": map[string]any{
			"subj": p.subj, "obj": p.obj, "poss": p.poss, "possp": p.possp, "refl": p.refl,
			"plural_verbs": p.pluralVerbs,
		},
	}, nil
}

// RenderThe renders an object as "{the(x)}" does in a template, such as
// "the brass lamp" or "Fran", read with the rights of the object's owner
// (or the player's own, for a player). It gives the object's bare name if
// the template cannot be rendered, and "" for an object that is not live.
func RenderThe(w *world.World, x world.ObjID) string {
	o, ok := w.Object(x)
	if !ok {
		return ""
	}
	// The template is rendered mid-sentence, after a placeholder word, so
	// that the renderer does not capitalize "the" as a sentence's start.
	if s, ok := strings.CutPrefix(RenderNotice(w, "X {the(this)}", x, world.Nothing), "X "); ok && strings.TrimSpace(s) != "" {
		return s
	}
	return o.Name
}
