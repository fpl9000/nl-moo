// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/fpl9000/nl-moo/internal/password"
	"github.com/fpl9000/nl-moo/internal/store"
)

// cheap are argon2id parameters cheap enough for a test.
var cheap = password.Params{Memory: 64, Time: 1, Threads: 1, SaltLen: 8, KeyLen: 16}

// TestServe runs "nl-moo serve" against a world made by init -demo, with
// the configuration file beside it, connects over telnet, and stops it as
// Ctrl-C would.
func TestServe(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "world.db")
	hash, err := password.HashWith("pw", cheap)
	must(t, err)
	must(t, createWorld(db, hash, true))
	must(t, os.WriteFile(filepath.Join(dir, "nl-moo.toml"), []byte("telnet_listen = \"127.0.0.1:0\"\nsource_url = \"https://example.com/my-fork\"\n"), 0o600))

	ctx, cancel := context.WithCancel(context.Background())
	addrc := make(chan listening, 1)
	errc := make(chan error, 1)
	go func() {
		errc <- serve(ctx, db, "", "", log.New(io.Discard, "", 0), func(a listening) { addrc <- a })
	}()
	var addr string
	select {
	case a := <-addrc:
		addr = a.Telnet
	case err := <-errc:
		t.Fatalf("serve: %v", err)
	}

	conn, err := net.Dial("tcp", addr)
	must(t, err)
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(20 * time.Second))
	r := bufio.NewReader(conn)
	var seen []string
	readUntil := func(want string) {
		t.Helper()
		for {
			l, err := r.ReadString('\n')
			if err != nil {
				t.Fatalf("waiting for %q: %v (read %q)", want, err, seen)
			}
			l = strings.TrimRight(l, "\r\n")
			seen = append(seen, l)
			if strings.Contains(l, want) {
				return
			}
		}
	}
	readUntil("https://example.com/my-fork") // the banner's source link, from the file
	conn.Write([]byte("connect Wizard pw\r\n"))
	readUntil("*** Connected ***")
	readUntil("You see a brass lamp and an oak chest here.") // the demo world
	conn.Write([]byte("north\r\nlook\r\n"))
	readUntil("garden")

	cancel()
	select {
	case err := <-errc:
		must(t, err)
	case <-time.After(20 * time.Second):
		t.Fatal("serve did not stop")
	}
	// Stopping disconnected the wizard, who went home, and the store was
	// closed cleanly, with last_seen written.
	st, err := store.Open(context.Background(), db, store.Options{ReadOnly: true})
	must(t, err)
	defer st.Close()
	w, err := st.LoadWorld(context.Background())
	must(t, err)
	if o, _ := w.Object(2); o.Location != 14 {
		t.Errorf("Wizard is in %v, not home in #14", o.Location)
	}
	if a, _ := w.Account(2); a.LastSeen == "" {
		t.Error("last_seen was not written")
	}
}

// TestServeRefusesBadConfig: startup stops on an unknown key, and on a
// -config file that does not exist (§14.4).
func TestServeRefusesBadConfig(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "world.db")
	hash, err := password.HashWith("pw", cheap)
	must(t, err)
	must(t, createWorld(db, hash, false))
	must(t, os.WriteFile(filepath.Join(dir, "nl-moo.toml"), []byte("telnet_lisen = \":1\"\n"), 0o600))
	var stderr strings.Builder
	c := &console{stdout: io.Discard, stderr: &stderr, isTerminal: func() bool { return false }}
	if st := run([]string{"serve", db}, c); st != exitFail || !strings.Contains(stderr.String(), "telnet_lisen") {
		t.Errorf("status %d, stderr %q", st, stderr.String())
	}
	stderr.Reset()
	if st := run([]string{"serve", "-config", filepath.Join(dir, "missing.toml"), db}, c); st != exitFail || !strings.Contains(stderr.String(), "does not exist") {
		t.Errorf("status %d, stderr %q", st, stderr.String())
	}
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// TestServeSSH runs "nl-moo serve" with only the SSH listener on (§9.2,
// "Configuration"), logs in with an SSH client, and restarts the server to
// check that the host key, saved at the relative ssh_host_key path beside
// the configuration file, stays the same (§9.2, "The host key is made
// once").
func TestServeSSH(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "world.db")
	hash, err := password.HashWith("pw", cheap)
	must(t, err)
	must(t, createWorld(db, hash, true))
	must(t, os.WriteFile(filepath.Join(dir, "nl-moo.toml"), []byte("telnet_listen = \"\"\nssh_listen = \"127.0.0.1:0\"\nssh_host_key = \"keys/host_key\"\n"), 0o600))

	// start serves the world until the returned function stops it.
	start := func() (listening, func()) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		addrc := make(chan listening, 1)
		errc := make(chan error, 1)
		go func() {
			errc <- serve(ctx, db, "", "", log.New(io.Discard, "", 0), func(a listening) { addrc <- a })
		}()
		select {
		case a := <-addrc:
			return a, func() {
				cancel()
				select {
				case err := <-errc:
					must(t, err)
				case <-time.After(20 * time.Second):
					t.Fatal("serve did not stop")
				}
			}
		case err := <-errc:
			t.Fatalf("serve: %v", err)
		}
		return listening{}, nil
	}
	// login connects as Wizard and returns the host key the server showed
	// and everything the session printed.
	login := func(addr string) (hostKey []byte, out string) {
		t.Helper()
		cfg := &ssh.ClientConfig{
			User: "wizard",
			Auth: []ssh.AuthMethod{ssh.Password("pw")},
			HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
				hostKey = k.Marshal()
				return nil
			},
			Timeout: 20 * time.Second,
		}
		conn, err := ssh.Dial("tcp", addr, cfg)
		must(t, err)
		defer conn.Close()
		s, err := conn.NewSession()
		must(t, err)
		var b bytes.Buffer
		s.Stdout = &b
		s.Stdin = strings.NewReader("look\nquit\n")
		must(t, s.Shell())
		must(t, s.Wait())
		return hostKey, b.String()
	}

	a, stop := start()
	if a.Telnet != "" || a.SSH == "" {
		t.Fatalf("listening on %+v, want SSH alone", a)
	}
	key1, out := login(a.SSH)
	if !strings.Contains(out, "You see a brass lamp and an oak chest here.") || !strings.Contains(out, "*** Disconnected ***") {
		t.Errorf("session output %q", out)
	}
	stop()
	if _, err := os.Stat(filepath.Join(dir, "keys", "host_key")); err != nil {
		t.Fatalf("the host key was not saved beside the configuration file: %v", err)
	}

	a, stop = start()
	key2, _ := login(a.SSH)
	stop()
	if !bytes.Equal(key1, key2) {
		t.Error("the host key changed across a restart")
	}
}

// TestServeManual runs "nl-moo serve -inference-provider manual" (design
// §14.5): a wizard gives the demo lamp a natural-language method over
// telnet, rubs it, and the prompt appears as inference/req-0001.txt beside
// the database. Nothing reaches the player until the answer is written,
// however long that takes, and then the answer's prose does.
func TestServeManual(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "world.db")
	hash, err := password.HashWith("pw", cheap)
	must(t, err)
	must(t, createWorld(db, hash, true))
	must(t, os.WriteFile(filepath.Join(dir, "nl-moo.toml"), []byte("telnet_listen = \"127.0.0.1:0\"\n"), 0o600))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var logged syncBuffer
	addrc := make(chan listening, 1)
	errc := make(chan error, 1)
	go func() {
		errc <- serve(ctx, db, "", "manual", log.New(&logged, "", 0), func(a listening) { addrc <- a })
	}()
	var addr string
	select {
	case a := <-addrc:
		addr = a.Telnet
	case err := <-errc:
		t.Fatalf("serve: %v", err)
	}
	conn, err := net.Dial("tcp", addr)
	must(t, err)
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	r := bufio.NewReader(conn)
	lines := make(chan string, 100)
	go func() {
		for {
			l, err := r.ReadString('\n')
			if err != nil {
				close(lines)
				return
			}
			lines <- strings.TrimRight(l, "\r\n")
		}
	}()
	readUntil := func(want string) {
		t.Helper()
		for l := range lines {
			if strings.Contains(l, want) {
				return
			}
		}
		t.Fatalf("the connection ended before %q", want)
	}
	readUntil("Welcome")
	conn.Write([]byte("connect Wizard pw\r\n"))
	readUntil("You see a brass lamp")
	conn.Write([]byte("@program/raw lamp.rub\r\n" +
		`{"signature": "this none none", "body": "Tell the rubber that the lamp feels warm.", ` +
		`"contract": {"writes": [], "moves": [], "messages": ["caller"], "calls": [], "random": false}, ` +
		`"care": "routine", "reads": []}` + "\r\n.\r\n"))
	readUntil("Saved rub on the brass lamp")
	conn.Write([]byte("rub lamp\r\n"))
	readUntil("You rub the brass lamp...")

	// The request is written, and the player waits with nothing more to
	// read until the answer is written. (That the wait has no deadline at
	// all is tested in internal/exec, TestNoTimeout.)
	req := filepath.Join(dir, "inference", "req-0001.txt")
	var prompt []byte
	for i := 0; i < 100 && prompt == nil; i++ {
		prompt, _ = os.ReadFile(req)
		time.Sleep(50 * time.Millisecond)
	}
	if !bytes.Contains(prompt, []byte("Tell the rubber that the lamp feels warm.")) || !bytes.HasPrefix(prompt, []byte("[system]\n")) {
		t.Fatalf("request file %s: %q", req, prompt)
	}
	select {
	case l := <-lines:
		t.Fatalf("the player read %q before an answer was written", l)
	case <-time.After(500 * time.Millisecond):
	}
	if !strings.Contains(logged.String(), req) || !strings.Contains(logged.String(), `inference_provider is "manual"`) {
		t.Errorf("log %q", logged.String())
	}

	resp := filepath.Join(dir, "inference", "resp-0001.txt")
	must(t, os.WriteFile(resp+".part", []byte(`{"effects": [], "messages": [{"scope": "caller", "text": "The lamp is warm to the touch."}], "result": "ok", "reason": null}`), 0o600))
	must(t, os.Rename(resp+".part", resp))
	readUntil("The lamp is warm to the touch.")
	cancel()
	select {
	case err := <-errc:
		must(t, err)
	case <-time.After(20 * time.Second):
		t.Fatal("serve did not stop")
	}
}

// syncBuffer is a strings.Builder that the server's logger and the test
// may use at once.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
