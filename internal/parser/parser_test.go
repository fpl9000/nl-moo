// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package parser

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/fpl9000/nl-moo/internal/bootstrap"
	"github.com/fpl9000/nl-moo/internal/world"
)

// fx is a bootstrap world with the demo objects and two players in the
// first room.
type fx struct {
	w              *world.World
	d              bootstrap.Demo
	fran, michelle world.ObjID
	room           world.ObjID
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newFx(t testing.TB) *fx {
	t.Helper()
	w, err := bootstrap.Build("x", 20)
	must(t, err)
	d, err := bootstrap.AddDemo(w)
	must(t, err)
	f := &fx{w: w, d: d, room: bootstrap.PlayerStart}
	player := func(name string) world.ObjID {
		id, err := w.Create(7, world.Nothing, name, world.FlagPlayer)
		must(t, err)
		must(t, w.InitPlayer(id, f.room, world.Account{PwHash: "x", Quota: 20}))
		return id
	}
	f.fran, f.michelle = player("Fran"), player("Michelle")
	return f
}

// obj makes an object somewhere.
func (f *fx) obj(t testing.TB, parent world.ObjID, name string, aliases []string, flags world.ObjFlags, where world.ObjID) world.ObjID {
	t.Helper()
	id, err := f.w.Create(parent, bootstrap.FirstPlayer, name, flags)
	must(t, err)
	if len(aliases) > 0 {
		must(t, f.w.SetAliases(id, aliases))
	}
	must(t, f.w.Move(id, where))
	return id
}

// method adds a method that does nothing to obj.
func (f *fx) method(t testing.TB, obj world.ObjID, name string, aliases []string, sig string) {
	t.Helper()
	must(t, f.w.SetMethod(obj, world.Method{Name: name, Aliases: aliases, Signature: sig, Owner: bootstrap.FirstPlayer,
		Perms: world.MethodRead, Contract: world.JSONValue(`{}`), Rule: world.JSONValue(`{"v": 1, "cases": [], "else": {"result": "ok"}}`)}))
}

// cmd describes a parsed command compactly: "method on this (definer)
// dobj=#n prep=g iobj=#n" and the args, for comparison.
func cmd(r Result) string {
	switch {
	case r.Ask != nil:
		return "ask: " + r.Prompt
	case r.Reply != "":
		return "reply: " + r.Reply
	case r.Cmd == nil:
		return "nothing"
	}
	c := r.Cmd
	prep := "-"
	if c.Prep != nil {
		prep = *c.Prep
	}
	return fmt.Sprintf("%s on %v via %v dobj=%v prep=%s iobj=%v", c.Method, c.This, c.Definer, c.Dobj, prep, c.Iobj)
}

func TestParse(t *testing.T) {
	f := newFx(t)
	l, c, n := f.d.Lamp, f.d.Chest, f.d.North
	cases := []struct{ line, want string }{
		{"look", "l*ook on #14 via #3 dobj=#-1 prep=- iobj=#-1"},
		{"l", "l*ook on #14 via #3 dobj=#-1 prep=- iobj=#-1"},
		{"LO", "l*ook on #14 via #3 dobj=#-1 prep=- iobj=#-1"},
		{"look lamp", fmt.Sprintf("l*ook on %v via #1 dobj=%v prep=- iobj=#-1", l, l)},
		{"look me", fmt.Sprintf("l*ook on %v via #1 dobj=%v prep=- iobj=#-1", f.fran, f.fran)},
		// "look at" is an alias of #1's look, the longest verb, so the line
		// is not split at the preposition "at".
		{"look at lamp", fmt.Sprintf("l*ook on %v via #1 dobj=%v prep=- iobj=#-1", l, l)},
		{"LOOK AT the lamp", fmt.Sprintf("l*ook on %v via #1 dobj=%v prep=- iobj=#-1", l, l)},
		{"look at sword", "reply: I see no sword here."},
		{"take lamp", fmt.Sprintf("take on %v via #5 dobj=%v prep=- iobj=#-1", l, l)},
		{"take the lamp", fmt.Sprintf("take on %v via #5 dobj=%v prep=- iobj=#-1", l, l)},
		{"get brass", fmt.Sprintf("take on %v via #5 dobj=%v prep=- iobj=#-1", l, l)},
		{"pick up lamp", fmt.Sprintf("take on %v via #5 dobj=%v prep=- iobj=#-1", l, l)},
		{"take chest", fmt.Sprintf("take on %v via #5 dobj=%v prep=- iobj=#-1", c, c)},
		{"put lamp in chest", fmt.Sprintf("put on %v via #6 dobj=%v prep=in iobj=%v", c, l, c)},
		{"put lamp into the chest", fmt.Sprintf("put on %v via #6 dobj=%v prep=in iobj=%v", c, l, c)},
		{"take sword from chest", fmt.Sprintf("remove on %v via #6 dobj=#-1 prep=from iobj=%v", c, c)},
		{"get sword out of chest", fmt.Sprintf("remove on %v via #6 dobj=#-1 prep=from iobj=%v", c, c)},
		{"give lamp to Michelle", fmt.Sprintf("give on %v via #5 dobj=%v prep=to iobj=%v", l, l, f.michelle)},
		{"give lamp at michelle", fmt.Sprintf("give on %v via #5 dobj=%v prep=to iobj=%v", l, l, f.michelle)},
		{"say hello to everyone", fmt.Sprintf("say on %v via #7 dobj=#-1 prep=to iobj=#-1", f.fran)},
		{`"hi there`, fmt.Sprintf("say on %v via #7 dobj=#-1 prep=- iobj=#-1", f.fran)},
		{":grins", fmt.Sprintf("emote on %v via #7 dobj=#-1 prep=- iobj=#-1", f.fran)},
		// Exits, step 2: the whole line names an exit.
		{"north", fmt.Sprintf("go on %v via #4 dobj=%v prep=- iobj=#-1", n, n)},
		{"N", fmt.Sprintf("go on %v via #4 dobj=%v prep=- iobj=#-1", n, n)},
		{"go north", fmt.Sprintf("go on %v via #4 dobj=%v prep=- iobj=#-1", n, n)},
		{"south", "reply: I don't understand that."}, // the south exit is in the garden
		// Hooks are never candidates.
		{"accept", "reply: I don't understand that."},
		// Misses (step 6).
		{"take sword", "reply: I see no sword here."},
		{"take the sword", "reply: I see no sword here."},
		{"frobnicate", "reply: I don't understand that."},
		{"take lamp chest", "reply: I don't understand that."}, // "lamp" is a word of something here
		{"open", "reply: I don't understand that."},            // open needs an object
		{"", "nothing"},
	}
	for _, tc := range cases {
		if got := cmd(Parse(f.w, f.fran, tc.line)); got != tc.want {
			t.Errorf("%q:\n got  %s\n want %s", tc.line, got, tc.want)
		}
	}
}

func TestArgs(t *testing.T) {
	f := newFx(t)
	r := Parse(f.w, f.fran, "give  the brass lamp  to   Michelle ")
	if r.Cmd == nil {
		t.Fatalf("%s", cmd(r))
	}
	b, _ := json.Marshal(r.Cmd.Args)
	want := `{"argstr":"the brass lamp  to   Michelle","dobjstr":"the brass lamp","iobjstr":"Michelle","prepstr":"to","to":"Michelle","verb":"give"}`
	if string(b) != want {
		t.Errorf("args\n got  %s\n want %s", b, want)
	}
	// Multi-word prepositions: the longest one that starts at a word.
	shelf := f.obj(t, 5, "shelf", nil, 0, f.room)
	f.method(t, shelf, "stack", nil, "any on this")
	r = Parse(f.w, f.fran, "stack lamp on top of shelf")
	if r.Cmd == nil || r.Cmd.Args["prepstr"] != "on top of" || *r.Cmd.Prep != "on" || r.Cmd.Args["on"] != "shelf" {
		t.Errorf("on top of: %s %v", cmd(r), r.Cmd)
	}
	// An exit's args are those of "go" and the line.
	r = Parse(f.w, f.fran, "n")
	if r.Cmd == nil || r.Cmd.Args["verb"] != "go" || r.Cmd.Args["dobjstr"] != "n" || r.Cmd.Args["argstr"] != "n" {
		t.Errorf("exit args: %v", r.Cmd)
	}
}

func TestMethodNamedLikeAnExitWins(t *testing.T) {
	f := newFx(t)
	// A method named north on the room wins over the exit (§9.1, step 2).
	f.method(t, f.room, "north", nil, "none none none")
	if got := cmd(Parse(f.w, f.fran, "north")); got != "north on #14 via #14 dobj=#-1 prep=- iobj=#-1" {
		t.Errorf("north: %s", got)
	}
	// "n" is still the exit's alias, and no method answers to it.
	if got := cmd(Parse(f.w, f.fran, "n")); !strings.HasPrefix(got, "go on ") {
		t.Errorf("n: %s", got)
	}
}

func TestTwoExitsAsk(t *testing.T) {
	f := newFx(t)
	second := f.obj(t, 4, "north", []string{"crack"}, world.FlagExit, f.room)
	r := Parse(f.w, f.fran, "north")
	want := fmt.Sprintf("ask: Which north do you mean, the north (%v) or the north (%v)?", f.d.North, second)
	if got := cmd(r); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	a, ok := Answer(f.w, f.fran, r.Ask, "crack")
	if !ok || cmd(a) != fmt.Sprintf("go on %v via #4 dobj=%v prep=- iobj=#-1", second, second) {
		t.Errorf("answer crack: %v %s", ok, cmd(a))
	}
	a, ok = Answer(f.w, f.fran, r.Ask, f.d.North.String())
	if !ok || a.Cmd == nil || a.Cmd.This != f.d.North {
		t.Errorf("answer by number: %v %s", ok, cmd(a))
	}
	if _, ok := Answer(f.w, f.fran, r.Ask, "look"); ok {
		t.Error("an answer naming neither exit was taken as an answer")
	}
}

func TestAmbiguousObjects(t *testing.T) {
	f := newFx(t)
	pine := f.obj(t, 6, "pine chest", []string{"chest"}, 0, f.room)
	r := Parse(f.w, f.fran, "open the chest")
	want := "ask: Which chest do you mean, the oak chest or the pine chest?"
	if got := cmd(r); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	a, ok := Answer(f.w, f.fran, r.Ask, "pine")
	if !ok || cmd(a) != fmt.Sprintf("open on %v via #6 dobj=%v prep=- iobj=#-1", pine, pine) {
		t.Errorf("answer pine: %v %s", ok, cmd(a))
	}
	// The answer is matched again when it comes: a chest taken away
	// meanwhile is no longer a choice.
	must(t, f.w.Move(pine, f.michelle))
	must(t, f.w.Move(f.michelle, f.d.Garden))
	if _, ok := Answer(f.w, f.fran, r.Ask, "pine"); ok {
		t.Error("a chest that left was still a choice")
	}
	must(t, f.w.Move(f.michelle, f.room))
	must(t, f.w.Move(pine, f.room))

	// Both phrases ambiguous: two prompts in turn.
	f.obj(t, 5, "brass key", nil, 0, f.room)
	r = Parse(f.w, f.fran, "put brass in chest")
	if r.Ask == nil || r.Ask.Slot != SlotDobj {
		t.Fatalf("first prompt: %s", cmd(r))
	}
	a, ok = Answer(f.w, f.fran, r.Ask, "lamp")
	if !ok || a.Ask == nil || a.Ask.Slot != SlotIobj {
		t.Fatalf("second prompt: %v %s", ok, cmd(a))
	}
	a, ok = Answer(f.w, f.fran, a.Ask, "oak")
	if !ok || cmd(a) != fmt.Sprintf("put on %v via #6 dobj=%v prep=in iobj=%v", f.d.Chest, f.d.Lamp, f.d.Chest) {
		t.Errorf("after both answers: %v %s", ok, cmd(a))
	}

	// A method on the player that takes any phrase runs without asking:
	// "say chest" says it.
	if got := cmd(Parse(f.w, f.fran, "say the chest is open")); !strings.HasPrefix(got, "say on ") {
		t.Errorf("say with an ambiguous phrase: %s", got)
	}
}

func TestDefinerIsTheMethodChosen(t *testing.T) {
	f := newFx(t)
	// The chest overrides take with a signature that does not fit "take
	// chest"; the parser goes on up the chain to #5's take, and says so.
	f.method(t, f.d.Chest, "take", nil, "this with any")
	r := Parse(f.w, f.fran, "take chest")
	if got := cmd(r); got != fmt.Sprintf("take on %v via #5 dobj=%v prep=- iobj=#-1", f.d.Chest, f.d.Chest) {
		t.Errorf("got %s", got)
	}
}

func TestFarObjects(t *testing.T) {
	f := newFx(t)
	// An object number out of reach matches only for a method acting as
	// the typing player, and no method is looked for on it (§9.1, step 4).
	far := f.obj(t, 5, "statue", nil, 0, f.d.Garden)
	if got := cmd(Parse(f.w, f.fran, "take "+far.String())); got != "reply: I don't understand that." {
		t.Errorf("take a far object: %s", got)
	}
	// A RunsAs: player method on the player gets the far object.
	must(t, f.w.SetMethod(f.fran, world.Method{Name: "poke", Signature: "any none none", Owner: bootstrap.FirstPlayer,
		Contract: world.JSONValue(`{"runs_as": "player"}`), Rule: world.JSONValue(`{"v": 1, "cases": [], "else": {"result": "ok"}}`)}))
	if got := cmd(Parse(f.w, f.fran, "poke "+far.String())); got != fmt.Sprintf("poke on %v via %v dobj=%v prep=- iobj=#-1", f.fran, f.fran, far) {
		t.Errorf("poke as the player: %s", got)
	}
	if got := cmd(Parse(f.w, f.fran, "poke $thing")); got != fmt.Sprintf("poke on %v via %v dobj=#5 prep=- iobj=#-1", f.fran, f.fran) {
		t.Errorf("poke $thing: %s", got)
	}
	// Any other method sees no object there.
	f.method(t, f.fran, "prod", nil, "any none none")
	if got := cmd(Parse(f.w, f.fran, "prod "+far.String())); got != fmt.Sprintf("prod on %v via %v dobj=#-1 prep=- iobj=#-1", f.fran, f.fran) {
		t.Errorf("prod: %s", got)
	}
}

func TestSignatures(t *testing.T) {
	cases := []struct{ in, want, err string }{
		{"this none none", "this none none", ""},
		{"any at this", "any to this", ""},
		{"ANY In Front Of any", "any in_front_of any", ""},
		{"this in_front_of any", "this in_front_of any", ""},
		{"any out of this", "any from this", ""},
		{"none any none", "none any none", ""},
		{"this none", "", "needs"},
		{"this beyond any", "", "not a preposition"},
		{"that none none", "", "not an object spec"},
	}
	for _, c := range cases {
		s, err := ParseSignature(c.in)
		switch {
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
			t.Errorf("%q: err %v, want one containing %q", c.in, err, c.err)
		case c.err == "" && (err != nil || s.String() != c.want):
			t.Errorf("%q = %q, %v; want %q", c.in, s, err, c.want)
		}
	}
	if !IsHook("system:on_enter") || IsHook("this none none") {
		t.Error("IsHook")
	}
}
