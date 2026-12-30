// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package session

import (
	"encoding/json"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/fpl9000/nl-moo/internal/bus"
	"github.com/fpl9000/nl-moo/internal/engine"
	"github.com/fpl9000/nl-moo/internal/exec"
	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/parser"
	"github.com/fpl9000/nl-moo/internal/world"
)

// Event kinds the session layer writes (§10, item 1). The others come from
// internal/engine.
const (
	EventConnected    = "connected"
	EventDisconnected = "disconnected"
	EventFlagSet      = "flag_set"
)

// defaultWidth is the wrap width with no report from the client and no
// @option width= (§9.2, "Window size sets the default wrap width").
const defaultWidth = 80

// Session is one connection, before and after its player connects, over
// either listener (§9.2, "Connections").
type Session struct {
	srv    *Server
	t      Transport
	remote string // the client's network address, without the port

	// preauth is the player an SSH login has already authenticated, who is
	// connected without a connect line; Nothing for telnet (§9.2, "SSH
	// login is by password").
	preauth world.ObjID

	mu            sync.Mutex
	player        world.ObjID // Nothing until connected
	queue         *bus.Queue
	replaced      bool // another connection took over the player (§9.2)
	connectedAt   time.Time
	lastInput     time.Time
	reportedWidth int // the width the client reported (NAWS or SSH), 0 if none
	optWidth      int // the width set with @option width=, 0 if none
	colour        bool

	// pending is a disambiguation prompt waiting for an answer (§9.1, step
	// 4). Only the session goroutine touches it.
	pending *parser.Pending

	// collecting, when set, takes the lines typed after a command that
	// reads more than one line, such as @program/raw (program.go). Like
	// pending, only the session loop's goroutine uses it.
	collecting *collector

	// busy is set while a natural-language method the player started is
	// running (M9). The session goroutine then reads no new lines, so a
	// command typed meanwhile waits its turn, but it keeps delivering
	// output, so the player still sees what others do. nlDone receives
	// when the run ends. Only the session goroutine touches busy.
	busy   bool
	nlDone chan struct{}

	done      chan struct{} // closed by close
	closeOnce sync.Once
}

func newSession(srv *Server, t Transport, preauth world.ObjID) *Session {
	remote := t.RemoteAddr().String()
	if host, _, err := net.SplitHostPort(remote); err == nil {
		remote = host
	}
	return &Session{srv: srv, t: t, remote: remote, preauth: preauth, player: world.Nothing, done: make(chan struct{}),
		nlDone: make(chan struct{}, 1)}
}

// close ends the session: its connection closes, which ends its reader, and
// its loop stops.
func (s *Session) close() {
	s.closeOnce.Do(func() {
		close(s.done)
		s.t.Close()
	})
}

// replace is called on a session whose player has connected again
// elsewhere: it reads "Connected from elsewhere." and is closed, without
// the notices or the trip home of a real disconnection (§9.2, "One session
// per player").
func (s *Session) replace() {
	s.mu.Lock()
	s.replaced = true
	s.mu.Unlock()
	s.writeDirect("Connected from elsewhere.")
	s.close()
}

// times returns when the player connected and last typed something.
func (s *Session) times() (connected, lastInput time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connectedAt, s.lastInput
}

// width is the session's wrap width: @option width= wins, then the
// client's report, then 80 columns.
func (s *Session) width() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.optWidth > 0:
		return s.optWidth
	case s.reportedWidth > 0:
		return s.reportedWidth
	}
	return defaultWidth
}

// setReportedWidth records a window width the client reported (§9.2,
// "Window size sets the default wrap width"); 0, an unknown width, is
// ignored.
func (s *Session) setReportedWidth(w int) {
	if w <= 0 {
		return
	}
	s.mu.Lock()
	s.reportedWidth = w
	s.mu.Unlock()
}

// writeDirect writes text straight to the connection, wrapped; the
// transport ends its lines as the client needs. It is for text that belongs
// to this connection rather than to the player: everything before login,
// and the last words of a session. A failed write closes the session.
func (s *Session) writeDirect(text string) {
	if err := s.t.WriteText(wrap(text, s.width()) + "\n"); err != nil {
		go s.close()
	}
}

// tell sends a line to the session's player through the player's queue, so
// that a session that replaces this one gets it too, or straight to the
// connection before login. Nothing told is logged.
func (s *Session) tell(text string) {
	s.mu.Lock()
	p := s.player
	s.mu.Unlock()
	if p == world.Nothing {
		s.writeDirect(text)
		return
	}
	s.srv.opt.Bus.Tell(p, text)
}

// run is the session goroutine.
func (s *Session) run() {
	defer s.srv.forget(s)
	defer s.close()
	s.srv.log.Printf("connection from %s", s.remote)

	s.t.Start(s.setReportedWidth)
	lines := make(chan string, 16)
	go s.read(lines)

	if s.preauth != world.Nothing {
		// An SSH login: the listener has checked the password, so the
		// session shows the banner, without the login prompt's list of
		// commands, and connects the player at once (§9.2, "Banners
		// appear on both").
		s.writeDirect(s.srv.bannerText())
		if !s.srv.loginPreauth(s, s.preauth) {
			return
		}
	} else {
		s.writeDirect(s.srv.banner())
	}

	// Before login: only connect, create, quit and help (§9.3).
	for s.currentPlayer() == world.Nothing {
		select {
		case <-s.done:
			return
		case line, ok := <-lines:
			if !ok {
				return
			}
			if s.atLogin(line) {
				return // quit
			}
		}
	}

	s.mu.Lock()
	q := s.queue
	s.mu.Unlock()
	defer s.srv.logout(s)
	for {
		in := lines
		if s.busy {
			in = nil // no new command until the NL method has finished
		}
		select {
		case <-s.done:
			return
		case <-s.nlDone:
			s.busy = false
		case line, ok := <-in:
			if !ok {
				return
			}
			// Output already queued goes out before the next line is
			// handled, so a client that types ahead, such as a script
			// piped into "ssh -T", reads each command's output before
			// the next one's, and loses none of it to a quit.
			s.drain(q)
			if s.command(line) {
				// quit: disconnect first, so that by the time the
				// client reads the goodbye the player has gone home
				// and last_seen is written.
				s.drain(q)
				s.srv.logout(s)
				s.writeDirect("*** Disconnected ***")
				return
			}
		case d := <-q.C:
			s.deliver(d, q)
		}
	}
}

// read is the reader goroutine: it takes lines from the transport and
// passes them to the session goroutine, closing lines at the end of the
// connection.
func (s *Session) read(lines chan<- string) {
	defer close(lines)
	for {
		l, err := s.t.ReadLine()
		if err != nil {
			return
		}
		select {
		case lines <- l:
		case <-s.done:
			return
		}
	}
}

// currentPlayer is the connected player, or Nothing.
func (s *Session) currentPlayer() world.ObjID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.player
}

// drain writes every delivery waiting in the player's queue, without
// waiting for more.
func (s *Session) drain(q *bus.Queue) {
	for {
		select {
		case d := <-q.C:
			s.deliver(d, q)
		default:
			return
		}
	}
}

// deliver writes one delivery from the player's queue.
func (s *Session) deliver(d bus.Delivery, q *bus.Queue) {
	if n := q.TakeDropped(); n > 0 {
		s.writeDirect(sprintf("[%d lines of output were lost because they arrived faster than they could be sent.]", n))
	}
	text := d.Text
	if d.Event != nil && d.Event.Kind == engine.EventDiagnostic {
		text = "[diagnostic] " + text
	}
	if strings.TrimSpace(text) == "" {
		return // a data event, such as moved, which no telnet player reads as text (§10)
	}
	s.writeDirect(text)
}

// touch records input, for who's idle time.
func (s *Session) touch() {
	now := s.srv.opt.Now()
	s.mu.Lock()
	s.lastInput = now
	s.mu.Unlock()
}

// command handles one line from a connected player. It returns true when
// the player quits.
func (s *Session) command(line string) bool {
	s.touch()
	if s.collect(line) {
		return false
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return false
	}
	// Built-in commands come first (§9.1): the first word, without regard
	// to case, against the built-ins' names. A built-in handles the line
	// even when it rejects its arguments, and the line never reaches a
	// method.
	first, rest, _ := strings.Cut(line, " ")
	if b, ok := builtins[strings.ToLower(first)]; ok {
		s.pending = nil
		return b(s, strings.TrimSpace(rest))
	}
	s.runLine(line)
	return false
}

// runLine runs a line through the parser and, when it finds a method, the
// method, in one step on the writer goroutine (engine.Dispatch). A line
// that answers a disambiguation prompt is matched as an answer first.
func (s *Session) runLine(line string) {
	p := s.currentPlayer()
	pending := s.pending
	s.pending = nil
	var pr parser.Result
	before := world.Nothing // where the player was when the command ran
	res, err := s.srv.opt.Engine.Dispatch(s.srv.ctx(), func(w *world.World) *engine.InvokeRequest {
		if o, ok := w.Object(p); ok {
			before = o.Location
		}
		ok := false
		if pending != nil {
			pr, ok = parser.Answer(w, p, pending, line)
		}
		if !ok {
			pr = parser.Parse(w, p, line)
		}
		if pr.Cmd == nil {
			return nil
		}
		c := pr.Cmd
		args := map[string]json.RawMessage{}
		for k, v := range c.Args {
			b, _ := json.Marshal(v)
			args[k] = b
		}
		return &engine.InvokeRequest{
			This: c.This, Definer: c.Definer, Method: c.Method, Caller: p,
			Dobj: c.Dobj, Iobj: c.Iobj, Prep: c.Prep, Args: args, Typed: true, Actor: p,
		}
	})
	if err != nil {
		s.srv.fail(s, "running a command", err)
		return
	}
	if res == nil {
		switch {
		case pr.Ask != nil:
			s.pending = pr.Ask
			s.tell(pr.Prompt)
		case pr.Reply != "":
			s.tell(pr.Reply)
		}
		return
	}
	if res.Status == mech.Done && line != "look" {
		// A command that moved the player, such as walking through an
		// exit, is followed by a look at where they are now, as in
		// LambdaCore, whose rooms showed themselves to whoever entered
		// (decided Dec 22, 2026). The method narrates the move to others;
		// this is the mover's own view, so the engine still narrates
		// nothing (§10).
		if o, ok := res.Snapshot.World.Object(p); ok && o.Location != before && o.Location != world.Nothing {
			s.runLine("look")
		}
	}
	if res.Status == mech.NeedsInference {
		// The method is natural-language: the orchestrator runs it, off
		// this goroutine, after the beat (M9).
		if s.srv.opt.NL == nil {
			s.tell(mech.RenderFizzle(res.Snapshot.World, pr.Cmd.This, p))
			return
		}
		c := pr.Cmd
		args := map[string]json.RawMessage{}
		for k, v := range c.Args {
			b, _ := json.Marshal(v)
			args[k] = b
		}
		s.tell(beat(res.Snapshot.World, c))
		// The run starts from the snapshot the parser matched against, not
		// whatever is published when its goroutine gets going, so that a
		// commit in between is caught by the read set's freshness check
		// (issue #95).
		s.startNL(exec.Request{This: c.This, Definer: c.Definer, Method: c.Method, Caller: p,
			Dobj: c.Dobj, Iobj: c.Iobj, Prep: c.Prep, Args: args, Typed: true, Actor: p,
			Snapshot: res.Snapshot})
	}
}

// startNL runs a natural-language method in a goroutine of its own and
// marks the session busy until it ends, so that the player's next command
// waits for it while output keeps flowing (§9.2, "Latency needs
// narrating"). The method's prose, or its fizzle, reaches the player as
// events, like any other command's.
func (s *Session) startNL(req exec.Request) {
	if !s.srv.trackNL() {
		return // the server is shutting down
	}
	s.busy = true
	go func() {
		defer s.srv.wg.Done()
		defer func() { s.nlDone <- struct{}{} }()
		if _, err := s.srv.opt.NL.Run(s.srv.nlCtx, req); err != nil && s.srv.nlCtx.Err() == nil {
			s.srv.fail(s, "running a natural-language method", err)
		}
	}()
}

// beat is the immediate deterministic line a player reads when their
// command starts an inference, such as "You rub the brass lamp..." (§9.2,
// "Latency needs narrating"; §16, step 2). It is built from the command's
// own words and the objects it matched, with no inference: the verb as
// typed, then the direct object, then the preposition and the indirect
// object, each object named as {the(...)} names it.
func beat(w *world.World, c *parser.Command) string {
	phrase := func(id world.ObjID, typed string) string {
		if id != world.Nothing {
			if t := mech.RenderThe(w, id); t != "" {
				return t
			}
		}
		return typed
	}
	words := []string{"You", strings.ToLower(c.Args["verb"])}
	if d := phrase(c.Dobj, c.Args["dobjstr"]); d != "" {
		words = append(words, d)
	}
	if prep := c.Args["prepstr"]; prep != "" {
		words = append(words, prep)
		if i := phrase(c.Iobj, c.Args["iobjstr"]); i != "" {
			words = append(words, i)
		}
	}
	return strings.Join(words, " ") + "..."
}

// atLogin handles a line typed before login: connect, create, quit and
// help, and nothing else (§9.3, "Built-ins without @"). It returns true on
// quit.
func (s *Session) atLogin(line string) bool {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return false
	}
	switch strings.ToLower(fields[0]) {
	case "connect":
		if len(fields) != 3 {
			s.writeDirect("Usage: connect <name> <password>")
			return false
		}
		s.connect(fields[1], fields[2])
	case "create":
		if !s.srv.opt.Config.OpenRegistration {
			s.writeDirect("You cannot create a player here. Ask a wizard to make one for you.")
			return false
		}
		if len(fields) != 3 {
			s.writeDirect("Usage: create <name> <password>")
			return false
		}
		s.create(fields[1], fields[2])
	case "quit":
		s.writeDirect("*** Disconnected ***")
		return true
	case "help":
		s.writeDirect(helpText(strings.Join(fields[1:], " ")))
	default:
		s.writeDirect(s.srv.loginCommands())
	}
	return false
}

// badLogin is LambdaMOO's reply to a failed connect, which does not say
// whether the name or the password was wrong.
const badLogin = "Either that player does not exist, or has a different password."

// connect handles "connect <name> <password>".
func (s *Session) connect(name, pw string) {
	p, ok := s.srv.Authenticate(name, pw, s.remote)
	if !ok {
		s.writeDirect(badLogin)
		return
	}
	s.srv.login(s, p)
}

// create handles "create <name> <password>" with open registration on.
func (s *Session) create(name, pw string) {
	if why := CheckPlayerName(s.srv.opt.Engine.Snapshot().World, name); why != "" {
		s.writeDirect(why)
		return
	}
	if !s.srv.allowRegistration(s.remote) {
		s.writeDirect("Too many players were made from your address in the last hour. Try again later.")
		return
	}
	hash, err := s.srv.opt.Hash(pw)
	if err != nil {
		s.srv.fail(s, "hashing a password", err)
		return
	}
	var id world.ObjID
	why := ""
	_, err = s.srv.opt.Engine.Do(s.srv.ctx(), func(w *world.World) (engine.Change, error) {
		if why = CheckPlayerName(w, name); why != "" {
			return engine.Change{}, nil
		}
		var err error
		if id, err = NewPlayer(w, name, hash, s.srv.opt.Config.DefaultQuota); err != nil {
			return engine.Change{}, err
		}
		return engine.Change{Events: []world.Event{createdEvent(id, w, id)}, SavedBy: id}, nil
	})
	switch {
	case err != nil:
		s.srv.fail(s, "creating a player", err)
	case why != "":
		s.writeDirect(why)
	default:
		s.srv.log.Printf("session %s: created player %s (%v) by open registration", s.remote, name, id)
		s.srv.login(s, id)
	}
}

// createdEvent is the object_created event of a new player (§10, item 1),
// with no audience, as for every new object (M4's choice).
func createdEvent(id world.ObjID, w *world.World, actor world.ObjID) world.Event {
	o, _ := w.Object(id)
	b, _ := json.Marshal(map[string]any{
		"object": id.String(), "parent": o.Parent.String(), "owner": o.Owner.String(), "name": o.Name,
	})
	return world.Event{Kind: engine.EventObjectCreated, Actor: actor, Room: world.Nothing, Recipient: world.Nothing, Payload: b}
}

// noticeEvent is an engine notice in a room (§10, item 4), such as "Fran
// has connected.", heard by everyone there but exclude.
func noticeEvent(kind string, w *world.World, player, room world.ObjID, tmpl string, exclude ...world.ObjID) world.Event {
	ex := []string{}
	for _, x := range exclude {
		ex = append(ex, x.String())
	}
	b, _ := json.Marshal(map[string]any{
		"text": mech.RenderNotice(w, tmpl, player, world.Nothing), "exclude": ex, "personal": []string{},
		"player": player.String(),
	})
	return world.Event{Kind: kind, Actor: player, Room: room, Recipient: world.Nothing, Payload: b}
}
