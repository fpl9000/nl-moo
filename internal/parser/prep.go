// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package parser

import "strings"

// A preposition group: LambdaMOO's fifteen plus "named" (§9.1, step 3),
// each named by the first word of the group as the design lists it. A
// method's signature stores the group's name, so "this at any" and "this to
// any" are the same signature (§4.3, "Names and signatures").
type prepGroup struct {
	name  string
	forms [][]string // each form split into lower-case words
}

// prepGroups lists the groups in the design's order (§9.1, step 3).
var prepGroups = func() []prepGroup {
	src := []struct {
		name  string
		forms []string
	}{
		{"with", []string{"with", "using"}},
		{"to", []string{"at", "to"}},
		{"in_front_of", []string{"in front of"}},
		{"in", []string{"in", "inside", "into"}},
		{"on", []string{"on top of", "on", "onto", "upon"}},
		{"from", []string{"out of", "from inside", "from"}},
		{"over", []string{"over"}},
		{"through", []string{"through"}},
		{"under", []string{"under", "underneath", "beneath"}},
		{"behind", []string{"behind"}},
		{"beside", []string{"beside"}},
		{"for", []string{"for", "about"}},
		{"is", []string{"is"}},
		{"as", []string{"as"}},
		{"off", []string{"off", "off of"}},
		{"named", []string{"named"}},
	}
	out := make([]prepGroup, len(src))
	for i, g := range src {
		out[i].name = g.name
		for _, f := range g.forms {
			out[i].forms = append(out[i].forms, strings.Fields(f))
		}
	}
	return out
}()

// PrepGroup returns the name of the group that the preposition word or
// phrase p belongs to, without regard to case, and false if it is none.
// The group's own name is a member of its group, except in_front_of, whose
// member is "in front of"; PrepGroup accepts both spellings of that one.
func PrepGroup(p string) (string, bool) {
	words := strings.Fields(strings.ToLower(strings.ReplaceAll(p, "_", " ")))
	for _, g := range prepGroups {
		for _, f := range g.forms {
			if equalWords(f, words) {
				return g.name, true
			}
		}
	}
	return "", false
}

// prepAt reports the longest preposition that starts at words[i], as the
// number of words it takes and its group, or 0 if none starts there (§9.1,
// step 3: "taking the longest preposition that starts there").
func prepAt(words []string, i int) (n int, group string) {
	for _, g := range prepGroups {
		for _, f := range g.forms {
			if len(f) > n && i+len(f) <= len(words) && equalWordsFold(f, words[i:i+len(f)]) {
				n, group = len(f), g.name
			}
		}
	}
	return n, group
}

// equalWords compares two lists of words exactly.
func equalWords(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// equalWordsFold compares lower-case words with typed ones without regard
// to case.
func equalWordsFold(lower, typed []string) bool {
	if len(lower) != len(typed) {
		return false
	}
	for i := range lower {
		if lower[i] != strings.ToLower(typed[i]) {
			return false
		}
	}
	return true
}
