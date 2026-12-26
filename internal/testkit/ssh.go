// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package testkit

// This file is the SSH mode of the session-transcript runner (plan M6b):
// simulated players who log in over the server's SSH listener with the
// golang.org/x/crypto/ssh client package, so that every transcript written
// for telnet runs over SSH unchanged.

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/fpl9000/nl-moo/internal/telnet"
)

// Mode is how a transcript's @login clients connect.
type Mode int

const (
	// Telnet clients connect over telnet and type connect.
	Telnet Mode = iota
	// SSH clients log in over SSH and ask for no pseudo-terminal, as
	// "ssh -T" does: plain lines, no echo.
	SSH
	// SSHPTY clients log in over SSH with an 80-column pseudo-terminal, as
	// an interactive ssh does, so the server's line editor echoes what
	// they type; the client drops each echo, so the transcript reads the
	// same.
	SSHPTY
)

// String names a mode, for subtest names.
func (m Mode) String() string {
	switch m {
	case SSH:
		return "ssh"
	case SSHPTY:
		return "ssh-pty"
	}
	return "telnet"
}

// Modes lists every mode, for a test that runs a transcript in each.
var Modes = []Mode{Telnet, SSH, SSHPTY}

// SSHOptions adjust DialSSH.
type SSHOptions struct {
	// PTY asks for a pseudo-terminal Width columns wide.
	PTY   bool
	Width int
	// NoShell stops after the session channel is open and the
	// pseudo-terminal asked for, before the shell, for a test that sends
	// requests of its own.
	NoShell bool
}

// ErrAuth reports an SSH login the server refused.
var ErrAuth = errors.New("the SSH login was refused")

// SSHClientConfig is the client side of an SSH login as player with
// password, trusting only this server's host key.
func (s *Server) SSHClientConfig(player, password string) *ssh.ClientConfig {
	return &ssh.ClientConfig{
		User:            player,
		Auth:            []ssh.AuthMethod{ssh.Password(password)},
		HostKeyCallback: ssh.FixedHostKey(s.HostKey.PublicKey()),
		Timeout:         lineTimeout,
	}
}

// DialSSH logs a client in over SSH as player and starts its session. It
// returns ErrAuth (wrapped) when the server refuses the login. The client's
// Conn and Session are set for tests that need them. Unlike Dial followed
// by Login, the lines it returns start with the banner: use ReadPastLogin
// to skip to the first line after the look that follows the login.
func (s *Server) DialSSH(t testing.TB, name, player, password string, opt SSHOptions) (*Client, error) {
	t.Helper()
	conn, err := ssh.Dial("tcp", s.SSHAddr, s.SSHClientConfig(player, password))
	if err != nil {
		if strings.Contains(err.Error(), "unable to authenticate") {
			return nil, fmt.Errorf("%w: %v", ErrAuth, err)
		}
		return nil, err
	}
	t.Cleanup(func() { conn.Close() })
	sess, err := conn.NewSession()
	if err != nil {
		return nil, err
	}
	if opt.PTY {
		if err := sess.RequestPty("xterm", 24, opt.Width, ssh.TerminalModes{}); err != nil {
			return nil, err
		}
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		return nil, err
	}
	c := &Client{Name: name, lines: make(chan string, 1024), Conn: conn, Session: sess}
	// A pseudo-terminal echoes each typed line back as a line of its own
	// before the command's output; the lines sent and not yet echoed are
	// kept here, so the reader can drop each echo when it arrives.
	var emu sync.Mutex
	var echoes []string
	c.send = func(line string) error {
		if opt.PTY {
			emu.Lock()
			echoes = append(echoes, telnet.Clean([]byte(line)))
			emu.Unlock()
			// Enter on a terminal sends CR.
			_, err := stdin.Write([]byte(line + "\r"))
			return err
		}
		_, err := stdin.Write([]byte(line + "\n"))
		return err
	}
	c.hangup = func() { conn.Close() }
	if !opt.NoShell {
		if err := sess.Shell(); err != nil {
			return nil, err
		}
	}
	go func() {
		defer close(c.lines)
		// The server ends lines with CR LF, through a terminal or not;
		// a plain Reader splits them as for telnet.
		r := telnet.NewPlainReader(stdout)
		// The terminal's line editor wraps the echo of a line longer than
		// the window, so one typed line can come back as several; partial
		// holds the start of an echo seen so far, and held the lines it
		// came in, which are passed on after all if the echo never ends.
		var partial string
		var held []string
		for {
			l, err := r.ReadLine()
			if err != nil {
				return
			}
			if opt.PTY {
				// When output arrives while a typed line is still being
				// echoed, the line editor erases the half-echoed line
				// (ESC [ K, after moving the cursor) and redraws it after
				// the output, so what follows the last erase is the real
				// line and what came before it, here and in held, is a
				// fragment of an echo that will be sent again whole. The
				// reader drops control characters, so the erase arrives
				// as a bare "[K".
				if i := strings.LastIndex(l, "[K"); i >= 0 {
					l = l[i+len("[K"):]
					partial, held = "", nil
					if l == "" {
						continue
					}
				}
				emu.Lock()
				echo, more := false, false
				if len(echoes) > 0 {
					switch joined := partial + l; {
					case joined == echoes[0]:
						echo = true
						echoes = echoes[1:]
					case l != "" && strings.HasPrefix(echoes[0], joined):
						more = true
					}
				}
				emu.Unlock()
				switch {
				case echo:
					partial, held = "", nil
					continue
				case more:
					partial += l
					held = append(held, l)
					continue
				}
				for _, h := range held {
					c.lines <- h
				}
				partial, held = "", nil
			}
			c.lines <- l
		}
	}()
	return c, nil
}

// ReadPastLogin reads a newly dialled SSH client's lines up to and
// including "*** Connected ***", then waits until the look at the room and
// any diagnostics have arrived and forgets them, as Login does for telnet.
// It returns the lines before "*** Connected ***", the banner.
func (c *Client) ReadPastLogin(player string) ([]string, error) {
	var banner []string
	for {
		l, err := c.read(lineTimeout)
		if err != nil {
			return banner, fmt.Errorf("logging in as %s over SSH: %w (after %q)", player, err, banner)
		}
		if l == "*** Connected ***" {
			break
		}
		banner = append(banner, l)
	}
	c.player = player
	c.buf = nil
	if err := c.Sync(); err != nil {
		return banner, err
	}
	c.buf = nil
	return banner, nil
}

// loginSSH connects a transcript's client over SSH in the given mode.
func (s *Server) loginSSH(t testing.TB, name, player, password string, mode Mode) (*Client, error) {
	c, err := s.DialSSH(t, name, player, password, SSHOptions{PTY: mode == SSHPTY, Width: 80})
	if err != nil {
		return nil, err
	}
	if _, err := c.ReadPastLogin(player); err != nil {
		return nil, err
	}
	return c, nil
}
