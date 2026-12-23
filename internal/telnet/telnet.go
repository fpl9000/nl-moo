// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

// Package telnet turns the bytes a telnet client sends into lines of text,
// and lines of text into bytes for it (design §9.2, "Connections").
//
// Telnet (RFC 854) mixes data with commands that start with the byte IAC
// (255, "interpret as command"). The commands that matter are option
// negotiation: either end may offer to use an option (WILL), ask the other
// end to use one (DO), or refuse (WONT, DONT), and an option in use may send
// data in a subnegotiation (IAC SB ... IAC SE). The server refuses every
// option, answering DO with WONT and WILL with DONT, except NAWS, the
// window-size option of RFC 1073, which it asks for itself with IAC DO NAWS
// when a client connects; a client that agrees reports its width and height
// in a subnegotiation then and whenever its window changes.
//
// Reader strips all of this from the input, including sequences that a
// client splits across two reads, so the parser sees only text. Input lines
// may end with CR LF, CR NUL or a bare LF, because telnet clients differ.
// Text is UTF-8 only: bytes that are not valid UTF-8 become U+FFFD, the
// Unicode replacement character, rather than costing the player the line.
package telnet

import (
	"bytes"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Telnet command bytes (RFC 854) and the NAWS option (RFC 1073).
const (
	IAC  byte = 255
	DONT byte = 254
	DO   byte = 253
	WONT byte = 252
	WILL byte = 251
	SB   byte = 250
	SE   byte = 240
	NAWS byte = 31
)

// MaxLine is the longest input line kept, in bytes; the rest of a longer
// line is dropped, so a client cannot make the server hold an endless line.
const MaxLine = 4096

// maxSub bounds a subnegotiation's data, for the same reason.
const maxSub = 64

// state is where the Reader is in the telnet byte stream.
type state int

const (
	stData  state = iota // ordinary data
	stIAC                // after IAC
	stOpt                // after IAC and WILL, WONT, DO or DONT: the option byte is next
	stSB                 // inside a subnegotiation
	stSBIAC              // inside a subnegotiation, after IAC
)

// Reader reads lines from a telnet client. It is not safe for concurrent
// use; one goroutine reads each connection.
type Reader struct {
	src io.Reader
	// reply receives the negotiation answers the Reader sends, such as
	// IAC WONT x. The session writes them to the connection.
	reply func([]byte)
	// naws is called with each window size the client reports.
	naws func(width, height int)

	st     state
	verb   byte   // WILL, WONT, DO or DONT, in stOpt
	sub    []byte // subnegotiation data, option byte first
	line   []byte // the line so far
	skipLF bool   // a CR ended the last line, so a following LF or NUL is part of it
	buf    [512]byte
	lines  []string // complete lines not yet returned
	err    error
	// plain makes IAC an ordinary byte: there is no negotiation to strip.
	// NewPlainReader sets it, for an SSH session with no pseudo-terminal.
	plain bool
}

// NewReader returns a Reader of src. reply receives the bytes of each
// negotiation answer, and naws each reported window size; either may be nil.
func NewReader(src io.Reader, reply func([]byte), naws func(width, height int)) *Reader {
	if reply == nil {
		reply = func([]byte) {}
	}
	if naws == nil {
		naws = func(int, int) {}
	}
	return &Reader{src: src, reply: reply, naws: naws}
}

// NewPlainReader returns a Reader of src for a connection that is not
// telnet, such as an SSH session whose client asked for no pseudo-terminal
// (design §9.2, "SSH terminals get line editing in the server"): it splits
// lines and cleans them exactly as a telnet Reader does, but byte 255 is
// data rather than the start of a command, so nothing is stripped or
// answered. (A 255 byte is never valid UTF-8, so it becomes U+FFFD.)
func NewPlainReader(src io.Reader) *Reader {
	r := NewReader(src, nil, nil)
	r.plain = true
	return r
}

// Greeting is what the server sends when a client connects: a request for
// the client's window size (IAC DO NAWS).
func Greeting() []byte { return []byte{IAC, DO, NAWS} }

// ReadLine returns the next line of text, without its line ending, with
// negotiation stripped and invalid UTF-8 replaced. It returns the read error
// (io.EOF at the end) once no complete line is left; a partial last line
// before the end is returned first.
func (r *Reader) ReadLine() (string, error) {
	for len(r.lines) == 0 {
		if r.err != nil {
			if len(r.line) > 0 {
				r.endLine()
				continue
			}
			return "", r.err
		}
		n, err := r.src.Read(r.buf[:])
		r.Feed(r.buf[:n])
		if err != nil {
			r.err = err
		}
	}
	l := r.lines[0]
	r.lines = r.lines[1:]
	return l, nil
}

// Feed processes bytes from the client. ReadLine calls it; tests call it
// directly to split sequences at every point.
func (r *Reader) Feed(p []byte) {
	for _, b := range p {
		switch r.st {
		case stData:
			if b == IAC && !r.plain {
				r.st = stIAC
			} else {
				r.data(b)
			}
		case stIAC:
			switch b {
			case IAC: // an escaped 255, a data byte
				r.st = stData
				r.data(b)
			case WILL, WONT, DO, DONT:
				r.verb, r.st = b, stOpt
			case SB:
				r.sub, r.st = r.sub[:0], stSB
			default:
				// NOP, GA, AYT, BRK and the rest are ignored.
				r.st = stData
			}
		case stOpt:
			r.negotiate(r.verb, b)
			r.st = stData
		case stSB:
			if b == IAC {
				r.st = stSBIAC
			} else if len(r.sub) < maxSub {
				r.sub = append(r.sub, b)
			}
		case stSBIAC:
			switch b {
			case SE:
				r.subnegotiation()
				r.st = stData
			case IAC:
				if len(r.sub) < maxSub {
					r.sub = append(r.sub, IAC)
				}
				r.st = stSB
			default:
				// A malformed subnegotiation: drop it.
				r.st = stData
			}
		}
	}
}

// negotiate answers one option command.
func (r *Reader) negotiate(verb, opt byte) {
	switch verb {
	case DO:
		// The client asks the server to use an option; the server uses none.
		r.reply([]byte{IAC, WONT, opt})
	case WILL:
		// The client offers an option. NAWS is the one wanted; the server
		// asked for it at connection, so agreeing needs no answer.
		if opt != NAWS {
			r.reply([]byte{IAC, DONT, opt})
		}
	}
	// WONT and DONT confirm what the server wants anyway: no answer, which
	// is also what keeps two ends from answering each other forever.
}

// subnegotiation handles a complete IAC SB ... IAC SE. Only NAWS is read:
// its option byte, then the width and height, each two bytes, high first.
func (r *Reader) subnegotiation() {
	if len(r.sub) == 5 && r.sub[0] == NAWS {
		w := int(r.sub[1])<<8 | int(r.sub[2])
		h := int(r.sub[3])<<8 | int(r.sub[4])
		r.naws(w, h)
	}
}

// data handles one byte of text.
func (r *Reader) data(b byte) {
	if r.skipLF {
		r.skipLF = false
		if b == '\n' || b == 0 {
			return
		}
	}
	switch b {
	case '\r':
		r.endLine()
		r.skipLF = true
	case '\n':
		r.endLine()
	case 0:
		// A NUL outside CR NUL means nothing.
	case '\b', 0x7f:
		// A client in character mode sends backspace or delete as typed;
		// take back the last character, as a line-mode client would have.
		if len(r.line) > 0 {
			_, size := utf8.DecodeLastRune(r.line)
			r.line = r.line[:len(r.line)-size]
		}
	default:
		if len(r.line) < MaxLine {
			r.line = append(r.line, b)
		}
	}
}

// endLine finishes the current line.
func (r *Reader) endLine() {
	r.lines = append(r.lines, Clean(r.line))
	r.line = r.line[:0]
}

// Clean makes typed bytes into a line of text: invalid UTF-8 becomes
// U+FFFD, a tab becomes a space, and other control characters, such as the
// escape sequences of arrow keys, are dropped, because they would only
// confuse the parser and other players' terminals.
func Clean(b []byte) string {
	s := strings.ToValidUTF8(string(b), "\uFFFD")
	if !strings.ContainsFunc(s, unicode.IsControl) {
		return s
	}
	var sb strings.Builder
	for _, c := range s {
		switch {
		case c == '\t':
			sb.WriteByte(' ')
		case unicode.IsControl(c):
		default:
			sb.WriteRune(c)
		}
	}
	return sb.String()
}

// Encode prepares text for a telnet client: every line ends with CR LF, a
// lone CR is dropped, and a 255 byte, which valid UTF-8 never holds but a
// string might, is sent as IAC IAC so the client does not read a command.
// Text is made valid UTF-8 first.
func Encode(text string) []byte {
	text = strings.ToValidUTF8(text, "\uFFFD")
	var b bytes.Buffer
	for i := 0; i < len(text); i++ {
		switch c := text[i]; c {
		case '\r':
		case '\n':
			b.WriteString("\r\n")
		case IAC:
			b.WriteByte(IAC)
			b.WriteByte(IAC)
		default:
			b.WriteByte(c)
		}
	}
	return b.Bytes()
}
