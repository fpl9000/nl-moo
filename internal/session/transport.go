// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package session

// This file separates what differs between the two player listeners of
// design §9.2, "Connections", from what is the same. Telnet and SSH "differ
// only in how bytes on the wire become lines in and text out"; the parser,
// the session settings and the subscription to the event bus are one body
// of code. A Transport is that difference: telnetTransport here, and the
// SSH listener's in internal/sshserver.

import (
	"net"
	"sync"
	"time"

	"github.com/fpl9000/nl-moo/internal/telnet"
)

// Transport is one player connection as the session code sees it: a source
// of typed lines and a sink for text. Its methods may be called from
// different goroutines: ReadLine from the session's reader, WriteText from
// whichever goroutine has something to say, and Close from any, more than
// once.
type Transport interface {
	// Start is called once, before anything is written, with the function
	// that the transport calls whenever the client reports its window
	// width (telnet's NAWS, SSH's pseudo-terminal request and resize
	// messages). A width of 0 means the client does not know its width,
	// and the session ignores it (§9.2, "Window size sets the default wrap
	// width"). Start may write, as telnet does to ask for the window size.
	Start(reportWidth func(width int))
	// ReadLine returns the next line the player typed, without its line
	// ending, as valid UTF-8 with control characters removed (§9.2, "Text
	// is UTF-8 only"). It returns an error, such as io.EOF, when the
	// connection has ended.
	ReadLine() (string, error)
	// WriteText sends text that is already wrapped, whose lines end with
	// "\n". The transport turns the line ends into what its client needs,
	// CR LF for both listeners. An error means the client is gone.
	WriteText(text string) error
	// Close ends the connection. It is safe to call more than once.
	Close() error
	// RemoteAddr is the client's network address.
	RemoteAddr() net.Addr
}

// writeTimeout bounds one write to a client, so a client that stops
// reading cannot hold its session forever.
const writeTimeout = 30 * time.Second

// telnetTransport is a Transport for a telnet client (internal/telnet).
type telnetTransport struct {
	conn net.Conn
	r    *telnet.Reader

	wmu sync.Mutex // serializes writes, which come from several goroutines
}

// newTelnetTransport wraps a TCP connection from a telnet client.
func newTelnetTransport(conn net.Conn) *telnetTransport {
	return &telnetTransport{conn: conn}
}

// Start asks the client for its window size (IAC DO NAWS) and makes the
// Reader, which answers the client's negotiation and reports each width.
func (t *telnetTransport) Start(reportWidth func(int)) {
	t.r = telnet.NewReader(t.conn, func(b []byte) { _ = t.write(b) }, func(w, h int) { reportWidth(w) })
	_ = t.write(telnet.Greeting())
}

// ReadLine reads the next line, with telnet negotiation stripped.
func (t *telnetTransport) ReadLine() (string, error) { return t.r.ReadLine() }

// WriteText sends text with CR LF line ends and any 255 byte escaped.
func (t *telnetTransport) WriteText(text string) error { return t.write(telnet.Encode(text)) }

// write sends bytes, giving up after writeTimeout.
func (t *telnetTransport) write(b []byte) error {
	t.wmu.Lock()
	defer t.wmu.Unlock()
	t.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	_, err := t.conn.Write(b)
	return err
}

func (t *telnetTransport) Close() error         { return t.conn.Close() }
func (t *telnetTransport) RemoteAddr() net.Addr { return t.conn.RemoteAddr() }
