// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package session_test

// Tests of M7's building commands that a transcript cannot express: who
// saved a method version, the events the commands record, executions that
// go stale, and the bits a saved method starts with. The transcripts in
// testdata/sessions/building*.txt cover what players see.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fpl9000/nl-moo/internal/engine"
	"github.com/fpl9000/nl-moo/internal/testkit"
	"github.com/fpl9000/nl-moo/internal/world"
)

// rule makes a mechanical method whose else branch tells the caller text.
func rule(name, sig string, owner world.ObjID, perms world.MethodPerms, text string) world.Method {
	return world.Method{
		Name: name, Signature: sig, Owner: owner, Perms: perms,
		Contract: world.JSONValue(`{"messages": ["caller"]}`),
		Rule: world.JSONValue(`{"v": 1, "cases": [], "else": {"result": "ok", "messages": [{"scope": "caller", "text": ` +
			jsonString(text) + `}]}}`),
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// lastSaved returns the newest committed transaction that holds a new
// version of method name on obj, and the version.
func lastSaved(t *testing.T, srv *testkit.Server, obj world.ObjID, name string) (*world.CommittedTx, int) {
	t.Helper()
	commits := srv.Store.Commits()
	for i := len(commits) - 1; i >= 0; i-- {
		for _, o := range commits[i].Objects {
			if o.ID == obj {
				if m, ok := o.Methods[world.MethodKey(name)]; ok {
					return commits[i], m.Version
				}
			}
		}
	}
	t.Fatalf("no commit saved %v:%s", obj, name)
	return nil, 0
}

// TestMethodVersionsOnPermsAndChown: @perms and @chown on a method each
// save a new version, recorded as saved by the player who typed the
// command (plan M7, "Method versions on @chown and @perms"), and a method
// with its r bit clear still runs.
func TestMethodVersionsOnPermsAndChown(t *testing.T) {
	srv := testkit.StartServer(t, testkit.Options{})
	fran := srv.MakePlayer(t, "Fran", "a", 0)
	ada := srv.MakePlayer(t, "Ada", "b", world.FlagWizard)
	srv.Do(t, func(w *world.World) error {
		return w.SetMethod(fran, rule("wave", "none none none", fran, 0, "You wave."))
	})
	fc := login(t, srv, "Fran", "a", 0)
	ac := login(t, srv, "Ada", "b", 0)
	must(t, fc.Sync())
	fc.Next() // "Ada has connected."

	send(t, fc, "@perms me.wave -")
	expect(t, fc, "wave on Fran now has the bits - (version 2).")
	tx, v := lastSaved(t, srv, fran, "wave")
	if v != 2 || tx.SavedBy != fran {
		t.Errorf("@perms saved version %d by %v, want 2 by %v", v, tx.SavedBy, fran)
	}
	send(t, fc, "wave")
	expect(t, fc, "You wave.")

	send(t, ac, "@chown #"+strings.TrimPrefix(fran.String(), "#")+".wave to Ada")
	expect(t, ac, "wave on Fran now belongs to Ada ("+ada.String()+") (version 3).")
	tx, v = lastSaved(t, srv, fran, "wave")
	if v != 3 || tx.SavedBy != ada {
		t.Errorf("@chown saved version %d by %v, want 3 by %v", v, tx.SavedBy, ada)
	}
}

// TestSavedMethodBits: a method saved with @program/raw starts with the r
// bit set, an override included, and with the x bit of the method it
// overrides (§4.4, "Defaults"); and a method whose r bit is clear can still
// be called by code when its x bit is set.
func TestSavedMethodBits(t *testing.T) {
	srv := testkit.StartServer(t, testkit.Options{})
	srv.MakePlayer(t, "Ada", "b", world.FlagWizard)
	ac := login(t, srv, "Ada", "b", 0)
	thing := world.ObjID(5)
	lamp := srv.Demo.Lamp
	// A prototype method with x set, and a callee with x set and r clear.
	srv.Do(t, func(w *world.World) error {
		o, _ := w.Object(thing)
		if err := w.SetFlags(thing, o.Flags&^world.FlagFrozen); err != nil {
			return err
		}
		// Called from code, caller is the calling object, so hum speaks to
		// the room the caller is in.
		hum := rule("hum", "this none none", 2, world.MethodExec, "Hmm.")
		hum.Contract = world.JSONValue(`{"messages": ["caller.location"]}`)
		hum.Rule = world.JSONValue(strings.Replace(string(hum.Rule), `"scope": "caller"`, `"scope": "caller.location"`, 1))
		if err := w.SetMethod(thing, hum); err != nil {
			return err
		}
		m, _, _ := w.LookupMethod(thing, "hum")
		m.Perms = world.MethodExec // clear r: an edit keeps the bits it is given
		return w.SetMethod(thing, m)
	})
	raw := func(target string, lines ...string) {
		t.Helper()
		must(t, ac.Send("@program/raw "+target))
		for _, l := range lines {
			must(t, ac.Send(l))
		}
		send(t, ac, ".")
	}
	raw(lamp.String()+".hum", `{"signature": "this none none", "contract": {"messages": ["caller"]},`,
		` "rule": {"v": 1, "cases": [], "else": {"result": "ok", "messages": [{"scope": "caller", "text": "Bzz."}]}}}`)
	m, ok := srv.World().MethodByName(lamp, "hum")
	if !ok || m.Perms != world.MethodRead|world.MethodExec {
		t.Errorf("the override has bits %q, want rx", m.Perms)
	}
	// A caller on the lamp calls the generic thing's hum, whose r bit is
	// clear: reading is not calling.
	raw(lamp.String()+".ring", `{"signature": "this none none",`,
		` "contract": {"messages": ["caller"], "calls": [{"object": "$thing", "method": "hum"}]},`,
		` "rule": {"v": 1, "cases": [], "else": {"result": "ok",`,
		`  "effects": [{"op": "call", "obj": "$thing", "method": "hum"}]}}}`)
	for {
		l, err := ac.NextBuffered()
		if err != nil {
			break
		}
		if strings.HasPrefix(l, "Not saved") {
			t.Fatal(l)
		}
	}
	send(t, ac, "ring lamp")
	expect(t, ac, "Hmm.")
}

// TestBuildingEvents: the removal commands record events with neither a
// room nor a recipient, and prop_removed carries no value (§9.3).
func TestBuildingEvents(t *testing.T) {
	srv := testkit.StartServer(t, testkit.Options{})
	fran := srv.MakePlayer(t, "Fran", "a", world.FlagProgrammer)
	srv.Do(t, func(w *world.World) error {
		return w.SetMethod(fran, rule("wave", "none none none", fran, 0, "You wave."))
	})
	fc := login(t, srv, "Fran", "a", 0)
	send(t, fc, `@set me.secret to "shh"`)
	send(t, fc, "@rmprop me.secret")
	send(t, fc, "@rmmethod me.wave")
	want := map[string]bool{"prop_removed": false, "method_removed": false}
	for _, e := range srv.AllEvents(t) {
		if _, ok := want[e.Kind]; !ok {
			continue
		}
		want[e.Kind] = true
		if e.Room != world.Nothing || e.Recipient != world.Nothing {
			t.Errorf("%s has room %v and recipient %v", e.Kind, e.Room, e.Recipient)
		}
		if strings.Contains(string(e.Payload), "shh") || strings.Contains(string(e.Payload), `"value"`) {
			t.Errorf("%s carries the value: %s", e.Kind, e.Payload)
		}
		if e.Kind == "method_removed" && !strings.Contains(string(e.Payload), `"version":1`) {
			t.Errorf("method_removed lacks the version: %s", e.Payload)
		}
	}
	for k, seen := range want {
		if !seen {
			t.Errorf("no %s event in\n%s", k, testkit.EventsText(srv.AllEvents(t)))
		}
	}
}

// TestRemovalsMakeReadsStale: an execution in flight that read a property
// through a descendant is stale after @rmprop removes the property and
// after @chparent changes what the descendant inherits, and one that read
// an object's location is stale after @recycle (§9.3; §6). A rule that
// reads the removed property then fails, and has() is false.
func TestRemovalsMakeReadsStale(t *testing.T) {
	srv := testkit.StartServer(t, testkit.Options{})
	fran := srv.MakePlayer(t, "Fran", "a", 0)
	fc := login(t, srv, "Fran", "a", 0)
	var light, lantern world.ObjID
	srv.Do(t, func(w *world.World) error {
		var err error
		if light, err = w.Create(5, fran, "light", world.FlagFertile); err != nil {
			return err
		}
		if err := w.DefineProp(light, "lit", world.Property{Value: world.JSONValue(`true`), Owner: fran, Perms: world.PropRead}); err != nil {
			return err
		}
		if lantern, err = w.Create(light, fran, "lantern", 0); err != nil {
			return err
		}
		if err := w.SetAliases(lantern, []string{"lantern"}); err != nil {
			return err
		}
		if err := w.Move(lantern, fran); err != nil {
			return err
		}
		peek := rule("peek", "this none none", fran, 0, "Lit: {this.lit}.")
		probe := world.Method{Name: "probe", Signature: "this none none", Owner: fran,
			Contract: world.JSONValue(`{"messages": ["caller"]}`),
			Rule: world.JSONValue(`{"v": 1, "cases": [{"when": "has(this, 'lit')", "result": "ok",
				"messages": [{"scope": "caller", "text": "It has lit."}]}],
				"else": {"result": "ok", "messages": [{"scope": "caller", "text": "No lit."}]}}`)}
		if err := w.SetMethod(lantern, peek); err != nil {
			return err
		}
		return w.SetMethod(lantern, probe)
	})
	stale := func(read func(rs *engine.ReadSet), cmd string) {
		t.Helper()
		rs := srv.Engine.Snapshot().NewReadSet()
		read(rs)
		send(t, fc, cmd)
		if got := srv.Engine.Snapshot().Stale(rs); len(got) == 0 {
			t.Errorf("nothing read is stale after %q", cmd)
		}
	}
	send(t, fc, "peek lantern")
	expect(t, fc, "Lit: true.")
	stale(func(rs *engine.ReadSet) { rs.Prop(lantern, "lit") }, "@rmprop #"+strings.TrimPrefix(light.String(), "#")+".lit")
	expect(t, fc, "Removed lit from the light ("+light.String()+").")
	send(t, fc, "probe lantern")
	expect(t, fc, "No lit.")
	send(t, fc, "peek lantern")
	expect(t, fc, "Nothing seems to happen.")
	if l, _ := fc.Next(); !strings.HasPrefix(l, "[diagnostic]") {
		t.Errorf("no diagnostic after reading a removed property: %q", l)
	}
	// The lantern gains $container's open by a reparent.
	stale(func(rs *engine.ReadSet) { rs.Prop(lantern, "open") }, "@chparent lantern to $container")
	stale(func(rs *engine.ReadSet) { rs.Field(lantern, engine.FieldLocation) }, "@recycle lantern")
	if srv.World().IsLive(lantern) {
		t.Error("the lantern is still live")
	}
}
