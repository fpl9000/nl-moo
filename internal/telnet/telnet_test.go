// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package telnet

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"
)

// run feeds input to a Reader in the given chunk sizes and returns the
// lines, the replies and the window sizes it produced.
func run(input []byte, cut func(i int) bool) (lines []string, replies []byte, sizes []string) {
	r := NewReader(nil, func(b []byte) { replies = append(replies, b...) },
		func(w, h int) { sizes = append(sizes, fmt.Sprintf("%dx%d", w, h)) })
	start := 0
	for i := 1; i <= len(input); i++ {
		if i == len(input) || cut(i) {
			r.Feed(input[start:i])
			start = i
		}
	}
	return r.lines, replies, sizes
}

// session is a byte stream a client might send: text with every line
// ending, negotiation, a NAWS report, an escaped 255 and invalid UTF-8.
var session = []byte{}

func init() {
	add := func(b ...byte) { session = append(session, b...) }
	add([]byte("take lamp\r\n")...)
	add(IAC, WILL, NAWS) // agrees to NAWS: no answer
	add(IAC, SB, NAWS, 0, 132, 0, 40, IAC, SE)
	add(IAC, DO, 1) // asks the server to echo: WONT
	add([]byte("say h")...)
	add(IAC, WILL, 24) // offers a terminal type: DONT
	add([]byte("i\r\x00")...)
	add([]byte("look\n")...)
	add(IAC, SB, NAWS, 1, IAC, IAC, 0, 50, IAC, SE) // width 511 (0x01FF), with 255 escaped
	add([]byte("caf\xc3\xa9 \xff\xff ok\r\n")...)   // é, then an escaped data 255 (invalid UTF-8)
	add(IAC, NOPByte)
	add([]byte("x\tyz\x1b[A\r\n")...)
}

// NOPByte is telnet's no-operation command, which the Reader ignores.
const NOPByte byte = 241

func TestFilterSplitAnywhere(t *testing.T) {
	wantLines := []string{"take lamp", "say hi", "look", "café \uFFFD ok", "x yz[A"}
	wantReplies := []byte{IAC, WONT, 1, IAC, DONT, 24}
	wantSizes := "132x40 511x50"
	// Every single cut point, and every pair of cut points, so that each
	// telnet sequence is split in every possible place, as real clients and
	// networks split them.
	check := func(name string, cut func(i int) bool) {
		t.Helper()
		lines, replies, sizes := run(session, cut)
		if strings.Join(lines, "|") != strings.Join(wantLines, "|") || !bytes.Equal(replies, wantReplies) ||
			strings.Join(sizes, " ") != wantSizes {
			t.Fatalf("%s:\nlines %q\nreplies %v\nsizes %v", name, lines, replies, sizes)
		}
	}
	check("whole", func(int) bool { return false })
	check("bytewise", func(int) bool { return true })
	for a := 1; a < len(session); a++ {
		for b := a; b < len(session); b++ {
			check(fmt.Sprintf("cuts %d,%d", a, b), func(i int) bool { return i == a || i == b })
		}
	}
}

func TestLineEndings(t *testing.T) {
	r := NewReader(strings.NewReader("one\r\ntwo\r\x00three\nfour\rfive"), nil, nil)
	var got []string
	for {
		l, err := r.ReadLine()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, l)
	}
	if strings.Join(got, ",") != "one,two,three,four,five" {
		t.Errorf("lines %q", got)
	}
}

func TestBackspaceAndLongLines(t *testing.T) {
	lines, _, _ := run([]byte("lookk\b\x7f\bok\r\n"+strings.Repeat("x", MaxLine+50)+"\n"), func(int) bool { return true })
	if len(lines) != 2 || lines[0] != "look" || len(lines[1]) != MaxLine {
		t.Errorf("lines %q (second %d bytes)", lines[0], len(lines[1]))
	}
}

func TestEncode(t *testing.T) {
	got := Encode("a\nb\r\nc\xff")
	if !bytes.Equal(got, []byte("a\r\nb\r\nc\xef\xbf\xbd")) {
		t.Errorf("%q", got)
	}
}

// TestPlainReader checks the Reader for SSH sessions without a
// pseudo-terminal: lines split and cleaned as for telnet, but a 255 byte is
// data (and, being invalid UTF-8, becomes U+FFFD) rather than a command
// whose next byte would be swallowed.
func TestPlainReader(t *testing.T) {
	r := NewPlainReader(strings.NewReader("look\r\nsay \xff\xfb\x18hi\nlast"))
	var got []string
	for {
		l, err := r.ReadLine()
		if err != nil {
			break
		}
		got = append(got, l)
	}
	// Telnet would read 255 251 24 as IAC WILL TERMINAL-TYPE and strip it.
	// Here the run of invalid bytes 255 251 is one U+FFFD (as
	// strings.ToValidUTF8 does it) and 24, a control character, is dropped.
	want := []string{"look", "say \uFFFDhi", "last"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
