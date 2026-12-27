// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package main

// TestBuildingSurvivesRestart is plan M7's "done when": a non-wizard player
// builds a small area of rooms, exits and containers over telnet, the
// server stops, and after it starts again from the same database the area
// is all there and works.

import (
	"bufio"
	"context"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/fpl9000/nl-moo/internal/password"
	"github.com/fpl9000/nl-moo/internal/store"
	"github.com/fpl9000/nl-moo/internal/world"
)

// telnetClient is a minimal line-at-a-time telnet client for these tests.
type telnetClient struct {
	t    *testing.T
	conn net.Conn
	r    *bufio.Reader
	seen []string
}

func dialTelnet(t *testing.T, addr string) *telnetClient {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	must(t, err)
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(60 * time.Second))
	return &telnetClient{t: t, conn: conn, r: bufio.NewReader(conn)}
}

func (c *telnetClient) send(line string) {
	c.t.Helper()
	if _, err := c.conn.Write([]byte(line + "\r\n")); err != nil {
		c.t.Fatal(err)
	}
}

// until reads lines until one contains want, and returns it.
func (c *telnetClient) until(want string) string {
	c.t.Helper()
	for {
		l, err := c.r.ReadString('\n')
		if err != nil {
			c.t.Fatalf("waiting for %q: %v (read %q)", want, err, c.seen)
		}
		l = strings.TrimRight(l, "\r\n")
		c.seen = append(c.seen, l)
		if strings.Contains(l, want) {
			return l
		}
	}
}

// number is the object number in a line such as "Made the room Kitchen (#24).".
var number = regexp.MustCompile(`\(#(\d+)\)`)

func numberIn(t *testing.T, line string) string {
	t.Helper()
	m := number.FindStringSubmatch(line)
	if m == nil {
		t.Fatalf("no object number in %q", line)
	}
	return "#" + m[1]
}

// startServing serves the world at db until the returned function stops it.
func startServing(t *testing.T, db string) (string, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	addrc := make(chan listening, 1)
	errc := make(chan error, 1)
	go func() {
		errc <- serve(ctx, db, "", "", log.New(io.Discard, "", 0), func(a listening) { addrc <- a })
	}()
	select {
	case a := <-addrc:
		return a.Telnet, func() {
			cancel()
			select {
			case err := <-errc:
				must(t, err)
			case <-time.After(30 * time.Second):
				t.Fatal("serve did not stop")
			}
		}
	case err := <-errc:
		t.Fatalf("serve: %v", err)
	}
	return "", nil
}

func TestBuildingSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "world.db")
	hash, err := password.HashWith("pw", cheap)
	must(t, err)
	must(t, createWorld(db, hash, false))
	must(t, os.WriteFile(filepath.Join(dir, "nl-moo.toml"), []byte("telnet_listen = \"127.0.0.1:0\"\n"), 0o600))

	addr, stop := startServing(t, db)
	wiz := dialTelnet(t, addr)
	wiz.send("connect Wizard pw")
	wiz.until("*** Connected ***")
	wiz.send("@make-player Fran fpw")
	wiz.until("Made the player Fran")

	fran := dialTelnet(t, addr)
	fran.send("connect Fran fpw")
	fran.until("*** Connected ***")
	// A room of Fran's, which the wizard links to the first room.
	fran.send("@dig Kitchen")
	kitchen := numberIn(t, fran.until("Made the room Kitchen"))
	wiz.send("@dig east,e|west,w to " + kitchen)
	wiz.until("Made the exit west")
	// Fran builds on from there: another room with exits both ways, a
	// container with an alias, a description and a property, and a thing
	// inside it.
	fran.send("east")
	fran.until("Kitchen")
	fran.send("@dig north,n|south,s to Pantry")
	pantry := numberIn(t, fran.until("Made the room Pantry"))
	fran.until("Made the exit south")
	fran.send("north")
	fran.until("Pantry")
	fran.send("@create $container named oak chest")
	chest := regexp.MustCompile(`object (#\d+)`).FindStringSubmatch(fran.until("You now have oak chest"))[1]
	fran.send(`@set ` + chest + `.aliases to ["chest"]`)
	fran.until("Set.")
	fran.send("@describe chest as A heavy oak chest.")
	fran.until("You describe the oak chest.")
	fran.send("@set chest.weight to 40")
	fran.until("Set.")
	fran.send("@create $thing named candle")
	fran.until("You now have candle")
	fran.send("drop chest")
	fran.until("You drop the oak chest.")
	fran.send("open chest")
	fran.until("You open the oak chest.")
	fran.send("put candle in chest")
	fran.until("You put the candle in the oak chest.")
	fran.send("quit")
	fran.until("*** Disconnected ***")
	wiz.send("quit")
	wiz.until("*** Disconnected ***")
	stop()

	// The database holds the area.
	st, err := store.Open(context.Background(), db, store.Options{ReadOnly: true})
	must(t, err)
	w, err := st.LoadWorld(context.Background())
	st.Close()
	must(t, err)
	id := func(s string) world.ObjID {
		n, err := world.ParseObjID(s)
		must(t, err)
		return n
	}
	o, ok := w.Object(id(chest))
	if !ok || o.Location != id(pantry) {
		t.Fatalf("the chest is not in the pantry after the restart: %+v", o)
	}
	if p, _, _ := w.LookupProp(id(chest), "weight"); string(p.Value) != "40" {
		t.Errorf("chest.weight = %s", p.Value)
	}

	// After a restart, Fran walks back to the chest and finds it as left.
	addr, stop = startServing(t, db)
	defer stop()
	fran = dialTelnet(t, addr)
	fran.send("connect Fran fpw")
	fran.until("*** Connected ***")
	fran.send("east")
	fran.until("Kitchen")
	fran.send("north")
	fran.until("Pantry")
	fran.until("You see an oak chest here.")
	fran.send("look chest")
	fran.until("A heavy oak chest.")
	fran.send("take candle from chest")
	fran.until("You take the candle from the oak chest.")
	fran.send("@quota")
	fran.until("Your quota is 20, and you own 6 objects.")
	fran.send("quit")
	fran.until("*** Disconnected ***")
}
