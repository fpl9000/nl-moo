// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

// Package session is the command layer of design §9: the telnet listener,
// the sessions of both listeners (the SSH listener, internal/sshserver,
// hands its connections here through a Transport), login, the built-in
// commands, the parser's dispatch of typed lines to
// methods, and the rendering of events as text for each connected player.
// It is the only code that knows about terminals (§9.2); everything inward
// deals in structured events.
//
// One goroutine reads each connection and another runs its session (§9.2,
// "One goroutine per connection"). Every change to the world, and every
// match of a name in a typed line, happens on the engine's writer
// goroutine (engine.Do and engine.Dispatch), so a command sees the world as
// it is when it runs (§9.1, "When names are matched").
package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"sort"
	"sync"
	"time"

	"github.com/fpl9000/nl-moo/internal/bus"
	"github.com/fpl9000/nl-moo/internal/config"
	"github.com/fpl9000/nl-moo/internal/engine"
	"github.com/fpl9000/nl-moo/internal/exec"
	"github.com/fpl9000/nl-moo/internal/password"
	"github.com/fpl9000/nl-moo/internal/store"
	"github.com/fpl9000/nl-moo/internal/world"
)

// Options configure a Server. Engine, Store and Bus are required; the
// engine must publish to the bus (engine.Config.Publish = Bus.Publish).
type Options struct {
	Engine *engine.Engine
	Store  store.Store
	Bus    *bus.Bus
	Config config.Config
	// Log receives one line for each connection, login and logout, and for
	// each internal error. Typed lines are never logged, because a line
	// may hold a password. nil discards everything.
	Log *log.Logger
	// Hash, Verify and Generate default to internal/password's functions.
	// Tests replace Hash and Verify with cheap ones, since argon2id is
	// deliberately slow.
	Hash     func(pw string) (string, error)
	Verify   func(pw, hash string) (bool, error)
	Generate func() (string, error)
	// Now is the clock, time.Now by default.
	Now func() time.Time
	// NL runs the natural-language methods that typed commands reach (M9).
	// nil means none run: the player reads the object's fizzle_msg, as
	// before M9.
	NL *exec.Orchestrator
}

// Server accepts telnet connections and runs a session for each, and runs
// the sessions of connections that the SSH listener accepts
// (ServeTransport).
type Server struct {
	opt Options
	log *log.Logger

	// connMu makes logins and logouts happen one at a time, so that a
	// player who reconnects at once never sees their logout land after
	// their new login. It is taken before mu, never after it.
	connMu sync.Mutex

	mu        sync.Mutex
	sessions  map[world.ObjID]*Session // the session of each connected player
	conns     map[*Session]bool        // every open connection, logged in or not
	listeners []net.Listener
	closed    bool
	created   map[string][]time.Time // open registrations by network address, for the rate limit
	wg        sync.WaitGroup

	// nlCtx is the context of NL invocations in flight, which Close
	// cancels, so that the server does not wait out a slow inference.
	nlCtx    context.Context
	nlCancel context.CancelFunc
}

// NewServer returns a server; Serve starts it listening.
func NewServer(opt Options) (*Server, error) {
	if opt.Engine == nil || opt.Store == nil || opt.Bus == nil {
		return nil, errors.New("session: Options needs an Engine, a Store and a Bus")
	}
	if opt.Hash == nil {
		opt.Hash = password.Hash
	}
	if opt.Verify == nil {
		opt.Verify = password.Verify
	}
	if opt.Generate == nil {
		opt.Generate = password.Generate
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	lg := opt.Log
	if lg == nil {
		lg = log.New(io.Discard, "", 0)
	}
	nlCtx, nlCancel := context.WithCancel(context.Background())
	return &Server{
		opt: opt, log: lg,
		sessions: map[world.ObjID]*Session{},
		conns:    map[*Session]bool{},
		created:  map[string][]time.Time{},
		nlCtx:    nlCtx, nlCancel: nlCancel,
	}, nil
}

// Serve accepts connections on ln until Close, running a session for each.
// It returns nil after Close, and otherwise the error that stopped it.
func (s *Server) Serve(ln net.Listener) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		ln.Close()
		return nil
	}
	s.listeners = append(s.listeners, ln)
	s.mu.Unlock()
	for {
		conn, err := ln.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				time.Sleep(10 * time.Millisecond)
				continue
			}
			return err
		}
		sess := newSession(s, newTelnetTransport(conn), world.Nothing)
		if !s.track(sess) {
			conn.Close()
			continue
		}
		go func() {
			defer s.wg.Done()
			sess.run()
		}()
	}
}

// trackNL records an NL invocation as in flight, so that Close waits for
// it to finish before the engine closes. It returns false once the server
// is closed; otherwise the caller must call s.wg.Done when it has finished.
func (s *Server) trackNL() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.wg.Add(1)
	return true
}

// track records a new session as open, so that Close ends it and waits
// for it. It returns false, recording nothing, once the server is closed;
// otherwise the caller must call s.wg.Done when the session has finished.
func (s *Server) track(sess *Session) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.conns[sess] = true
	s.wg.Add(1)
	return true
}

// ServeTransport runs a session over a connection that another listener
// accepted and whose player it has already authenticated, which is what
// the SSH listener (internal/sshserver) does after checking a password
// with Authenticate (§9.2, "SSH login is by password"). The session shows
// the banner, connects player at once, with every rule of a telnet
// connect (one session per player, the notices, the missed diagnostics),
// and then runs exactly as a telnet session does. ServeTransport returns
// when the session has ended, having closed t; it closes t at once if the
// server is closed.
func (s *Server) ServeTransport(t Transport, player world.ObjID) {
	sess := newSession(s, t, player)
	if !s.track(sess) {
		t.Close()
		return
	}
	defer s.wg.Done()
	sess.run()
}

// Close stops listening, ends every session as if its player had quit (so
// each is announced and sent home), and waits for them to finish. It does
// not close the engine or the store.
func (s *Server) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.nlCancel()
	for _, ln := range s.listeners {
		ln.Close()
	}
	var all []*Session
	for sess := range s.conns {
		all = append(all, sess)
	}
	s.mu.Unlock()
	for _, sess := range all {
		sess.writeDirect("*** The server is shutting down. ***")
		sess.close()
	}
	s.wg.Wait()
}

// ctx is the context of engine requests. The engine finishes a request it
// has started whatever the context says, so a plain background context is
// right: a session that hangs up must not leave a command half done.
func (s *Server) ctx() context.Context { return context.Background() }

// forget removes a finished connection.
func (s *Server) forget(sess *Session) {
	s.mu.Lock()
	delete(s.conns, sess)
	s.mu.Unlock()
}

// connected reports whether player has a session.
func (s *Server) connected(player world.ObjID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[player] != nil
}

// whoEntry is one connected player, for who.
type whoEntry struct {
	player    world.ObjID
	since     time.Time
	lastInput time.Time
}

// who lists the connected players.
func (s *Server) who() []whoEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []whoEntry
	for p, sess := range s.sessions {
		since, last := sess.times()
		out = append(out, whoEntry{player: p, since: since, lastInput: last})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].player < out[j].player })
	return out
}

// allowRegistration applies the per-address rate limit of open
// registration (§9.2, "Open registration"): at most
// registration_rate_limit creations from one network address in an hour.
// It records the creation when it allows one.
func (s *Server) allowRegistration(addr string) bool {
	limit := s.opt.Config.RegistrationRateLimit
	now := s.opt.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	var recent []time.Time
	for _, t := range s.created[addr] {
		if now.Sub(t) < time.Hour {
			recent = append(recent, t)
		}
	}
	if limit > 0 && len(recent) >= limit {
		s.created[addr] = recent
		return false
	}
	s.created[addr] = append(recent, now)
	return true
}

// errorText is what a player reads when the server itself failed, such as
// a store that could not write. The details go to the log.
const errorText = "Something went wrong in the server, and nothing was changed. The operator's log has the details."

// fail logs an internal error and tells the player.
func (s *Server) fail(sess *Session, what string, err error) {
	s.log.Printf("session %s: %s: %v", sess.remote, what, err)
	sess.tell(errorText)
}

// sprintf is fmt.Sprintf, named so the built-ins read plainly.
var sprintf = fmt.Sprintf
