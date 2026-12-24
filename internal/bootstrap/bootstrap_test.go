// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package bootstrap

import (
	"errors"
	"sort"
	"strings"
	"testing"

	"github.com/fpl9000/nl-moo/internal/world"
)

// build returns the bootstrap world with a stand-in password hash.
func build(t *testing.T) *world.World {
	t.Helper()
	w, err := Build("$argon2id$stand-in", 20)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// TestHierarchy checks the objects of §12.1 against the design's tree: each
// object's parent, owner, name, flags and location.
// shippedMethods are the methods each bootstrap object defines since M5,
// by key, in order (§12.1; plan M5).
var shippedMethods = map[world.ObjID]string{
	1: "accept examine look",
	3: "accept look",
	4: "go",
	5: "drop give take",
	6: "accept close examine lock open put remove unlock",
	7: "@create @describe @pronouns @set accept emote inventory say whisper",
}

func TestHierarchy(t *testing.T) {
	w := build(t)
	const (
		fertileFrozen = world.FlagFertile | world.FlagFrozen
	)
	want := []struct {
		id       world.ObjID
		parent   world.ObjID
		name     string
		flags    world.ObjFlags
		location world.ObjID
	}{
		{0, 1, "system object", 0, world.Nothing},
		{1, world.Nothing, "root object", fertileFrozen, world.Nothing},
		{2, 7, "Wizard", world.FlagPlayer | world.FlagWizard, 14},
		{3, 1, "generic room", world.FlagRoom | fertileFrozen, world.Nothing},
		{4, 1, "generic exit", world.FlagExit | fertileFrozen, world.Nothing},
		{5, 1, "generic thing", fertileFrozen, world.Nothing},
		{6, 5, "generic container", fertileFrozen, world.Nothing},
		{7, 1, "generic player", fertileFrozen, world.Nothing},
		{8, 5, "generic NPC", fertileFrozen, world.Nothing},
		{9, 5, "Programmer", world.FlagFrozen, world.Nothing},
		{10, 5, "Librarian", world.FlagFrozen, world.Nothing},
		{11, 5, "Cartographer", world.FlagFrozen, world.Nothing},
		{12, 5, "Curator", world.FlagFrozen, world.Nothing},
		{13, 5, "Guide", world.FlagFrozen, world.Nothing},
		{14, 3, "first room", world.FlagRoom, world.Nothing},
	}
	if got := len(w.ObjectIDs()); got != len(want) {
		t.Fatalf("%d objects, want %d", got, len(want))
	}
	for _, c := range want {
		o, ok := w.Object(c.id)
		if !ok {
			t.Errorf("%v missing", c.id)
			continue
		}
		if o.Parent != c.parent || o.Name != c.name || o.Flags != c.flags || o.Location != c.location || o.Owner != FirstPlayer {
			t.Errorf("%v = parent %v name %q flags %v location %v owner %v; want parent %v name %q flags %v location %v owner #2",
				c.id, o.Parent, o.Name, o.Flags, o.Location, o.Owner, c.parent, c.name, c.flags, c.location)
		}
		var names []string
		for k := range o.Methods {
			names = append(names, k)
		}
		sort.Strings(names)
		if got, want := strings.Join(names, " "), shippedMethods[c.id]; got != want {
			t.Errorf("%v has the methods [%s], want [%s]", c.id, got, want)
		}
	}
	if w.NextID() != LastObject+1 {
		t.Errorf("next object is %v, want #15", w.NextID())
	}
	if p, _ := w.Object(PlayerStart); len(p.Contents) != 1 || p.Contents[0] != FirstPlayer {
		t.Errorf("#14 holds %v, want [#2]", p.Contents)
	}
}

// TestSystemNames: every $name of §12.1 resolves to the object the design
// gives it, and a name #0 lacks, or one that holds no reference, is an error.
func TestSystemNames(t *testing.T) {
	w := build(t)
	want := map[string]world.ObjID{
		"root": 1, "room": 3, "exit": 4, "thing": 5, "container": 6, "player": 7, "npc": 8,
		"programmer": 9, "librarian": 10, "cartographer": 11, "curator": 12, "guide": 13,
		"player_start": 14, "nothing": world.Nothing,
	}
	for name, id := range want {
		got, err := SystemName(w, name)
		if err != nil || got != id {
			t.Errorf("$%s = %v, %v; want %v", name, got, err, id)
		}
	}
	if _, err := SystemName(w, "wizard"); !errors.Is(err, world.ErrNoSuchProperty) {
		t.Errorf("$wizard: %v", err)
	}
	if _, err := SystemName(w, "description"); err == nil {
		t.Error("$description resolved, but #0.description (inherited from #1) is not a reference")
	}
	// Only wizards may write #0's properties (R5), whatever their bits.
	if err := w.CheckWriteProp(FirstPlayer, world.SystemObject, "room"); err != nil {
		t.Errorf("the wizard may not write #0.room: %v", err)
	}
}

// TestProperties checks each property the plan's M3 section lists: where it
// is defined, its value, owner, bits and type, and that the text properties
// carry the c bit, without which a builder could not write the description
// of their own object (the note M2 left for M3 in docs/decisions.md).
func TestProperties(t *testing.T) {
	w := build(t)
	rc := world.PropRead | world.PropCopy
	want := []struct {
		on    world.ObjID
		name  string
		value string
		perms world.PropPerms
		typ   string
	}{
		{1, "description", `""`, rc, world.KindString},
		{1, "proper", `false`, rc, world.KindBoolean},
		{1, "plural", `false`, rc, world.KindBoolean},
		// #4 sets its own article to "" (exits are named without one in
		// lists), and that first value other than null fixed the type.
		{1, "article", `null`, rc, world.KindString},
		{1, "pronouns", `null`, rc, ""},
		{1, "fizzle_msg", `"Nothing seems to happen."`, rc, world.KindString},
		{4, "destination", `null`, rc, ""},
		{4, "oleave_msg", `"leaves"`, rc, world.KindString},
		{4, "oarrive_msg", `"arrives"`, rc, world.KindString},
		{5, "takeable", `true`, rc, world.KindBoolean},
		{6, "open", `false`, rc, world.KindBoolean},
		{6, "locked", `false`, rc, world.KindBoolean},
		{6, "key", `null`, rc, ""},
		// home was defined with null, and #2's home, the first value
		// other than null, fixed its type (B33).
		{7, "home", `null`, rc, world.KindString},
		{0, "player_start", `"#14"`, world.PropRead, world.KindString},
	}
	for _, c := range want {
		p, def, err := w.LookupProp(c.on, c.name)
		if err != nil || def != c.on {
			t.Errorf("%v.%s: defined on %v, %v", c.on, c.name, def, err)
			continue
		}
		typ, _ := w.PropType(c.on, c.name)
		if string(p.Value) != c.value || p.Perms != c.perms || p.Owner != FirstPlayer || typ != c.typ {
			t.Errorf("%v.%s = %s %v owner %v type %q; want %s %v owner #2 type %q",
				c.on, c.name, p.Value, p.Perms, p.Owner, typ, c.value, c.perms, c.typ)
		}
	}
	// #7's proper is an own value over #1's, so every player inherits true
	// while things inherit false (§4.5, "Text properties").
	if p, def, _ := w.LookupProp(7, "proper"); def != 7 || string(p.Value) != "true" {
		t.Errorf("#7.proper = %s on %v", p.Value, def)
	}
	if p, def, _ := w.LookupProp(5, "proper"); def != 1 || string(p.Value) != "false" {
		t.Errorf("#5.proper = %s on %v", p.Value, def)
	}
	// #2's home is its own value, $player_start.
	if p, def, _ := w.LookupProp(2, "home"); def != 2 || string(p.Value) != `"#14"` {
		t.Errorf("#2.home = %s on %v", p.Value, def)
	}
	// R4: every built-in property but the fields and quota is defined.
	for _, name := range world.BuiltinPropNames() {
		if world.IsReservedName(name) {
			continue
		}
		if _, _, err := w.LookupProp(2, name); err != nil {
			t.Errorf("built-in %s: %v", name, err)
		}
	}
}

// TestBuilderOwnsCopies follows the M2 note to its point: a player's new
// object gets its own copies of the c-bit text properties, owned by the
// player, so the player may write its description.
func TestBuilderOwnsCopies(t *testing.T) {
	w := build(t)
	fran, err := w.Create(7, world.Nothing, "Fran", world.FlagPlayer)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.InitPlayer(fran, PlayerStart, world.Account{PwHash: "x", Quota: 20}); err != nil {
		t.Fatal(err)
	}
	lamp, err := w.Create(5, fran, "lamp", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"description", "proper", "plural", "article", "pronouns", "fizzle_msg", "takeable"} {
		if err := w.CheckWriteProp(fran, lamp, name); err != nil {
			t.Errorf("Fran may not write her lamp's %s: %v", name, err)
		}
	}
	if q, err := w.Quota(fran); err != nil || q != 20 {
		t.Errorf("quota %d, %v", q, err)
	}
	if err := w.CheckInvariants(); err != nil {
		t.Fatal(err)
	}
}

// TestAccount: #2 has an account with the hash and quota given, and no other
// object has one.
func TestAccount(t *testing.T) {
	w := build(t)
	a, ok := w.Account(FirstPlayer)
	if !ok || a.PwHash != "$argon2id$stand-in" || a.Quota != 20 || a.LastSeen != "" {
		t.Errorf("account = %+v, %v", a, ok)
	}
	if ids := w.AccountIDs(); len(ids) != 1 {
		t.Errorf("accounts for %v", ids)
	}
	if _, err := Build("", 20); err == nil {
		t.Error("Build accepted an empty password hash")
	}
}

// TestBadDescriptions: the loader refuses a description that is malformed or
// that would break the rules it is built under.
func TestBadDescriptions(t *testing.T) {
	good := string(description)
	cases := map[string]string{
		"unknown field":    strings.Replace(good, `"first_player"`, `"first_playr"`, 1),
		"gap in numbering": strings.Replace(good, `{"id": "#14"`, `{"id": "#15"`, 1),
		"unknown flag":     strings.Replace(good, `"flags": ["room"]}`, `"flags": ["haunted"]}`, 1),
		"bad perms":        strings.Replace(good, `"value": "#1",  "perms": "r"`, `"value": "#1",  "perms": "rx"`, 1),
		// A second definition of a name lower on a chain (§4.2).
		"redefinition":  strings.Replace(good, `{"on": "#7", "name": "home"`, `{"on": "#7", "name": "plural"`, 1),
		"trailing data": good + "{}",
	}
	for name, text := range cases {
		if text == good {
			t.Fatalf("%s: the replacement did not apply", name)
		}
		f, err := parse([]byte(text))
		if err == nil {
			_, err = f.build("x", 20)
		}
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
