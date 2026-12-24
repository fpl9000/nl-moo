// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package world

import (
	"strings"
	"testing"
)

// TestPlayerNameProblem checks the rules for players' names (§9.2,
// "Names"), including that a player's own names do not count against them.
func TestPlayerNameProblem(t *testing.T) {
	f := newFixture(t)
	must(t, f.w.SetAliases(f.other, []string{"Vis"}))
	for _, tc := range []struct {
		p    ObjID
		name string
		want string // a fragment of the problem, or "" for none
	}{
		{Nothing, "Robert", ""},
		{Nothing, "Ro-bert_2", ""},
		{Nothing, "R", "2 to 20"},
		{Nothing, strings.Repeat("a", 21), "2 to 20"},
		{Nothing, "two words", "only letters"},
		{Nothing, "Zoë", "only letters"},
		{Nothing, "2pac", "start with a digit"},
		{Nothing, "ME", "parser uses"},
		{Nothing, "here", "parser uses"},
		{Nothing, "fran", "already a player named fran"},
		{Nothing, "VIS", "already a player named VIS"},
		{f.owner, "FRAN", ""},                // a new capitalization of one's own name
		{f.other, "vis", ""},                 // one's own alias
		{f.owner, "Vis", "already a player"}, // someone else's alias
		{f.owner, "Lobby", ""},               // a room's name is no player's
	} {
		got := f.w.PlayerNameProblem(tc.p, tc.name)
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("PlayerNameProblem(%v, %q) = %q, want one containing %q", tc.p, tc.name, got, tc.want)
		}
	}
}

// TestSetNamePlayerRules checks that SetName and SetAliases apply the name
// rules to players, whoever asks, and not to other objects.
func TestSetNamePlayerRules(t *testing.T) {
	f := newFixture(t)
	wantErr(t, f.w.SetName(f.owner, "Visitor"), ErrBadName)
	wantErr(t, f.w.SetName(f.owner, "me"), ErrBadName)
	wantErr(t, f.w.SetAliases(f.owner, []string{"Fr", "visitor"}), ErrBadName)
	wantErr(t, f.w.SetAliases(f.owner, []string{"x"}), ErrBadName)
	if o, _ := f.w.Object(f.owner); o.Name != "Fran" || len(o.Aliases) != 0 {
		t.Fatalf("a refused change changed the player: %q %q", o.Name, o.Aliases)
	}
	must(t, f.w.SetName(f.owner, "Francis"))
	must(t, f.w.SetAliases(f.owner, []string{"Fran", "Fr"}))
	wantErr(t, f.w.SetName(f.other, "fr"), ErrBadName)
	// Things and rooms may be named anything that is not empty, even a
	// player's name.
	must(t, f.w.SetName(f.room, "Francis"))
	must(t, f.w.SetAliases(f.room, []string{"x", "two words"}))
	checkWorld(t, f.w)
}

// TestCheckWritePlayerName checks that only wizards may change a player's
// name or aliases (§4.4, "Players' names"), though a player owns themselves
// and may write their other properties.
func TestCheckWritePlayerName(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{"name", "aliases"} {
		expect(t, f.w.CheckWriteProp(f.owner, f.owner, name), false)
		expect(t, f.w.CheckWriteProp(f.other, f.owner, name), false)
		expect(t, f.w.CheckWriteProp(f.wiz, f.owner, name), true)
		expect(t, f.w.CheckWriteProp(f.wiz, f.wiz, name), true)
		// The room's owner, the wizard, may rename it as before.
		expect(t, f.w.CheckWriteProp(f.wiz, f.room, name), true)
		expect(t, f.w.CheckWriteProp(f.owner, f.room, name), false)
	}
}
