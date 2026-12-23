// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package session

// This file holds @program/raw, the interim, wizard-only command that
// installs a method's columns directly (plan C1; design §4.5 and §11.3,
// "save_method"), so that methods can be written and tested before the
// Programmer agent of §11.1 exists (M14). It stays afterwards as a power
// user's tool, in the spirit of LambdaMOO's line editor.
//
// The method is typed after the command as one JSON object, over as many
// lines as it takes, ending with a line holding only a period, as
// LambdaMOO's @program read a verb's lines. The object's keys are the
// columns a save_method carries (§11.3): aliases, signature, perms, body,
// rule, rule_from, contract, care, reads and budget. The name comes from
// the command, and the engine sets the owner (the wizard for a new method,
// the existing owner otherwise) and the version.
//
// It runs the save-time checks every save runs (§4.5, M5's mech.CheckMethod
// with M2's contract checks), plus those that only a method saved from
// outside the bootstrap can fail: no name or alias that a built-in would
// always take first, Creates only at high care for an NL method (§7.3),
// and the read selectors of an NL method (§7.8).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fpl9000/nl-moo/internal/contract"
	"github.com/fpl9000/nl-moo/internal/engine"
	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/world"
)

// reservedBuiltins are names a method may not take although no built-in
// answers to them yet, because the design's table of built-ins (§9.3)
// promises them to later milestones: a method named one of them now would
// stop answering when its built-in arrives.
var reservedBuiltins = []string{"@program", "@dryrun", "@budget", "@usage"}

// builtinName reports whether a typed line beginning with name would reach
// a built-in rather than a method: whether its first word, without regard
// to case or abbreviation mark, is a built-in's name, since built-ins are
// matched on the first word of a line before any method (§9.1).
func builtinName(name string) bool {
	first, _, _ := strings.Cut(world.MethodKey(name), " ")
	if _, ok := builtins[first]; ok {
		return true
	}
	for _, r := range reservedBuiltins {
		if first == r {
			return true
		}
	}
	return false
}

// rawMethod is the JSON object @program/raw reads. A key left out keeps the
// method's current value, or for a new method takes the default of §5 and
// §4.4. Pointers tell a key left out from one given its zero value.
type rawMethod struct {
	Aliases   *[]string        `json:"aliases"`
	Signature *string          `json:"signature"`
	Perms     *string          `json:"perms"`
	Body      *string          `json:"body"`
	Rule      *json.RawMessage `json:"rule"`
	RuleFrom  *int             `json:"rule_from"`
	Contract  *json.RawMessage `json:"contract"`
	Care      *string          `json:"care"`
	Reads     *[]string        `json:"reads"`
	Budget    *int             `json:"budget"`
}

// collector gathers the lines that follow a command such as @program/raw,
// up to a line holding only a period. While one is set, every line the
// player types goes to it, built-ins included, except "@abort".
type collector struct {
	lines []string
	done  func(text string)
}

// collect handles a line while a collector is set. It reports whether it
// took the line.
func (s *Session) collect(line string) bool {
	c := s.collecting
	if c == nil {
		return false
	}
	switch strings.TrimSpace(line) {
	case ".":
		s.collecting = nil
		c.done(strings.Join(c.lines, "\n"))
	case "@abort":
		s.collecting = nil
		s.tell("Aborted. Nothing was saved.")
	default:
		c.lines = append(c.lines, line)
	}
	return true
}

const programRawUsage = "Usage: @program/raw <object>.<method>, then the method as one JSON object, then a line holding only a period."

// programRaw is "@program/raw OBJECT.METHOD" (plan C1).
func (s *Session) programRaw(args string) bool {
	if !s.isWizardNow() {
		s.tell(notWizard)
		return false
	}
	objArg, name, ok := splitDotted(args)
	if !ok {
		s.tell(programRawUsage)
		return false
	}
	s.tell(fmt.Sprintf("Type the columns of %s as one JSON object, then a line holding only a period. @abort abandons it.", name))
	s.collecting = &collector{done: func(text string) { s.saveRaw(objArg, name, text) }}
	return false
}

// saveRaw saves the method typed after @program/raw.
func (s *Session) saveRaw(objArg, name, text string) {
	var raw rawMethod
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		s.tell(fmt.Sprintf("That is not a method's JSON: %v. Nothing was saved.", err))
		return
	}
	if dec.More() {
		s.tell("There is more than one JSON value there. Nothing was saved.")
		return
	}
	s.build("saving a method", func(w *world.World, me world.ObjID) (string, engine.Change, error) {
		if !w.IsWizard(me) {
			return refuse(notWizard)
		}
		obj, why := matchArg(w, me, objArg)
		if why != "" {
			return refuse(why)
		}
		m, warnings, why := buildRaw(w, me, obj, name, &raw)
		if why != "" {
			return refuse("Not saved: " + why)
		}
		if err := w.CheckProgramMethod(me, obj, m.Name); err != nil {
			return refuse(fmt.Sprintf("Not saved: you may not program %s on %s.", m.Name, theName(w, obj)))
		}
		if err := w.SetMethod(obj, m); err != nil {
			return refuse(fmt.Sprintf("Not saved: %v.", err))
		}
		saved, _ := w.MethodByName(obj, m.Name)
		lines := []string{fmt.Sprintf("Saved %s on %s, version %d.", saved.Name, named(w, obj), saved.Version)}
		if raw.Perms != nil && saved.Perms != m.Perms {
			lines = append(lines, fmt.Sprintf("A new method starts with its r bit set, so its bits are %s; @perms changes them.",
				bitsText(saved.Perms.String())))
		}
		for _, warning := range warnings {
			lines = append(lines, "Warning: "+warning)
		}
		ev := event(EventMethodSaved, me, map[string]any{"object": obj.String(), "method": saved.Name,
			"version": saved.Version, "by": me.String()})
		return strings.Join(lines, "\n"), engine.Change{Events: []world.Event{ev}, SavedBy: me}, nil
	})
}

// buildRaw makes the method that raw describes for obj, starting from the
// method obj already defines under name, if any, and runs the save-time
// checks. It returns the method and the warnings, or the reason it may not
// be saved.
func buildRaw(w *world.World, me, obj world.ObjID, name string, raw *rawMethod) (world.Method, []string, string) {
	m, exists := w.MethodByName(obj, name)
	if !exists {
		// A new method: the defaults of §5 and §4.4. Its owner is the
		// wizard saving it; it starts with r set (SetMethod adds it) and
		// with x clear, or with the overridden method's x bit.
		m = world.Method{Name: name, Owner: me, Signature: "none none none", Contract: world.JSONValue("{}")}
		if over, _, err := w.LookupMethod(obj, name); err == nil {
			m.Perms = over.Perms & world.MethodExec
		}
	}
	if raw.Aliases != nil {
		m.Aliases = *raw.Aliases
	}
	if raw.Signature != nil {
		m.Signature = *raw.Signature
	}
	if raw.Perms != nil {
		n, ok := parseBits(*raw.Perms, "rx")
		if !ok && *raw.Perms != "" {
			return m, nil, "perms must be any of r and x, or - or \"\" for none."
		}
		m.Perms = methodBits(n)
	}
	if raw.Body != nil {
		m.Body = *raw.Body
	}
	if raw.Rule != nil {
		m.Rule = world.JSONValue(*raw.Rule)
		m.RuleFrom = 0 // a rule typed here is hand-written unless rule_from says otherwise
		if r := bytes.TrimSpace(m.Rule); bytes.Equal(r, []byte("null")) {
			m.Rule = nil
		}
	}
	if raw.RuleFrom != nil {
		m.RuleFrom = *raw.RuleFrom
	}
	if raw.Contract != nil {
		m.Contract = world.JSONValue(*raw.Contract)
	}
	if raw.Care != nil {
		m.Care = world.CareLevel(*raw.Care)
	}
	if raw.Reads != nil {
		m.Reads = *raw.Reads
	}
	if raw.Budget != nil {
		m.Budget = *raw.Budget
	}

	for _, n := range append([]string{m.Name}, m.Aliases...) {
		if builtinName(n) {
			return m, nil, fmt.Sprintf("%s is the name of a built-in command, which a typed line always reaches first.", n)
		}
	}
	kind, err := m.Kind()
	if err != nil {
		return m, nil, "a method needs a body, a rule, or both."
	}
	if m.Care == "" {
		m.Care = world.CareNormal
	}
	c, err := contract.ParseContract(m.Contract)
	if err != nil {
		return m, nil, fmt.Sprintf("the contract: %v.", err)
	}
	if kind == world.NaturalLanguage {
		// §7.3, check 4: an NL method may create objects only at high care.
		if len(c.Creates) > 0 && m.Care != world.CareHigh {
			return m, nil, "a natural-language method whose contract has creates must have high care (§7.3)."
		}
		ctx := contract.SaveContext{WizardOwned: w.IsWizard(m.Owner),
			Hook: strings.HasPrefix(m.Signature, contract.SystemSignaturePrefix)}
		if err := contract.CheckReads(m.Reads, ctx); err != nil {
			return m, nil, fmt.Sprintf("the reads: %v.", err)
		}
	}
	rep, err := mech.CheckMethod(w, obj, m)
	if err != nil {
		return m, nil, err.Error() + "."
	}
	if kind == world.Mechanical {
		m.Reads = rep.Reads // computed from the rule (§4.5)
	}
	return m, rep.Warnings, ""
}
