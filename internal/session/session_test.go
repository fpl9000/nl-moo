// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package session_test

// Tests of the session layer that a transcript cannot express, because
// they race two players, read the logs, or set up methods directly.

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/fpl9000/nl-moo/internal/bootstrap"
	"github.com/fpl9000/nl-moo/internal/config"
	"github.com/fpl9000/nl-moo/internal/session"
	"github.com/fpl9000/nl-moo/internal/testkit"
	"github.com/fpl9000/nl-moo/internal/world"
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// login dials and logs a client in.
func login(t *testing.T, srv *testkit.Server, name, pw string, width int) *testkit.Client {
	t.Helper()
	c := srv.Dial(t, strings.ToLower(name), width)
	must(t, c.Login(name, pw))
	return c
}

// expect reads the client's next line and compares it.
func expect(t *testing.T, c *testkit.Client, want string) {
	t.Helper()
	got, err := c.Next()
	if err != nil {
		t.Fatalf("%s: want %q: %v", c.Name, want, err)
	}
	if got != want {
		t.Fatalf("%s: got %q, want %q", c.Name, got, want)
	}
}

// send types a line and waits until the server has finished it.
func send(t *testing.T, c *testkit.Client, line string) {
	t.Helper()
	must(t, c.Send(line))
	must(t, c.Sync())
}

// TestRacingTake: two players in one room type "take lamp" at once. The
// names are matched on the writer goroutine in the same step that runs the
// method (§9.1, "When names are matched"), so exactly one takes the lamp,
// and the other reads "I see no lamp here." and invokes nothing.
func TestRacingTake(t *testing.T) {
	for round := 0; round < 10; round++ {
		srv := testkit.StartServer(t, testkit.Options{})
		srv.MakePlayer(t, "Fran", "a", 0)
		srv.MakePlayer(t, "Michelle", "b", 0)
		fran := login(t, srv, "Fran", "a", 0)
		michelle := login(t, srv, "Michelle", "b", 0)
		must(t, fran.Sync()) // past "Michelle has connected."
		fran.Next()

		var wg sync.WaitGroup
		for _, c := range []*testkit.Client{fran, michelle} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				c.Send("take lamp")
			}()
		}
		wg.Wait()
		must(t, fran.Sync())
		must(t, michelle.Sync())
		takes, misses := 0, 0
		for _, c := range []*testkit.Client{fran, michelle} {
			for _, l := range drain(c) {
				switch l {
				case "You take the brass lamp.":
					takes++
				case "I see no lamp here.":
					misses++
				}
			}
		}
		if takes != 1 || misses != 1 {
			t.Fatalf("round %d: %d takes and %d misses", round, takes, misses)
		}
		takeRuns := 0
		for _, x := range srv.Store.Executions() {
			if x.MethodName == "take" {
				takeRuns++
			}
		}
		if takeRuns != 1 {
			t.Fatalf("round %d: take ran %d times; the miss must invoke nothing", round, takeRuns)
		}
		srv.Close()
	}
}

// TestNoPasswordInLogs: neither a password nor its hash reaches the events
// log or the executions log after connect, create, @password, @newpassword
// and @make-player (§9.2, "Passwords"). Typed lines are never logged at
// all, so no command trace can hold one either.
func TestNoPasswordInLogs(t *testing.T) {
	srv := testkit.StartServer(t, testkit.Options{Config: func(c *config.Config) { c.OpenRegistration = true }})
	srv.MakePlayer(t, "Fran", "pw-fran-1", 0)
	fran := login(t, srv, "Fran", "pw-fran-1", 0)
	wiz := login(t, srv, "Wizard", testkit.WizardPassword, 0)
	send(t, fran, "@password pw-fran-1 pw-fran-2")
	send(t, wiz, "@newpassword Fran pw-fran-3")
	send(t, wiz, "@make-player Bob pw-bob-1")
	send(t, wiz, "@make-player Carol")
	anon := srv.Dial(t, "anon", 0)
	must(t, anon.Send("create Zed pw-zed-1"))
	for {
		l, err := anon.Next()
		must(t, err)
		if l == "*** Connected ***" {
			break
		}
	}
	// And a typed line holding a password, which goes to the parser.
	send(t, fran, "say my password is pw-fran-3")

	secrets := []string{"pw-fran-1", "pw-fran-2", "pw-bob-1", "pw-zed-1", "generated1", testkit.WizardPassword}
	var hashes []string
	for _, s := range secrets {
		h, _ := testkit.FakeHash(s)
		hashes = append(hashes, h)
	}
	events := testkit.EventsText(srv.AllEvents(t))
	var execs strings.Builder
	for _, x := range srv.Store.Executions() {
		b, _ := json.Marshal(x)
		execs.Write(b)
	}
	for _, s := range append(secrets, hashes...) {
		if strings.Contains(events, s) {
			t.Errorf("the events log holds %q:\n%s", s, events)
		}
		if strings.Contains(execs.String(), s) {
			t.Errorf("the executions log holds %q", s)
		}
	}
	// The one password said aloud is speech the player chose to make.
	if !strings.Contains(events, "pw-fran-3") {
		t.Error("the say did not reach the log, so this test checks nothing")
	}
}

// TestBuiltinsBeatMethods: a room method named like a built-in never
// receives the line (§9.1, "Built-in commands come first").
func TestBuiltinsBeatMethods(t *testing.T) {
	srv := testkit.StartServer(t, testkit.Options{})
	srv.MakePlayer(t, "Fran", "a", 0)
	rule := `{"v": 1, "cases": [], "else": {"result": "ok", "messages": [{"scope": "caller", "text": "The room overheard {args.argstr}."}]}}`
	srv.Do(t, func(w *world.World) error {
		for _, name := range []string{"who", "@password", "page", "help"} {
			err := w.SetMethod(bootstrap.PlayerStart, world.Method{Name: name, Signature: "any any any", Owner: bootstrap.FirstPlayer,
				Contract: world.JSONValue(`{"messages": ["caller"]}`), Rule: world.JSONValue(rule)})
			if err != nil {
				return err
			}
		}
		return nil
	})
	fran := login(t, srv, "Fran", "a", 0)
	for _, line := range []string{"who", "@password secret newsecret", "page Fran hello", "HELP"} {
		send(t, fran, line)
	}
	for _, l := range drain(fran) {
		if strings.Contains(l, "overheard") {
			t.Errorf("a room method received a built-in's line: %q", l)
		}
	}
	for _, x := range srv.Store.Executions() {
		if x.MethodName != "l*ook" { // the look at the room after login
			t.Errorf("a built-in's line ran %s", x.MethodName)
		}
	}
}

// TestProgrammerFlag: a new player starts without the Programmer flag, and
// @programmer and @unprogrammer set and clear it, each logged as a
// flag_set event with no audience (§4.1, §9.2). A refused @programmer
// changes nothing and logs nothing.
func TestProgrammerFlag(t *testing.T) {
	srv := testkit.StartServer(t, testkit.Options{})
	srv.MakePlayer(t, "Fran", "a", 0)
	wiz := login(t, srv, "Wizard", testkit.WizardPassword, 0)
	fran := login(t, srv, "Fran", "a", 0)
	send(t, wiz, "@make-player Bob bob")
	bob := session.FindPlayer(srv.World(), "Bob")
	flags := func() world.ObjFlags { o, _ := srv.World().Object(bob); return o.Flags }
	if flags().Has(world.FlagProgrammer) || flags().Has(world.FlagWizard) {
		t.Fatalf("a new player has the flags %v", flags())
	}
	flagSets := func() int {
		n := 0
		for _, e := range srv.AllEvents(t) {
			if e.Kind == session.EventFlagSet {
				n++
			}
		}
		return n
	}
	send(t, fran, "@programmer Bob")
	if flags().Has(world.FlagProgrammer) || flagSets() != 0 {
		t.Fatal("a refused @programmer changed something")
	}
	send(t, wiz, "@programmer Bob")
	if !flags().Has(world.FlagProgrammer) {
		t.Fatal("@programmer did not set the flag")
	}
	send(t, wiz, "@unprogrammer bob")
	if flags().Has(world.FlagProgrammer) {
		t.Fatal("@unprogrammer did not clear the flag")
	}
	var sets []string
	for _, e := range srv.AllEvents(t) {
		if e.Kind == session.EventFlagSet {
			if e.Room != world.Nothing || e.Recipient != world.Nothing {
				t.Errorf("a flag_set event has an audience: %+v", e)
			}
			sets = append(sets, string(e.Payload))
		}
	}
	want := []string{
		`{"by":"#2","flag":"programmer","object":"` + bob.String() + `","value":true}`,
		`{"by":"#2","flag":"programmer","object":"` + bob.String() + `","value":false}`,
	}
	if strings.Join(sets, "\n") != strings.Join(want, "\n") {
		t.Errorf("flag_set events:\n%s\nwant\n%s", strings.Join(sets, "\n"), strings.Join(want, "\n"))
	}
}

// TestDiagnostics: a player who connects sees the diagnostics recorded
// since they were last seen, at most 10, newest last, with a count of the
// older ones, and a connected owner sees each new one at once, as a line
// beginning [diagnostic] (§7.4, "Diagnostics", decided Dec 21, 2026).
func TestDiagnostics(t *testing.T) {
	srv := testkit.StartServer(t, testkit.Options{})
	fran := srv.MakePlayer(t, "Fran", "a", 0)
	srv.MakePlayer(t, "Michelle", "b", 0)
	// A gadget of Fran's whose poke always fails: its rule reads a
	// property that does not exist, an evaluation error (§4.5).
	srv.Do(t, func(w *world.World) error {
		g, err := w.Create(5, fran, "gadget", 0)
		if err != nil {
			return err
		}
		if err := w.Move(g, bootstrap.PlayerStart); err != nil {
			return err
		}
		return w.SetMethod(g, world.Method{Name: "poke", Signature: "this none none", Owner: fran,
			Contract: world.JSONValue(`{"messages": ["caller"]}`),
			Rule:     world.JSONValue(`{"v": 1, "cases": [{"when": "this.nosuch", "result": "ok"}]}`)})
	})
	michelle := login(t, srv, "Michelle", "b", 0)
	for i := 0; i < 12; i++ {
		send(t, michelle, "poke gadget")
		expect(t, michelle, "Nothing seems to happen.")
	}

	// Fran connects: the newest 10 of the 12, and a count of the other 2.
	c := srv.Dial(t, "fran", 0)
	must(t, c.Send("connect Fran a"))
	skipTo(t, c, "*** Connected ***")
	expect(t, c, "While you were away, 12 diagnostics were recorded; here are the newest 10:")
	// Each is a line starting [diagnostic], wrapped onto more lines; the
	// look at the room follows them.
	n := 0
	for {
		l, err := c.Next()
		must(t, err)
		if l == "first room" {
			break
		}
		if strings.HasPrefix(l, "[diagnostic] ") {
			n++
			if !strings.Contains(l, "poke on gadget") {
				t.Errorf("diagnostic %d: %q", n, l)
			}
		}
	}
	if n != 10 {
		t.Errorf("%d diagnostics shown, want 10", n)
	}

	// Connected, Fran reads a new diagnostic at once.
	c.LoggedInAs("Fran")
	must(t, c.Sync())
	for len(drain(c)) > 0 {
	}
	send(t, michelle, "poke gadget")
	must(t, c.Sync())
	l, err := c.Next()
	must(t, err)
	if !strings.HasPrefix(l, "[diagnostic] poke on gadget") {
		t.Errorf("live diagnostic: %q", l)
	}

	// Having seen them, Fran sees none of them after connecting again.
	must(t, c.Send("quit"))
	skipTo(t, c, "*** Disconnected ***")
	c2 := srv.Dial(t, "fran2", 0)
	must(t, c2.Send("connect Fran a"))
	skipTo(t, c2, "*** Connected ***")
	expect(t, c2, "first room")
}

// skipTo reads lines up to and including want.
func skipTo(t *testing.T, c *testkit.Client, want string) {
	t.Helper()
	for {
		l, err := c.Next()
		if err != nil {
			t.Fatalf("%s: waiting for %q: %v", c.Name, want, err)
		}
		if l == want {
			return
		}
	}
}

// drain returns the lines a synced client has not read.
func drain(c *testkit.Client) []string {
	var out []string
	for {
		l, err := c.NextBuffered()
		if err != nil {
			return out
		}
		out = append(out, l)
	}
}

// TestWrapWidth: a width the client reports (NAWS) wraps the output, and
// @option width= wins over it (§9.2).
func TestWrapWidth(t *testing.T) {
	srv := testkit.StartServer(t, testkit.Options{})
	srv.MakePlayer(t, "Fran", "a", 0)
	c := login(t, srv, "Fran", "a", 30)
	send(t, c, "say one two three four five six seven eight nine")
	expect(t, c, `You say, "one two three four`)
	expect(t, c, `five six seven eight nine"`)
	send(t, c, "@option width=60")
	expect(t, c, "Lines are now wrapped at 60 columns.")
	send(t, c, "say one two three four five six seven eight nine")
	expect(t, c, `You say, "one two three four five six seven eight nine"`)
}

// TestPageAndConnectByAlias: page and connect find a player by an alias
// too, without regard to case (§9.2, §9.3).
func TestPageAndConnectByAlias(t *testing.T) {
	srv := testkit.StartServer(t, testkit.Options{})
	srv.MakePlayer(t, "Fran", "a", 0)
	m := srv.MakePlayer(t, "Michelle", "b", 0)
	srv.Do(t, func(w *world.World) error { return w.SetAliases(m, []string{"Shell"}) })
	fran := login(t, srv, "Fran", "a", 0)
	michelle := srv.Dial(t, "michelle", 0)
	must(t, michelle.Send("connect SHELL b"))
	skipTo(t, michelle, "*** Connected ***")
	michelle.LoggedInAs("Michelle")
	must(t, michelle.Sync())
	drain(michelle)
	send(t, fran, "page shell hi there")
	expect(t, fran, "Michelle has connected.")
	expect(t, fran, "You page Michelle.")
	must(t, michelle.Sync())
	expect(t, michelle, `Fran pages, "hi there"`)
}
