// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package session

import "testing"

// TestSplitWhisper checks that whisper takes the player from after the last
// "to" (or "at"), so the message may hold any preposition, "to" included.
func TestSplitWhisper(t *testing.T) {
	for _, tc := range []struct {
		args, msg, player string
		ok                bool
	}{
		{"hello to Bob", "hello", "Bob", true},
		{"  Meet me in the hall   to   Bob  ", "Meet me in the hall", "Bob", true},
		{"go to the garden to Bob", "go to the garden", "Bob", true},
		{"look at this at bob", "look at this", "bob", true},
		{"it is for you TO Bob", "it is for you", "Bob", true},
		{"to Bob", "", "Bob", true},
		{"hello Bob", "", "", false},
		{"hello", "", "", false},
		{"hello to", "", "", false},
		{"meet me to Bob later", "", "", false},
	} {
		msg, player, ok := splitWhisper(tc.args)
		if msg != tc.msg || player != tc.player || ok != tc.ok {
			t.Errorf("splitWhisper(%q) = %q, %q, %v; want %q, %q, %v", tc.args, msg, player, ok, tc.msg, tc.player, tc.ok)
		}
	}
}
