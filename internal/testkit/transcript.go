// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package testkit

// This file is the session-transcript runner of plan M6: it replays a
// script of simulated players typing and reading against a server started
// in-process, so that a test reads like the worked example of design §16.
//
// A transcript is a text file, one step per line:
//
//	# a comment; blank lines are ignored
//	@config open_registration = true   (before any other step: a line of nl-moo.toml)
//	@cassette lamp.json                (before any other step: interpret NL methods with this
//	                                   replay cassette, relative to the transcript's directory)
//	@player Fran secret                make the player Fran with the password secret
//	@player Ada secret wizard          ... a wizard (or programmer, or both)
//	@login fran Fran secret            connect the client "fran" as Fran
//	@login fran Fran secret            (the client name may be left out: @login Fran secret)
//	@connect anon                      open the client "anon" without logging in
//	fran> take lamp                    fran types a line
//	fran>! quit                        ... and the runner does not wait for it to finish
//	fran< You take the brass lamp.     fran's next line of output is exactly this
//	fran<~ ^Fran +\d+ seconds?         fran's next line matches this regular expression
//	fran<.                             fran has no more output (so far)
//	fran<closed                        fran's connection has been closed by the server
//	fran<* Writing methods:  programming   skip fran's lines up to and including this one
//	@sync fran                         wait until everything fran typed has finished
//	@flush fran                        ... and forget whatever fran has not yet read
//	@hangup fran                       fran's connection drops, as if the network failed
//
// RunTranscriptOver runs a transcript with its @login clients on telnet or
// on SSH (Mode), and the same transcript must pass every way.
//
// After a logged-in client types a line, the runner waits until the server
// has finished it before going on, by having the client page itself a
// marker and reading up to the marker. Because a session handles its lines
// one at a time, and each command commits on the engine's single writer
// goroutine before the next line is read, everything the command caused,
// for every player, has then been queued, so "michelle<" after "fran>"
// never races. Lines read before the marker are kept for the "<" steps.

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/fpl9000/nl-moo/internal/config"
	"github.com/fpl9000/nl-moo/internal/telnet"
	"github.com/fpl9000/nl-moo/internal/world"
)

// lineTimeout is how long a step waits for a line it expects.
const lineTimeout = 10 * time.Second

// lineWait is how long a step waits for a line it expects: lineTimeout,
// unless the run records through the manual provider (ManualRecording),
// whose answers are written by hand and take minutes.
func lineWait() time.Duration {
	if ManualRecording() {
		return 24 * time.Hour
	}
	return lineTimeout
}

// Client is a simulated player, connected over telnet (Dial) or SSH
// (DialSSH).
type Client struct {
	Name    string                  // the client's label in the transcript
	send    func(line string) error // types a line
	hangup  func()                  // drops the connection
	lines   chan string             // lines read, closed at the end of the connection
	buf     []string                // lines read but not yet expected
	player  string                  // the player logged in as, "" before login
	syncSeq int
	closed  bool

	// Conn and Session are the SSH connection and session of a client
	// that DialSSH made, nil for telnet.
	Conn    *ssh.Client
	Session *ssh.Session
}

// Dial connects a client to the server. width, if not 0, is reported as
// the client's window width (NAWS) when the server asks.
func (s *Server) Dial(t testing.TB, name string, width int) *Client {
	t.Helper()
	conn, err := net.Dial("tcp", s.Addr)
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{Name: name, lines: make(chan string, 1024)}
	c.send = func(line string) error {
		_, err := conn.Write([]byte(line + "\r\n"))
		return err
	}
	c.hangup = func() { conn.Close() }
	var wmu sync.Mutex
	reply := func(b []byte) {
		wmu.Lock()
		defer wmu.Unlock()
		conn.Write(b)
	}
	// The server's IAC DO NAWS arrives first: a client that reports its
	// width answers IAC WILL NAWS and then the size; one that does not
	// answers IAC WONT NAWS, as telnet.Reader does for any DO.
	r := telnet.NewReader(conn, func(b []byte) {
		if width > 0 && len(b) == 3 && b[1] == telnet.WONT && b[2] == telnet.NAWS {
			reply([]byte{telnet.IAC, telnet.WILL, telnet.NAWS,
				telnet.IAC, telnet.SB, telnet.NAWS, byte(width >> 8), byte(width), 0, 24, telnet.IAC, telnet.SE})
			return
		}
		reply(b)
	}, nil)
	go func() {
		defer close(c.lines)
		for {
			l, err := r.ReadLine()
			if err != nil {
				return
			}
			c.lines <- l
		}
	}()
	t.Cleanup(func() { conn.Close() })
	return c
}

// Send types a line.
func (c *Client) Send(line string) error { return c.send(line) }

// Hangup drops the client's connection, as if the network failed.
func (c *Client) Hangup() { c.hangup() }

// read returns the next line from the connection, waiting up to timeout.
func (c *Client) read(timeout time.Duration) (string, error) {
	select {
	case l, ok := <-c.lines:
		if !ok {
			c.closed = true
			return "", errClosed
		}
		return l, nil
	case <-time.After(timeout):
		return "", fmt.Errorf("no output within %v", timeout)
	}
}

// Next returns the next line the client has not yet looked at.
func (c *Client) Next() (string, error) {
	if len(c.buf) > 0 {
		l := c.buf[0]
		c.buf = c.buf[1:]
		return l, nil
	}
	return c.read(lineWait())
}

// NextBuffered returns the next line already read, without waiting for
// more, and an error when there is none.
func (c *Client) NextBuffered() (string, error) {
	if len(c.buf) == 0 {
		return "", fmt.Errorf("no line waiting")
	}
	l := c.buf[0]
	c.buf = c.buf[1:]
	return l, nil
}

// LoggedInAs tells the client that the lines it typed logged it in as
// player, for a test that connects by sending "connect" itself, so that
// Sync can page the player.
func (c *Client) LoggedInAs(player string) { c.player = player }

// Sync waits until the server has finished every line the client typed
// (see the file comment), keeping the lines read on the way.
func (c *Client) Sync() error {
	if c.player == "" {
		// Before login there is no page; the login prompt answers each
		// line at once, so a short wait for stragglers is enough.
		for {
			l, err := c.read(200 * time.Millisecond)
			if err != nil {
				return nil
			}
			c.buf = append(c.buf, l)
		}
	}
	c.syncSeq++
	marker := fmt.Sprintf("sync-%d", c.syncSeq)
	if err := c.Send("page " + c.player + " " + marker); err != nil {
		return err
	}
	want := fmt.Sprintf(`%s pages, "%s"`, c.player, marker)
	for {
		l, err := c.read(lineWait())
		if err != nil {
			return fmt.Errorf("waiting for the server to finish: %w", err)
		}
		if strings.EqualFold(l, want) { // the name as the server spells it
			return nil
		}
		c.buf = append(c.buf, l)
	}
}

// Login connects the client as player and reads past the welcome, so the
// next line expected is the first one after the look at the room that
// follows a login.
func (c *Client) Login(player, password string) error {
	if err := c.Send("connect " + player + " " + password); err != nil {
		return err
	}
	for {
		l, err := c.read(lineWait())
		if err != nil {
			return fmt.Errorf("logging in as %s: %w (after %q)", player, err, c.buf)
		}
		if l == "*** Connected ***" {
			break
		}
		if strings.HasPrefix(l, "Either that player") {
			return fmt.Errorf("logging in as %s: %s", player, l)
		}
	}
	c.player = player
	c.buf = nil
	if err := c.Sync(); err != nil {
		return err
	}
	c.buf = nil // the look at the room, and any diagnostics
	return nil
}

// RunTranscript runs the transcript in the file at path (see the file
// comment) over telnet, failing the test at the first step that goes
// wrong.
func RunTranscript(t *testing.T, path string) {
	t.Helper()
	RunTranscriptOver(t, path, Telnet)
}

// RunTranscriptOver runs the transcript in the file at path with its
// @login clients connecting as mode says (plan M6b): over telnet, or over
// SSH with or without a pseudo-terminal. A client opened with @connect is
// always a telnet client, because only telnet has a login prompt (design
// §9.2, "SSH login is by password"), so a transcript that types connect or
// create means the same in every mode.
func RunTranscriptOver(t *testing.T, path string, mode Mode) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var steps []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		steps = append(steps, sc.Text())
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	RunStepsOver(t, path, steps, mode)
}

// RunSteps runs a transcript given as lines over telnet; where names it in
// failures.
func RunSteps(t *testing.T, where string, steps []string) {
	t.Helper()
	RunStepsOver(t, where, steps, Telnet)
}

// RunStepsOver is RunSteps with the @login clients connecting as mode says
// (RunTranscriptOver).
func RunStepsOver(t *testing.T, where string, steps []string, mode Mode) {
	t.Helper()
	// Configuration lines come first, because the server starts with them.
	var cfgText []string
	opt := Options{}
	start := 0
	for ; start < len(steps); start++ {
		s := strings.TrimSpace(steps[start])
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		if c, ok := strings.CutPrefix(s, "@cassette "); ok {
			// A replay cassette interprets the transcript's NL methods
			// offline (plan section 4, "Recorded cassettes").
			r := Cassette(t, filepath.Join(filepath.Dir(where), strings.TrimSpace(c)))
			opt.Interp = r
			if r.Recording() && ManualRecording() {
				opt.NLTimeout = -1 // no limit while answers are written by hand
			}
			continue
		}
		if !strings.HasPrefix(s, "@config ") {
			break
		}
		cfgText = append(cfgText, strings.TrimPrefix(s, "@config "))
	}
	if len(cfgText) > 0 {
		parsed, err := config.Parse(strings.Join(cfgText, "\n") + "\ntelnet_listen = \"127.0.0.1:0\"\n")
		if err != nil {
			t.Fatalf("%s: @config: %v", where, err)
		}
		opt.Config = func(c *config.Config) { *c = parsed }
	}
	srv := StartServer(t, opt)
	clients := map[string]*Client{}
	client := func(name string, i int) *Client {
		c := clients[name]
		if c == nil {
			t.Fatalf("%s:%d: no client named %q; use @login or @connect first", where, i+1, name)
		}
		return c
	}
	for i := start; i < len(steps); i++ {
		step := strings.TrimSpace(steps[i])
		at := fmt.Sprintf("%s:%d: %s", where, i+1, step)
		fail := func(format string, args ...any) {
			t.Helper()
			t.Fatalf("%s\n  %s", at, fmt.Sprintf(format, args...))
		}
		if step == "" || strings.HasPrefix(step, "#") {
			continue
		}
		if strings.HasPrefix(step, "@") {
			f := strings.Fields(step)
			switch f[0] {
			case "@config", "@cassette":
				fail("%s must come before every other step", f[0])
			case "@player":
				if len(f) < 3 {
					fail("usage: @player <name> <password> [wizard] [programmer]")
				}
				var flags world.ObjFlags
				for _, x := range f[3:] {
					switch x {
					case "wizard":
						flags |= world.FlagWizard
					case "programmer":
						flags |= world.FlagProgrammer
					default:
						fail("unknown flag %q", x)
					}
				}
				srv.MakePlayer(t, f[1], f[2], flags)
			case "@login":
				var name, player, pw string
				switch len(f) {
				case 3:
					name, player, pw = strings.ToLower(f[1]), f[1], f[2]
				case 4:
					name, player, pw = f[1], f[2], f[3]
				default:
					fail("usage: @login [<client>] <player> <password>")
				}
				if mode == Telnet {
					c := srv.Dial(t, name, 0)
					clients[name] = c
					if err := c.Login(player, pw); err != nil {
						fail("%v", err)
					}
					break
				}
				c, err := srv.loginSSH(t, name, player, pw, mode)
				if err != nil {
					fail("%v", err)
				}
				clients[name] = c
			case "@connect":
				if len(f) != 2 {
					fail("usage: @connect <client>")
				}
				c := srv.Dial(t, f[1], 0)
				clients[f[1]] = c
				// Read past the banner, which ends with what may be typed.
				for {
					l, err := c.read(lineWait())
					if err != nil {
						fail("reading the banner: %v", err)
					}
					if strings.HasPrefix(l, `Type "connect`) || strings.HasSuffix(l, "leave.") {
						break
					}
				}
				_ = c.Sync()
				c.buf = nil
			case "@sync":
				if len(f) != 2 {
					fail("usage: @sync <client>")
				}
				if err := client(f[1], i).Sync(); err != nil {
					fail("%v", err)
				}
			case "@flush":
				if len(f) != 2 {
					fail("usage: @flush <client>")
				}
				c := client(f[1], i)
				if err := c.Sync(); err != nil {
					fail("%v", err)
				}
				c.buf = nil
			case "@hangup":
				if len(f) != 2 {
					fail("usage: @hangup <client>")
				}
				c := client(f[1], i)
				c.Hangup()
				c.player = ""
			default:
				fail("unknown step")
			}
			continue
		}
		name, rest, op := splitStep(step)
		if op == "" {
			fail("a step is <client>> <line>, <client>< <text>, <client><~ <regexp>, <client><. or <client><closed")
		}
		c := client(name, i)
		switch op {
		case ">", ">!":
			if err := c.Send(rest); err != nil {
				fail("%v", err)
			}
			// A line that logs in or out changes how the runner waits.
			lower := strings.ToLower(strings.TrimSpace(rest))
			switch {
			case op == ">!":
			case lower == "quit" && c.player != "":
				c.player = ""
			case strings.HasPrefix(lower, "connect ") && c.player == "":
				// Read up to the welcome, keeping the lines.
				for {
					l, err := c.read(lineWait())
					if err != nil {
						fail("%v", err)
					}
					c.buf = append(c.buf, l)
					if l == "*** Connected ***" {
						c.player = strings.Fields(rest)[1]
						break
					}
					if strings.HasPrefix(l, "Either") || strings.HasPrefix(l, "Usage") {
						break
					}
				}
			default:
				if err := c.Sync(); err != nil {
					fail("%v", err)
				}
			}
		case "<":
			l, err := c.Next()
			if err != nil {
				fail("expected %q: %v", rest, err)
			}
			if l != rest {
				fail("got  %q\n  want %q\n  (then %q)", l, rest, c.buf)
			}
		case "<*":
			for {
				l, err := c.Next()
				if err != nil {
					fail("expected a line %q: %v", rest, err)
				}
				if l == rest {
					break
				}
			}
		case "<~":
			re, err := regexp.Compile(rest)
			if err != nil {
				fail("%v", err)
			}
			l, err := c.Next()
			if err != nil {
				fail("expected a line matching %q: %v", rest, err)
			}
			if !re.MatchString(l) {
				fail("got %q, which does not match %q", l, rest)
			}
		case "<.":
			if err := c.Sync(); err != nil {
				fail("%v", err)
			}
			if len(c.buf) > 0 {
				fail("expected no more output, got %q", c.buf)
			}
		case "<closed":
			for {
				l, err := c.Next()
				if err == errClosed {
					break
				}
				if err != nil {
					fail("expected the connection to close: %v", err)
				}
				fail("expected the connection to close, got %q", l)
			}
		}
	}
}

// splitStep splits "fran> take lamp" into the client, the rest and the
// operator, which is one of ">", ">!", "<", "<~", "<*", "<." and "<closed".
func splitStep(step string) (name, rest, op string) {
	i := strings.IndexAny(step, "<>")
	if i <= 0 {
		return "", "", ""
	}
	name, tail := step[:i], step[i:]
	for _, o := range []string{"<closed", "<~", "<*", "<.", ">!", "<", ">"} {
		if strings.HasPrefix(tail, o) {
			rest = strings.TrimPrefix(tail[len(o):], " ")
			if o == "<." || o == "<closed" {
				if strings.TrimSpace(rest) != "" {
					return "", "", ""
				}
			}
			return name, rest, o
		}
	}
	return "", "", ""
}
