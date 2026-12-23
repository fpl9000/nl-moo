// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package sshserver

import (
	"bytes"
	"io"
	"testing"

	"golang.org/x/term"
)

// chunks is an io.Reader that returns its pieces one Read at a time, as a
// network connection may split what a client sent.
type chunks [][]byte

func (c *chunks) Read(p []byte) (int, error) {
	if len(*c) == 0 {
		return 0, io.EOF
	}
	n := copy(p, (*c)[0])
	(*c)[0] = (*c)[0][n:]
	if len((*c)[0]) == 0 {
		*c = (*c)[1:]
	}
	return n, nil
}

// TestInputFilter checks what reaches the line editor, cut at every point:
// a character split across reads arrives whole, invalid bytes and a typed
// U+FFFD become the placeholder, and Ctrl-C disappears.
func TestInputFilter(t *testing.T) {
	in := []byte("caf\xc3\xa9 \xff ok\x03 \xef\xbf\xbd\r")
	want := []byte("caf\xc3\xa9 " + placeholder + " ok " + placeholder + "\r")
	for cut := 0; cut <= len(in); cut++ {
		src := chunks{append([]byte(nil), in[:cut]...), append([]byte(nil), in[cut:]...)}
		got, err := io.ReadAll(&inputFilter{src: &src})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("cut at %d: got %q, want %q", cut, got, want)
		}
	}
	// A connection that ends half way through a character.
	src := chunks{[]byte("ab\xc3")}
	got, _ := io.ReadAll(&inputFilter{src: &src})
	if string(got) != "ab"+placeholder {
		t.Errorf("truncated character: got %q", got)
	}
}

// TestReadLineReplacesInvalid: through the line editor, a byte that is not
// UTF-8 reaches the parser as U+FFFD, as on telnet (§9.2, "Text is UTF-8
// only"), the line after it is not held back, and control characters are
// dropped.
func TestReadLineReplacesInvalid(t *testing.T) {
	src := chunks{[]byte("say a\x03b\xffc\x07\rlook\r")}
	tr := &transport{term: term.NewTerminal(struct {
		io.Reader
		io.Writer
	}{&inputFilter{src: &src}, io.Discard}, "")}
	for _, want := range []string{"say ab\uFFFDc", "look"} {
		got, err := tr.ReadLine()
		if err != nil || got != want {
			t.Errorf("got %q, %v; want %q", got, err, want)
		}
	}
	if _, err := tr.ReadLine(); err != io.EOF {
		t.Errorf("at the end: %v, want io.EOF", err)
	}
}
