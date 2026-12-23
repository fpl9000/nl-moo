// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package session

import (
	"strings"
	"unicode/utf8"
)

// wrap breaks each line of text into lines of at most width characters,
// at spaces, as §9.2 asks ("Text is wrapped to a per-session width"). A
// word longer than the width is left whole on a line of its own, so that a
// long link is not broken. Leading spaces of a line, such as the indent of a
// list in the help text, are kept on its first piece.
func wrap(text string, width int) string {
	if width <= 0 {
		return text
	}
	lines := strings.Split(text, "\n")
	var out []string
	for _, line := range lines {
		if utf8.RuneCountInString(line) <= width {
			out = append(out, line)
			continue
		}
		indent := line[:len(line)-len(strings.TrimLeft(line, " "))]
		cur, n := indent, utf8.RuneCountInString(indent)
		first := true
		for _, word := range strings.Fields(line) {
			wn := utf8.RuneCountInString(word)
			switch {
			case first:
				cur += word
				n += wn
				first = false
			case n+1+wn <= width:
				cur += " " + word
				n += 1 + wn
			default:
				out = append(out, cur)
				cur, n = word, wn
			}
		}
		out = append(out, cur)
	}
	return strings.Join(out, "\n")
}
