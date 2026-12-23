// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

// Package sshserver is the server's second listener for players, the SSH
// listener of design §9.2, "Connections" (plan M6b). It is the encrypted
// way in (§13.4): a player types "ssh fran@moo.example.net -p 2222", gives
// their password, and plays exactly as on telnet, because each SSH session
// runs through the same session code (internal/session) as a telnet
// connection does. This package decides only how a player logs in and how
// bytes on the wire become lines and text.
//
// The rules it follows, all from §9.2:
//
//   - Login is by password: the SSH user name is the player's name, found
//     as connect finds it, and the password is checked against the same
//     argon2id hash (session.Server.Authenticate). Public keys are left for
//     later, so the server offers only password authentication.
//   - A connection carries one interactive session (a shell), and nothing
//     else SSH can do is allowed: running commands (exec), subsystems such
//     as SFTP, port forwarding in either direction, agent forwarding and
//     X11 forwarding are all refused, so an SSH login grants nothing that a
//     telnet login does not.
//   - A client that asks for a pseudo-terminal gets line editing, echo and
//     history in the server (golang.org/x/term), and its window width, from
//     the pseudo-terminal request and every resize message, sets the wrap
//     width. A client that asks for none gets plain lines.
//   - The host key is an Ed25519 key made on first start and kept at
//     ssh_host_key (hostkey.go).
//   - The banner is shown at the start of every session.
//   - Open registration (create <name> <password>) happens only at the
//     telnet login prompt, because SSH has settled who is logging in before
//     the session starts.
package sshserver

import (
	"errors"
	"io"
	"log"
	"net"
	"strconv"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/fpl9000/nl-moo/internal/session"
	"github.com/fpl9000/nl-moo/internal/world"
)

// DefaultTimeout is how long a client has to finish the SSH handshake,
// including logging in, and then to ask for its shell, and how long one
// write to it may take.
const DefaultTimeout = 30 * time.Second

// serverVersion is the version string the server sends first, as every
// SSH server does. It names the program, not its version, which would only
// help an attacker match a server to its known bugs.
const serverVersion = "SSH-2.0-nl-moo"

// Options configure a Server.
type Options struct {
	// Sessions runs the session of each connection once its player has
	// logged in, and checks passwords. Required.
	Sessions *session.Server
	// HostKey is the server's host key (LoadOrCreateHostKey). Required.
	HostKey ssh.Signer
	// Log receives one line for each connection that fails before its
	// session starts. nil discards them. Passwords are never logged.
	Log *log.Logger
	// Timeout overrides DefaultTimeout, for tests.
	Timeout time.Duration
}

// Server accepts SSH connections and hands each logged-in player's session
// to the session server.
type Server struct {
	opt Options
	cfg *ssh.ServerConfig
	log *log.Logger

	mu        sync.Mutex
	listeners []net.Listener
	conns     map[net.Conn]bool // every open connection, for Close
	closed    bool
	wg        sync.WaitGroup // every connection's goroutines
}

// New returns a Server; Serve starts it listening.
func New(opt Options) (*Server, error) {
	if opt.Sessions == nil || opt.HostKey == nil {
		return nil, errors.New("sshserver: Options needs Sessions and a HostKey")
	}
	if opt.Timeout <= 0 {
		opt.Timeout = DefaultTimeout
	}
	lg := opt.Log
	if lg == nil {
		lg = log.New(io.Discard, "", 0)
	}
	s := &Server{opt: opt, log: lg, conns: map[net.Conn]bool{}}
	s.cfg = &ssh.ServerConfig{
		ServerVersion: serverVersion,
		// Only a password check is configured, so password is the only
		// method the server offers (§9.2, "SSH login is by password").
		PasswordCallback: s.checkPassword,
	}
	s.cfg.AddHostKey(opt.HostKey)
	return s, nil
}

// checkPassword is the SSH password check. The player it finds travels to
// the connection's handler in the connection's Permissions, as a number.
func (s *Server) checkPassword(md ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
	remote := md.RemoteAddr().String()
	if host, _, err := net.SplitHostPort(remote); err == nil {
		remote = host
	}
	p, ok := s.opt.Sessions.Authenticate(md.User(), string(pw), remote)
	if !ok {
		// The client asks again, as it would for any wrong password, and
		// is never told whether the name or the password was wrong.
		return nil, errors.New("wrong player name or password")
	}
	return &ssh.Permissions{Extensions: map[string]string{"player": strconv.FormatInt(int64(p), 10)}}, nil
}

// Serve accepts connections on ln until Close. It returns nil after Close,
// and otherwise the error that stopped it.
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
		nc, err := ln.Accept()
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
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			nc.Close()
			continue
		}
		s.conns[nc] = true
		s.wg.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.wg.Done()
			defer s.forget(nc)
			s.handle(nc)
		}()
	}
}

// Close stops listening, closes every connection, and waits for their
// goroutines to finish. A session that is running ends as if its player
// had hung up, so call the session server's Close first, which says
// goodbye to every player, telnet and SSH alike.
func (s *Server) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	for _, ln := range s.listeners {
		ln.Close()
	}
	for nc := range s.conns {
		nc.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

// forget removes a finished connection.
func (s *Server) forget(nc net.Conn) {
	s.mu.Lock()
	delete(s.conns, nc)
	s.mu.Unlock()
	nc.Close()
}

// handle runs one connection: the handshake and login, then its channels.
func (s *Server) handle(nc net.Conn) {
	// The deadline bounds the handshake and login, so a client that
	// connects and says nothing does not hold a connection forever.
	nc.SetDeadline(time.Now().Add(s.opt.Timeout))
	conn, chans, reqs, err := ssh.NewServerConn(nc, s.cfg)
	if err != nil {
		// Scanners and failed logins end here. The error never holds a
		// password.
		s.log.Printf("ssh %s: no login: %v", nc.RemoteAddr(), err)
		return
	}
	nc.SetDeadline(time.Time{})
	defer conn.Close()

	id, err := strconv.ParseInt(conn.Permissions.Extensions["player"], 10, 64)
	if err != nil {
		s.log.Printf("ssh %s: internal error: no player after login", nc.RemoteAddr())
		return
	}
	player := world.ObjID(id)

	// Global requests are refused: "tcpip-forward" is remote port
	// forwarding, the one global request a client sends in practice.
	// DiscardRequests answers every request with a failure.
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ssh.DiscardRequests(reqs)
	}()

	// A client that has logged in has as long again to ask for its shell;
	// otherwise, as with "ssh -N", which only forwards ports, the
	// connection would sit open doing nothing.
	noShell := time.AfterFunc(s.opt.Timeout, func() { conn.Close() })
	defer noShell.Stop()

	accepted := false
	for nch := range chans {
		if nch.ChannelType() != "session" {
			// "direct-tcpip" is local port forwarding; agent and X11
			// forwarding open channels of their own too.
			nch.Reject(ssh.Prohibited, "this server allows only an interactive session")
			continue
		}
		if accepted {
			nch.Reject(ssh.Prohibited, "this server allows one session per connection")
			continue
		}
		ch, chReqs, err := nch.Accept()
		if err != nil {
			return
		}
		accepted = true
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.runChannel(conn, ch, chReqs, player, noShell)
		}()
	}
	// chans is closed when the connection ends.
}

// ptyRequest is the payload of a "pty-req" request (RFC 4254, 6.2).
type ptyRequest struct {
	Term          string
	Columns, Rows uint32
	Width, Height uint32 // in pixels, unused
	Modes         string
}

// windowChange is the payload of a "window-change" request (RFC 4254, 6.7).
type windowChange struct {
	Columns, Rows uint32
	Width, Height uint32
}

// clampSize turns a reported terminal size into an int, treating an
// absurd one as unknown (0).
func clampSize(n uint32) int {
	if n > 10000 {
		return 0
	}
	return int(n)
}

// runChannel answers the requests on a session channel until the client
// asks for a shell, then runs the player's session, still answering
// resize messages and refusing everything else.
func (s *Server) runChannel(conn *ssh.ServerConn, ch ssh.Channel, reqs <-chan *ssh.Request, player world.ObjID, noShell *time.Timer) {
	var (
		pty           bool
		width, height int
		t             *transport // set once the shell has started
	)
	for req := range reqs {
		ok := false
		switch req.Type {
		case "pty-req":
			var p ptyRequest
			if t == nil && ssh.Unmarshal(req.Payload, &p) == nil {
				pty, width, height, ok = true, clampSize(p.Columns), clampSize(p.Rows), true
			}
		case "window-change":
			var wc windowChange
			if ssh.Unmarshal(req.Payload, &wc) == nil {
				if t != nil {
					t.resize(clampSize(wc.Columns), clampSize(wc.Rows))
				} else {
					width, height = clampSize(wc.Columns), clampSize(wc.Rows)
				}
				ok = true
			}
		case "shell":
			if t == nil {
				noShell.Stop()
				t = newTransport(conn, ch, pty, width, height, s.opt.Timeout)
				ok = true
				s.wg.Add(1)
				go func(t *transport) {
					defer s.wg.Done()
					// Returns when the session ends, having closed t,
					// which closes the connection and so ends this loop.
					s.opt.Sessions.ServeTransport(t, player)
				}(t)
			}
		default:
			// "exec" (running a command), "subsystem" (such as SFTP),
			// "auth-agent-req@openssh.com" (agent forwarding),
			// "x11-req", "env", "signal" and anything else: refused.
		}
		if req.WantReply {
			req.Reply(ok, nil)
		}
	}
	if t == nil {
		// The channel ended, or was refused everything, before a shell.
		ch.Close()
		conn.Close()
	}
}
