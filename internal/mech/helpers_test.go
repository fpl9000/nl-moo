// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package mech_test

// The fixture of the black-box tests: the bootstrap world with its shipped
// methods, two players and a few things.
//
//	first room (#14): Wizard (#2), Fran, Michelle, the brass lamp (Fran's),
//	                  the oak chest (Michelle's, closed), the exit north
//	Hall:             the exit south

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/fpl9000/nl-moo/internal/bootstrap"
	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/world"
)

type fx struct {
	w                              *world.World
	wiz, fran, michelle            world.ObjID
	room, hall, lamp, chest, north world.ObjID
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newFx(t testing.TB) *fx {
	t.Helper()
	w, err := bootstrap.Build("$argon2id$stand-in", 20)
	must(t, err)
	f := &fx{w: w, wiz: bootstrap.FirstPlayer, room: bootstrap.PlayerStart}
	player := func(name string) world.ObjID {
		id, err := w.Create(7, world.Nothing, name, world.FlagPlayer)
		must(t, err)
		must(t, w.InitPlayer(id, f.room, world.Account{PwHash: "x", Quota: 20}))
		return id
	}
	f.fran = player("Fran")
	f.michelle = player("Michelle")
	f.hall = f.create(t, 3, f.wiz, "Hall", world.FlagRoom, world.Nothing)
	f.lamp = f.create(t, 5, f.fran, "brass lamp", 0, f.room)
	f.chest = f.create(t, 6, f.michelle, "oak chest", 0, f.room)
	f.north = f.create(t, 4, f.wiz, "north", world.FlagExit, f.room)
	f.set(t, f.north, "destination", fmt.Sprintf("%q", f.hall.String()))
	f.set(t, f.north, "oleave_msg", `"leaves north"`)
	f.set(t, f.north, "oarrive_msg", `"arrives from the south"`)
	return f
}

// create makes an object and puts it somewhere.
func (f *fx) create(t testing.TB, parent world.ObjID, owner world.PlayerID, name string, flags world.ObjFlags, where world.ObjID) world.ObjID {
	t.Helper()
	id, err := f.w.Create(parent, owner, name, flags)
	must(t, err)
	if where != world.Nothing {
		must(t, f.w.Move(id, where))
	}
	return id
}

// set writes a property value, defining it on obj if no ancestor does.
func (f *fx) set(t testing.TB, obj world.ObjID, name, value string) {
	t.Helper()
	if _, _, err := f.w.LookupProp(obj, name); err != nil {
		o, _ := f.w.Object(obj)
		must(t, f.w.DefineProp(obj, name, world.Property{Value: world.JSONValue(value), Owner: o.Owner, Perms: world.PropRead | world.PropCopy}))
		return
	}
	must(t, f.w.SetProp(obj, name, world.JSONValue(value)))
}

// method saves a test method on obj without the save-time checks, as a
// test of the run-time path must (§4.5, "Save-time checks", last
// paragraph).
func (f *fx) method(t testing.TB, obj world.ObjID, owner world.PlayerID, name, sig string, perms world.MethodPerms, contract, rule string) {
	t.Helper()
	must(t, f.w.SetMethod(obj, world.Method{Name: name, Signature: sig, Owner: owner, Perms: perms,
		Contract: world.JSONValue(contract), Rule: world.JSONValue(rule)}))
}

// cmd is a command to invoke.
type cmd struct {
	this       world.ObjID
	verb       string
	dobj, iobj world.ObjID
	prep       string
	args       map[string]string
	notTyped   bool // the command was not typed: RunsAs does not apply
}

// do invokes c for player, and on success makes the result the fixture's
// world, as the engine would commit it.
func (f *fx) do(t testing.TB, player world.ObjID, c cmd) *mech.Result {
	t.Helper()
	req := mech.Request{World: f.w, This: c.this, Method: c.verb, Caller: player,
		Dobj: world.Nothing, Iobj: world.Nothing, Typed: !c.notTyped, Rand: func() float64 { return 0.25 }}
	if c.dobj != 0 {
		req.Dobj = c.dobj
	}
	if c.iobj != 0 {
		req.Iobj = c.iobj
	}
	if c.prep != "" {
		req.Prep = &c.prep
	}
	if len(c.args) > 0 {
		req.Args = map[string]json.RawMessage{}
		for k, v := range c.args {
			b, _ := json.Marshal(v)
			req.Args[k] = b
		}
	}
	res := mech.Invoke(req)
	if res.Status == mech.Done {
		must(t, res.After.CheckInvariants())
		f.w = res.After
	}
	return res
}

// texts renders the messages of a result as "scope: text" lines, with the
// players a message excludes after "less", and a "#n> text" line for each
// personal text.
func texts(res *mech.Result) []string {
	var out []string
	for _, s := range res.Segments {
		for _, m := range s.Messages {
			who := m.ScopeID.String()
			for i, x := range m.ExcludeIDs {
				if i == 0 {
					who += " less"
				}
				who += " " + x.String()
			}
			out = append(out, who+": "+m.Text)
			for _, k := range sortedKeys(m.Personal) {
				out = append(out, k+"> "+m.Personal[k])
			}
		}
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}

// expect checks a result's status and its messages.
func expect(t testing.TB, res *mech.Result, status mech.Status, want ...string) {
	t.Helper()
	if res.Status != status {
		detail := ""
		if res.Failure != nil {
			detail = fmt.Sprintf(" (%s: %s)", res.Failure.Verdict, res.Failure.Detail)
		}
		t.Fatalf("status %v%s, want %v", res.Status, detail, status)
	}
	if want == nil {
		return
	}
	got := texts(res)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("messages:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// expectFail checks that a result failed with a verdict and a detail that
// contains detail.
func expectFail(t testing.TB, res *mech.Result, verdict, detail string) {
	t.Helper()
	if res.Status != mech.Failed || res.Failure == nil {
		t.Fatalf("status %v, want a failure", res.Status)
	}
	if res.Failure.Verdict != verdict || !strings.Contains(res.Failure.Detail, detail) {
		t.Errorf("failure %s: %s\nwant %s containing %q", res.Failure.Verdict, res.Failure.Detail, verdict, detail)
	}
}

func (f *fx) loc(t testing.TB, id world.ObjID) world.ObjID {
	t.Helper()
	o, ok := f.w.Object(id)
	if !ok {
		t.Fatalf("%v is gone", id)
	}
	return o.Location
}

func (f *fx) prop(t testing.TB, id world.ObjID, name string) string {
	t.Helper()
	p, _, err := f.w.LookupProp(id, name)
	must(t, err)
	return string(p.Value)
}

func r(id world.ObjID) string { return id.String() }
