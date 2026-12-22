// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package world

import (
	"slices"
	"testing"
	"time"
)

// Tests for what M3 adds to this package: the M1 rework items R1 (a body and
// a rule make an NL method with a fallback) and R2 (aliases, versions and
// case-insensitive names), players' accounts, and the transaction a commit
// writes.

// rule is a stand-in MechanicalRule; M5 defines the real format.
var rule = JSONValue(`{"cases": []}`)

// TestMethodKinds covers R1: Kind and HasFallback for every shape of
// method (§4.3).
func TestMethodKinds(t *testing.T) {
	cases := []struct {
		m        Method
		kind     MethodKind
		fallback bool
	}{
		{Method{Name: "a", Rule: rule}, Mechanical, false},
		{Method{Name: "b", Body: "Glow."}, NaturalLanguage, false},
		{Method{Name: "c", Body: "Glow.", Rule: rule}, NaturalLanguage, true},
		{Method{Name: "d", Body: "Glow.", Rule: JSONValue(`null`)}, NaturalLanguage, false},
	}
	for _, c := range cases {
		kind, err := c.m.Kind()
		if err != nil || kind != c.kind || c.m.HasFallback() != c.fallback {
			t.Errorf("%s: kind %v, %v, fallback %v", c.m.Name, kind, err, c.m.HasFallback())
		}
	}
	if _, err := (&Method{Name: "e"}).Kind(); err == nil {
		t.Error("a method with neither a body nor a rule has a kind")
	}
}

// TestMethodNames covers the shape of names and aliases (§4.3, "Names and
// signatures").
func TestMethodNames(t *testing.T) {
	good := []string{"take", "pick up", "l*ook", "look*", "on_enter", "@describe", "rub"}
	bad := []string{"", " take", "take ", "pick  up", "pick\tup", "*look", "l*o*ok", "pick u*p", "line\nbreak", "\xff"}
	for _, s := range good {
		if err := checkMethodName(s); err != nil {
			t.Errorf("%q refused: %v", s, err)
		}
	}
	for _, s := range bad {
		if err := checkMethodName(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
	if MethodKey("L*ook") != "look" || MethodKey("Pick Up") != "pick up" {
		t.Error("MethodKey does not fold case or drop the mark")
	}
}

// TestNameOverlap covers the clash test: two names clash exactly when some
// typed word could match both.
func TestNameOverlap(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"take", "take", true},
		{"take", "TAKE", true},
		{"take", "took", false},
		{"l*ook", "look", true},
		{"l*ook", "lo", true},    // "lo" reaches both
		{"l*ook", "l", true},     // "l" too
		{"l*ook", "loop", false}, // "loop" is not a prefix of "look"
		{"lo*ok", "l", false},    // "l" is too short for "lo*ok"
		{"lo*ok", "lo*iter", true},
		{"lo*ok", "loi*ter", false}, // a common word needs "lo" and "loi"
		{"pick up", "pick", false},
		{"pick up", "Pick Up", true},
	}
	for _, c := range cases {
		if got := patternOf(c.a).overlaps(patternOf(c.b)); got != c.want {
			t.Errorf("%q vs %q: %v, want %v", c.a, c.b, got, c.want)
		}
		if got := patternOf(c.b).overlaps(patternOf(c.a)); got != c.want {
			t.Errorf("%q vs %q (reversed): %v, want %v", c.b, c.a, got, c.want)
		}
	}
}

// TestMethodNamesOnObjects covers R2 on a World: methods are found without
// regard to case, a replacement keeps its key, and a second method whose
// name or alias clashes with another's is refused, while the same name on a
// descendant is an override.
func TestMethodNamesOnObjects(t *testing.T) {
	f := newFixture(t)
	thing := f.create(t, Nothing, f.owner, "thing", FlagFertile)
	must(t, f.w.SetMethod(thing, Method{Name: "Take", Aliases: []string{"get", "pick up", "g*rab"}, Owner: f.owner, Rule: rule}))

	for _, name := range []string{"take", "TAKE", "t*ake"} {
		m, where, err := f.w.LookupMethod(thing, name)
		if err != nil || where != thing || m.Name != "Take" {
			t.Errorf("lookup %q: %v on %v, %v", name, m.Name, where, err)
		}
	}
	// Aliases are for typed commands, not for code.
	if _, _, err := f.w.LookupMethod(thing, "get"); err == nil {
		t.Error("lookup by an alias succeeded")
	}

	for _, m := range []Method{
		{Name: "get", Owner: f.owner, Body: "b"},                             // another's alias
		{Name: "drop", Aliases: []string{"GRAB"}, Owner: f.owner, Body: "b"}, // alias vs alias
		{Name: "gr", Owner: f.owner, Body: "b"},                              // an abbreviation of g*rab
		{Name: "pick up", Owner: f.owner, Body: "b"},
	} {
		wantErr(t, f.w.SetMethod(thing, m), ErrNameTaken)
	}
	must(t, f.w.SetMethod(thing, Method{Name: "drop", Aliases: []string{"put down"}, Owner: f.owner, Rule: rule}))
	must(t, f.w.SetMethod(thing, Method{Name: "pick", Owner: f.owner, Body: "b"})) // "pick" is not "pick up"

	// Replacing take, even spelt differently, keeps one method.
	must(t, f.w.SetMethod(thing, Method{Name: "TAKE", Aliases: []string{"get"}, Owner: f.owner, Rule: rule}))
	o, _ := f.w.Object(thing)
	if len(o.Methods) != 3 || o.Methods["take"].Name != "TAKE" {
		t.Errorf("methods after replacement: %v", sortedNames(o.Methods))
	}
	// The replacement no longer has pick up, so another method may.
	must(t, f.w.SetMethod(thing, Method{Name: "lift", Aliases: []string{"pick up"}, Owner: f.owner, Rule: rule}))

	// A descendant's method of the same name overrides; no clash.
	child := f.create(t, thing, f.owner, "child", 0)
	must(t, f.w.SetMethod(child, Method{Name: "take", Owner: f.owner, Body: "Gently."}))
	if m, where, _ := f.w.LookupMethod(child, "TAKE"); where != child || m.Body != "Gently." {
		t.Errorf("override not found: %v", where)
	}
	checkWorld(t, f.w)

	// CheckInvariants catches a clash that bypassed SetMethod.
	o, _ = f.w.Object(child)
	bad := nlMethod("get", f.owner, 0, "b")
	bad.Aliases = []string{"take"}
	o.Methods["get"] = bad
	if err := f.w.CheckInvariants(); err == nil {
		t.Error("CheckInvariants missed a clash")
	}
	delete(o.Methods, "get")
	o.Methods["wrongkey"] = nlMethod("rub", f.owner, 0, "b")
	if err := f.w.CheckInvariants(); err == nil {
		t.Error("CheckInvariants missed a method stored under the wrong key")
	}
}

// TestMethodVersions covers R2's Version and RuleFrom (§5).
func TestMethodVersions(t *testing.T) {
	f := newFixture(t)
	thing := f.create(t, Nothing, f.owner, "thing", 0)
	version := func() int {
		m, _, err := f.w.LookupMethod(thing, "rub")
		must(t, err)
		return m.Version
	}
	must(t, f.w.SetMethod(thing, Method{Name: "rub", Owner: f.owner, Body: "One."}))
	if v := version(); v != 1 {
		t.Errorf("new method version %d", v)
	}
	// An edit of a looked-up copy, which carries version 1, becomes 2.
	m, _, _ := f.w.LookupMethod(thing, "rub")
	m.Body = "Two."
	must(t, f.w.SetMethod(thing, m))
	if v := version(); v != 2 {
		t.Errorf("edited version %d", v)
	}
	// A caller may ask for a later number, as @program will after
	// @rmmethod (§5); an earlier one is ignored.
	must(t, f.w.SetMethod(thing, Method{Name: "rub", Owner: f.owner, Body: "Ten.", Version: 10}))
	must(t, f.w.SetMethod(thing, Method{Name: "rub", Owner: f.owner, Body: "Eleven.", Version: 3}))
	if v := version(); v != 11 {
		t.Errorf("version %d, want 11", v)
	}
	// RuleFrom: a fallback compiled from version 11, which this save
	// becomes 12; never later than the method's own version, never
	// without a rule, never negative.
	must(t, f.w.SetMethod(thing, Method{Name: "rub", Owner: f.owner, Body: "Twelve.", Rule: rule, RuleFrom: 11}))
	wantErr(t, f.w.SetMethod(thing, Method{Name: "rub", Owner: f.owner, Body: "b", Rule: rule, RuleFrom: 99}), ErrBadMethod)
	wantErr(t, f.w.SetMethod(thing, Method{Name: "rub", Owner: f.owner, Body: "b", RuleFrom: 1}), ErrBadMethod)
	wantErr(t, f.w.SetMethod(thing, Method{Name: "rub", Owner: f.owner, Body: "b", Rule: rule, RuleFrom: -1}), ErrBadMethod)
	// An empty contract is stored as {}, and "no rule" as nil.
	m, _, _ = f.w.LookupMethod(thing, "rub")
	if string(m.Contract) != "{}" || m.Version != 12 || m.RuleFrom != 11 {
		t.Errorf("stored %+v", m)
	}
	must(t, f.w.SetMethod(thing, Method{Name: "glow", Owner: f.owner, Body: "b", Rule: JSONValue(` null `)}))
	if m, _, _ := f.w.LookupMethod(thing, "glow"); m.Rule != nil || m.Aliases != nil || m.Reads != nil {
		t.Errorf("glow stored with %q %v %v", m.Rule, m.Aliases, m.Reads)
	}
	checkWorld(t, f.w)
}

// TestAccounts covers the players table in memory: Quota reads it, a
// player without a row has no quota rather than a default, SetAccount checks
// what it stores, and forks keep their own accounts.
func TestAccounts(t *testing.T) {
	f := newFixture(t)
	if _, err := f.w.Quota(f.owner); err == nil {
		t.Error("a player with no account has a quota")
	}
	must(t, f.w.SetAccount(f.owner, Account{PwHash: "h", Quota: 3}))
	if q, err := f.w.Quota(f.owner); err != nil || q != 3 {
		t.Errorf("quota %d, %v", q, err)
	}
	wantErr(t, f.w.SetAccount(f.room, Account{PwHash: "h"}), ErrBadOwner)
	wantErr(t, f.w.SetAccount(f.owner, Account{Quota: 3}), ErrInconsistent)
	wantErr(t, f.w.SetAccount(f.owner, Account{PwHash: "h", Quota: -1}), ErrInconsistent)

	fork := f.w.Fork()
	must(t, fork.SetAccount(f.owner, Account{PwHash: "h", Quota: 9}))
	if q, _ := f.w.Quota(f.owner); q != 3 {
		t.Error("a fork's account change reached the original")
	}
	checkWorld(t, f.w)

	// Load refuses an account for something that is not a player.
	objs, recycled, next := loadable()
	if _, err := LoadWithAccounts(objs, recycled, next, map[PlayerID]Account{1: {PwHash: "h"}}); err == nil {
		t.Error("loaded an account for a room")
	}
	objs, recycled, next = loadable()
	if _, err := LoadWithAccounts(objs, recycled, next, map[PlayerID]Account{4: {PwHash: "h"}}); err != nil {
		t.Errorf("an account for a recycled object (its row is kept, §9.2): %v", err)
	}
}

// TestInitPlayer: InitPlayer puts a player in its start room, makes that its
// home and gives it an account, or, if any step fails, changes nothing.
func TestInitPlayer(t *testing.T) {
	f := newFixture(t)
	proto := f.create(t, Nothing, f.wiz, "generic player", FlagFertile)
	must(t, f.w.DefineProp(proto, "home", prop(f.wiz, PropRead|PropCopy, `null`)))
	p := f.create(t, proto, Nothing, "Newcomer", FlagPlayer)
	must(t, f.w.InitPlayer(p, f.room, Account{PwHash: "h", Quota: 20}))
	o, _ := f.w.Object(p)
	home, where, _ := f.w.LookupProp(p, "home")
	if o.Location != f.room || where != p || string(home.Value) != `"`+f.room.String()+`"` {
		t.Errorf("location %v, home %s on %v", o.Location, home.Value, where)
	}
	if a, ok := f.w.Account(p); !ok || a.Quota != 20 {
		t.Errorf("account %+v", a)
	}
	checkWorld(t, f.w)

	// A start that is not a room: the move fails, and so does all of it.
	thing := f.create(t, Nothing, f.wiz, "box", 0)
	q := f.create(t, proto, Nothing, "Second", FlagPlayer)
	wantErr(t, f.w.InitPlayer(q, thing, Account{PwHash: "h", Quota: 20}), ErrPlayerPlacement)
	// A player with no home property: the move succeeds, then the home
	// fails, and the move is undone.
	r := f.create(t, Nothing, Nothing, "Third", FlagPlayer)
	wantErr(t, f.w.InitPlayer(r, f.room, Account{PwHash: "h", Quota: 20}), ErrNoSuchProperty)
	if o, _ := f.w.Object(r); o.Location != Nothing {
		t.Error("a failed InitPlayer left the player moved")
	}
	if _, ok := f.w.Account(r); ok {
		t.Error("a failed InitPlayer left an account")
	}
	checkWorld(t, f.w)
}

// TestDelta: a fork's Delta lists exactly the objects the fork changed or
// created, the IDs it recycled, and the accounts it changed.
func TestDelta(t *testing.T) {
	f := newFixture(t)
	lamp := f.create(t, Nothing, f.owner, "lamp", 0)
	must(t, f.w.SetAccount(f.owner, Account{PwHash: "h", Quota: 5}))
	must(t, f.w.SetAccount(f.other, Account{PwHash: "h", Quota: 5}))

	all := f.w.Delta(nil)
	if len(all.Objects) != len(f.w.ObjectIDs()) || len(all.Accounts) != 2 || all.NextID != f.w.NextID() {
		t.Errorf("Delta(nil): %d objects, %d accounts, next %v", len(all.Objects), len(all.Accounts), all.NextID)
	}

	next := f.w.Fork()
	must(t, next.Move(lamp, f.room))
	box, err := next.Create(Nothing, f.owner, "box", 0)
	must(t, err)
	must(t, next.SetAccount(f.other, Account{PwHash: "h", Quota: 6}))
	must(t, next.SetAccount(f.owner, Account{PwHash: "h", Quota: 5})) // unchanged value
	tx := next.Delta(f.w)
	var ids []ObjID
	for _, o := range tx.Objects {
		ids = append(ids, o.ID)
	}
	if !slices.Equal(ids, []ObjID{f.room, lamp, box}) {
		t.Errorf("changed objects %v", ids)
	}
	if len(tx.Accounts) != 1 || tx.Accounts[f.other].Quota != 6 {
		t.Errorf("changed accounts %v", tx.Accounts)
	}
	if tx.NextID != box+1 || len(tx.Recycled) != 0 || tx.SavedBy != Nothing || len(tx.Events) != 0 {
		t.Errorf("tx %+v", tx)
	}
	if empty := next.Delta(next); len(empty.Objects) != 0 || len(empty.Accounts) != 0 {
		t.Error("a world's delta against itself is not empty")
	}
}

// TestEventCheck covers what makes an event writable: a kind, a JSON
// payload, and at most one audience (§10, "Event scope").
func TestEventCheck(t *testing.T) {
	ok := Event{Kind: "said", Actor: 2, Room: 14, Recipient: Nothing, Payload: JSONValue(`{}`), Time: time.Now()}
	must(t, ok.Check())
	for name, e := range map[string]Event{
		"no kind":       {Room: Nothing, Recipient: Nothing, Payload: JSONValue(`{}`)},
		"bad payload":   {Kind: "x", Room: Nothing, Recipient: Nothing, Payload: JSONValue(`{`)},
		"two audiences": {Kind: "x", Room: 14, Recipient: 2, Payload: JSONValue(`{}`)},
	} {
		if e.Check() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
