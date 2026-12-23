// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package sshserver

// This file is the SSH side of a session.Transport: how the bytes of an SSH
// session channel become typed lines, and text becomes bytes (design §9.2,
// "SSH carries the same plain text" and "SSH terminals get line editing in
// the server").
//
// An interactive ssh client asks for a pseudo-terminal and then sends each
// keystroke as it is typed, expecting the far end to echo it, as a Unix
// shell's terminal would. golang.org/x/term's Terminal does that work: it
// echoes, handles backspace, the arrow keys and command history, and, when
// output arrives while the player is half way through a line, clears the
// line, writes the output and draws the line again. A client that asks for
// no pseudo-terminal, such as "ssh -T" or a script, sends whole lines and
// gets plain lines back with no echo, exactly as a telnet client does.

import (
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
	"golang.org/x/term"

	"github.com/fpl9000/nl-moo/internal/telnet"
)

// errWriteTimeout reports a client that stopped reading.
var errWriteTimeout = errors.New("the client stopped reading")

// transport is a session.Transport over one SSH session channel.
type transport struct {
	conn    *ssh.ServerConn // the whole SSH connection, closed with the session
	ch      ssh.Channel
	timeout time.Duration // the longest one write may take

	// Exactly one of these reads lines: term for a pseudo-terminal,
	// plain otherwise. Both are set before the session starts.
	term  *term.Terminal
	plain *telnet.Reader

	wmu sync.Mutex // serializes writes to ch, which come from several goroutines

	mu          sync.Mutex
	width       int             // the latest width the client reported, 0 if none
	reportWidth func(width int) // set by Start; nil before

	closeOnce sync.Once
}

// newTransport prepares the transport for a channel whose client asked
// for a shell. pty says whether it asked for a pseudo-terminal first, and
// width and height are the size that request gave.
func newTransport(conn *ssh.ServerConn, ch ssh.Channel, pty bool, width, height int, timeout time.Duration) *transport {
	t := &transport{conn: conn, ch: ch, timeout: timeout, width: width}
	if pty {
		// The Terminal reads keystrokes through inputFilter and writes
		// its echo and the session's output through writeBytes.
		t.term = term.NewTerminal(struct {
			io.Reader
			io.Writer
		}{&inputFilter{src: ch}, writerFunc(t.writeBytes)}, "")
		if width > 0 {
			t.term.SetSize(width, height)
		}
	} else {
		t.plain = telnet.NewPlainReader(ch)
	}
	return t
}

// Start records where to report window widths, and reports the width the
// pseudo-terminal request gave.
func (t *transport) Start(reportWidth func(int)) {
	t.mu.Lock()
	t.reportWidth = reportWidth
	w := t.width
	t.mu.Unlock()
	reportWidth(w) // 0, no width, is ignored by the session
}

// resize handles a window-change message: the session's wrap width follows
// it, unless the player chose one with @option width= (§9.2), and so does
// the line editor's idea of where the screen's edge is.
func (t *transport) resize(width, height int) {
	t.mu.Lock()
	t.width = width
	report := t.reportWidth
	t.mu.Unlock()
	if t.term != nil && width > 0 {
		t.term.SetSize(width, height)
	}
	if report != nil {
		report(width)
	}
}

// ReadLine returns the next line the player typed.
func (t *transport) ReadLine() (string, error) {
	if t.plain != nil {
		return t.plain.ReadLine()
	}
	line, err := t.term.ReadLine()
	if errors.Is(err, term.ErrPasteIndicator) {
		err = nil // a pasted line is a line like any other
	}
	if err != nil {
		// io.EOF here is the end of the channel, or Ctrl-D typed on an
		// empty line, which ends the session as a hang-up does.
		return "", err
	}
	// The placeholder that inputFilter put in place of invalid bytes
	// becomes U+FFFD, as on telnet; Clean then drops control characters.
	return telnet.Clean([]byte(strings.ReplaceAll(line, placeholder, "\uFFFD"))), nil
}

// WriteText sends text. Through a pseudo-terminal it goes through the
// Terminal, which ends lines with CR LF and redraws a half-typed line;
// otherwise it is encoded as for telnet, which also ends lines with CR LF.
func (t *transport) WriteText(text string) error {
	if t.term != nil {
		text = strings.ReplaceAll(strings.ToValidUTF8(text, "\uFFFD"), "\r", "")
		_, err := t.term.Write([]byte(text))
		return err
	}
	return t.writeBytes(telnet.Encode(text))
}

// writeBytes writes to the channel, giving up after the timeout. An SSH
// channel write blocks while the client's receive window is full, and the
// channel has no deadline of its own, so the write runs in its own
// goroutine; if the client has not made room in time, the connection is
// closed, which ends that write too.
func (t *transport) writeBytes(b []byte) error {
	t.wmu.Lock()
	defer t.wmu.Unlock()
	done := make(chan error, 1)
	go func() {
		_, err := t.ch.Write(b)
		done <- err
	}()
	timer := time.NewTimer(t.timeout)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		t.Close()
		return errWriteTimeout
	}
}

// Close ends the session: the client is told the "command" exited with
// status 0, so that ssh exits quietly, and the channel and the whole
// connection are closed, since a connection carries one session.
func (t *transport) Close() error {
	t.closeOnce.Do(func() {
		// Best effort, and bounded: a request is not held back by the
		// client's window as data is, but a client that has stopped
		// reading altogether can still stall it, and the close below
		// ends a stalled send.
		sent := make(chan struct{})
		go func() {
			defer close(sent)
			t.ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
		}()
		select {
		case <-sent:
		case <-time.After(time.Second):
		}
		t.ch.Close()
		// A client whose last channel has closed closes the connection
		// itself; closing it from this end first makes OpenSSH print
		// "closed by remote host", which reads like an error. So the
		// client gets a moment to go, and the server closes it after
		// that whatever happens.
		go func() {
			gone := make(chan struct{})
			go func() {
				t.conn.Wait()
				close(gone)
			}()
			select {
			case <-gone:
			case <-time.After(clientCloseWait):
			}
			t.conn.Close()
		}()
	})
	return nil
}

// clientCloseWait is how long Close waits for a client to close the
// connection after its session has ended.
const clientCloseWait = 2 * time.Second

// RemoteAddr is the client's network address.
func (t *transport) RemoteAddr() net.Addr { return t.conn.RemoteAddr() }

// writerFunc makes a function an io.Writer.
type writerFunc func([]byte) error

func (f writerFunc) Write(b []byte) (int, error) {
	if err := f(b); err != nil {
		return 0, err
	}
	return len(b), nil
}

// placeholder stands in, inside the line editor, for input bytes that are
// not valid UTF-8. The design says such bytes become U+FFFD, the
// replacement character (§9.2, "Text is UTF-8 only"), but x/term's
// Terminal reads U+FFFD as "the rest of this character has not arrived
// yet": it drops the character and holds the rest of the input until the
// client sends more. So the filter passes U+FFFC, the object replacement
// character, which the Terminal treats as an ordinary character, and
// ReadLine turns it into U+FFFD. A U+FFFD or U+FFFC that the player really
// typed comes out as U+FFFD too, which is what it would have meant.
const placeholder = "\uFFFC"

// ctrlC is the byte Ctrl-C sends.
const ctrlC = 3

// inputFilter sits between the SSH channel and the Terminal. It replaces
// bytes that are not valid UTF-8 with placeholder, holding back a
// character whose bytes are split across two reads until the rest
// arrives, and it drops Ctrl-C, which the Terminal would otherwise treat
// as the end of input, ending the session on a keystroke that most people
// use to abandon a line rather than to leave.
type inputFilter struct {
	src     io.Reader
	buf     [512]byte
	held    []byte // the start of a character that is not complete yet
	out     []byte // filtered bytes not yet returned
	srcDone error  // the error src returned, once it has
}

func (f *inputFilter) Read(p []byte) (int, error) {
	for len(f.out) == 0 {
		if f.srcDone != nil {
			if len(f.held) > 0 {
				// The connection ended in the middle of a character.
				f.out, f.held = append(f.out, placeholder...), nil
				break
			}
			return 0, f.srcDone
		}
		n, err := f.src.Read(f.buf[:])
		f.filter(f.buf[:n], err != nil)
		if err != nil {
			f.srcDone = err
		}
	}
	n := copy(p, f.out)
	f.out = f.out[n:]
	return n, nil
}

// filter processes newly read bytes. final says no more will come, so a
// character still incomplete at the end is not held back.
func (f *inputFilter) filter(b []byte, final bool) {
	data := append(f.held, b...)
	f.held = nil
	for i := 0; i < len(data); {
		c := data[i]
		switch {
		case c == ctrlC:
			i++
		case c < utf8.RuneSelf:
			f.out = append(f.out, c)
			i++
		case !utf8.FullRune(data[i:]) && !final:
			// The rest of this character is in the next read.
			f.held = append([]byte(nil), data[i:]...)
			return
		default:
			r, size := utf8.DecodeRune(data[i:])
			if r == utf8.RuneError || r == 0xFFFC {
				f.out = append(f.out, placeholder...)
			} else {
				f.out = append(f.out, data[i:i+size]...)
			}
			i += size
		}
	}
}
