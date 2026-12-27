// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

// Package testkit holds what tests across the repository share (plan
// section 2): for now, a whole server started in-process for tests, and the
// session-transcript runner of plan M6, which connects simulated players to
// it and replays a script of what they type and what they should read,
// over telnet or, since M6b, over SSH (ssh.go). Since M8 it also holds the
// interpreter test doubles of plan section 4: the scripted interpreter and a
// fake clock (interp.go), and the replaying interpreter with its cassettes
// (cassette.go).
package testkit

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/fpl9000/nl-moo/internal/bootstrap"
	"github.com/fpl9000/nl-moo/internal/bus"
	"github.com/fpl9000/nl-moo/internal/config"
	"github.com/fpl9000/nl-moo/internal/contract"
	"github.com/fpl9000/nl-moo/internal/engine"
	"github.com/fpl9000/nl-moo/internal/exec"
	"github.com/fpl9000/nl-moo/internal/session"
	"github.com/fpl9000/nl-moo/internal/sshserver"
	"github.com/fpl9000/nl-moo/internal/store"
	"github.com/fpl9000/nl-moo/internal/world"
)

// WizardPassword is the password of Wizard (#2) in a test server.
const WizardPassword = "wizpass"

// FakeHash stands in for argon2id in tests, which would cost 64 MiB and a
// noticeable fraction of a second per password. It is not a hash at all,
// which is fine for a server that lives for one test and lets a test look
// for the password in the logs.
func FakeHash(pw string) (string, error) { return "plain$" + pw, nil }

// FakeVerify checks a password against FakeHash.
func FakeVerify(pw, hash string) (bool, error) { return hash == "plain$"+pw, nil }

// Server is a whole NL-MOO server running in the test's process, over an
// in-memory SQLite database, listening for telnet and for SSH on random
// ports of 127.0.0.1.
type Server struct {
	Addr     string     // the telnet listener's address
	SSHAddr  string     // the SSH listener's address
	HostKey  ssh.Signer // the SSH listener's host key, made for this server
	Sessions *session.Server
	Engine   *engine.Engine
	Store    *RecordingStore
	Demo     bootstrap.Demo
	// NL is the orchestrator that runs the server's natural-language
	// methods.
	NL  *exec.Orchestrator
	srv *session.Server

	mu       sync.Mutex
	nextGen  int // for generated passwords
	shutdown func()
}

// Options adjust StartServer.
type Options struct {
	// Config, if not nil, edits the configuration before the server starts.
	Config func(c *config.Config)
	// NoDemo leaves out bootstrap.AddDemo's second room, exits, lamp and
	// chest.
	NoDemo bool
	// Now, if set, is the server's clock.
	Now func() time.Time
	// SSHTimeout, if set, is the SSH listener's timeout for a handshake,
	// for asking for a shell and for one write (sshserver.Options).
	SSHTimeout time.Duration
	// Interp, if set, interprets natural-language methods (M9), such as a
	// Scripted interpreter or a replay Cassette. nil runs every NL method
	// as a server with no API key does: its fallback rule, if any.
	Interp exec.Interpreter
	// NLTimeout, if set, replaces the orchestrator's 30-second timeout for
	// one inference; a negative value means no limit.
	NLTimeout time.Duration
}

// StartServer starts a server for the test and stops it when the test ends.
// The world is the bootstrap world, with the demo objects unless NoDemo is
// set, and Wizard's password is WizardPassword.
func StartServer(t testing.TB, opt Options) *Server {
	t.Helper()
	ctx := context.Background()
	w, err := bootstrap.Build("plain$"+WizardPassword, contract.DefaultQuota)
	if err != nil {
		t.Fatal(err)
	}
	var demo bootstrap.Demo
	if !opt.NoDemo {
		if demo, err = bootstrap.AddDemo(w); err != nil {
			t.Fatal(err)
		}
	}
	sq, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tx := w.Delta(nil)
	tx.SavedBy = bootstrap.FirstPlayer
	tx.Time = time.Now()
	if err := sq.Commit(ctx, &tx); err != nil {
		t.Fatal(err)
	}
	st := &RecordingStore{Store: sq}
	b := bus.New()
	eng, err := engine.Start(w, engine.Config{Store: st, Publish: b.Publish, CheckInvariants: true})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.TelnetListen = "127.0.0.1:0"
	if opt.Config != nil {
		opt.Config(&cfg)
	}
	s := &Server{Engine: eng, Store: st, Demo: demo}
	s.NL = &exec.Orchestrator{Engine: eng, Store: st, Interp: opt.Interp, Timeout: opt.NLTimeout}
	srv, err := session.NewServer(session.Options{
		Engine: eng, Store: st, Bus: b, Config: cfg, Log: nil, NL: s.NL,
		Hash: FakeHash, Verify: FakeVerify, Now: opt.Now,
		Generate: func() (string, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.nextGen++
			return "generated" + strconv.Itoa(s.nextGen), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", cfg.TelnetListen)
	if err != nil {
		t.Fatal(err)
	}
	s.Addr, s.srv, s.Sessions = ln.Addr().String(), srv, srv
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.Serve(ln)
	}()

	// The SSH listener, always on in tests, with a host key made in
	// memory, since a test server has nowhere to keep one.
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if s.HostKey, err = ssh.NewSignerFromKey(priv); err != nil {
		t.Fatal(err)
	}
	sshSrv, err := sshserver.New(sshserver.Options{Sessions: srv, HostKey: s.HostKey, Timeout: opt.SSHTimeout})
	if err != nil {
		t.Fatal(err)
	}
	sshLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.SSHAddr = sshLn.Addr().String()
	sshDone := make(chan struct{})
	go func() {
		defer close(sshDone)
		sshSrv.Serve(sshLn)
	}()

	var once sync.Once
	s.shutdown = func() {
		once.Do(func() {
			srv.Close()
			<-done
			sshSrv.Close()
			<-sshDone
			eng.Close()
			sq.Close()
		})
	}
	t.Cleanup(s.shutdown)
	return s
}

// Close stops the server early; the test's cleanup would otherwise.
func (s *Server) Close() { s.shutdown() }

// World returns the server's current world.
func (s *Server) World() *world.World { return s.Engine.Snapshot().World }

// MakePlayer creates a player directly, as @make-player would, with the
// Wizard or Programmer flag when asked, and returns its number.
func (s *Server) MakePlayer(t testing.TB, name, password string, flags world.ObjFlags) world.ObjID {
	t.Helper()
	var id world.ObjID
	_, err := s.Engine.Do(context.Background(), func(w *world.World) (engine.Change, error) {
		var err error
		if id, err = session.NewPlayer(w, name, "plain$"+password, contract.DefaultQuota); err != nil {
			return engine.Change{}, err
		}
		if flags != 0 {
			o, _ := w.Object(id)
			if err := w.SetFlags(id, o.Flags|flags); err != nil {
				return engine.Change{}, err
			}
		}
		return engine.Change{SavedBy: bootstrap.FirstPlayer}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// Do runs a change to the world directly, for a test's setup.
func (s *Server) Do(t testing.TB, fn func(w *world.World) error) {
	t.Helper()
	_, err := s.Engine.Do(context.Background(), func(w *world.World) (engine.Change, error) {
		return engine.Change{SavedBy: bootstrap.FirstPlayer}, fn(w)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// RecordingStore is a store that also keeps every executions row written
// through it, so that a test can search them (the store itself can only
// read one back by ID), and every transaction it committed, so that a test
// can see who saved a method version.
type RecordingStore struct {
	store.Store
	mu      sync.Mutex
	recs    []store.Execution
	commits []*world.CommittedTx
}

// Commit records tx and writes it.
func (r *RecordingStore) Commit(ctx context.Context, tx *world.CommittedTx) error {
	if err := r.Store.Commit(ctx, tx); err != nil {
		return err
	}
	r.mu.Lock()
	r.commits = append(r.commits, tx)
	r.mu.Unlock()
	return nil
}

// Commits returns the transactions committed so far, in order.
func (r *RecordingStore) Commits() []*world.CommittedTx {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*world.CommittedTx(nil), r.commits...)
}

// AppendExecution records rec and writes it.
func (r *RecordingStore) AppendExecution(ctx context.Context, rec store.Execution) error {
	r.mu.Lock()
	r.recs = append(r.recs, rec)
	r.mu.Unlock()
	return r.Store.AppendExecution(ctx, rec)
}

// Executions returns the rows written so far.
func (r *RecordingStore) Executions() []store.Execution {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]store.Execution(nil), r.recs...)
}

// AllEvents returns every event in the store's log, in order.
func (s *Server) AllEvents(t testing.TB) []world.Event {
	t.Helper()
	var out []world.Event
	after := int64(0)
	for {
		evs, err := s.Store.EventsSince(context.Background(), after, 500)
		if err != nil {
			t.Fatal(err)
		}
		if len(evs) == 0 {
			return out
		}
		out = append(out, evs...)
		after = evs[len(evs)-1].Seq
	}
}

// EventsText renders events as one line each, "kind room recipient
// payload", for searching and for failure messages.
func EventsText(evs []world.Event) string {
	var b strings.Builder
	for _, e := range evs {
		b.WriteString(e.Kind + " " + e.Room.String() + " " + e.Recipient.String() + " " + string(e.Payload) + "\n")
	}
	return b.String()
}

// EventText returns an event's "text" payload field, or "".
func EventText(e world.Event) string {
	var p struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(e.Payload, &p)
	return p.Text
}

// errClosed reports a client whose connection has ended.
var errClosed = errors.New("the connection is closed")
