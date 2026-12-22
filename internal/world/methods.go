// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package world

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// This file holds the rules for method names and aliases (§4.3, "Names and
// signatures"; M1 rework item R2): what a name may look like, and when two
// names on one object clash.
//
// A name or alias is one or more words separated by single spaces. A
// one-word name may carry LambdaMOO's abbreviation mark, a "*" somewhere
// after its first letter: "l*ook" answers to "l", "lo", "loo" and "look",
// that is, to any prefix of "look" at least as long as the part before the
// mark. Matching ignores case.
//
// No two methods defined on one object may share a name or alias (§4.3).
// With abbreviation marks, "share" has to mean "could match the same typed
// word": "l*ook" and "lo" clash, because "lo" reaches both, while "l*ook"
// and "loop" do not. namePattern makes that test exact.

// checkMethodName reports whether s is a well-formed method name or alias.
func checkMethodName(s string) error {
	if s == "" {
		return fmt.Errorf("%w: a method name or alias may not be empty", ErrBadName)
	}
	if !utf8.ValidString(s) {
		return fmt.Errorf("%w: method name %q is not valid UTF-8", ErrBadName, s)
	}
	words := strings.Split(s, " ")
	for _, word := range words {
		if word == "" {
			return fmt.Errorf("%w: method name %q must be words separated by single spaces", ErrBadName, s)
		}
		for _, r := range word {
			if unicode.IsSpace(r) || unicode.IsControl(r) {
				return fmt.Errorf("%w: method name %q contains a space or control character other than a single space between words", ErrBadName, s)
			}
		}
	}
	switch n := strings.Count(s, "*"); {
	case n == 0:
	case n > 1:
		return fmt.Errorf("%w: method name %q has more than one abbreviation mark", ErrBadName, s)
	case len(words) > 1:
		return fmt.Errorf("%w: method name %q has several words, so it may not carry an abbreviation mark", ErrBadName, s)
	case s[0] == '*':
		return fmt.Errorf("%w: method name %q may not start with an abbreviation mark", ErrBadName, s)
	}
	return nil
}

// namePattern is a name or alias in the form the clash test needs: full is
// the folded name with any abbreviation mark removed, and min is how many
// of full's leading runes a typed word must have to match it (all of them
// when there is no mark).
type namePattern struct {
	full []rune
	min  int
}

// patternOf builds the namePattern of a well-formed name or alias.
func patternOf(s string) namePattern {
	folded := []rune(strings.ToLower(s))
	for i, r := range folded {
		if r == '*' {
			full := append(folded[:i:i], folded[i+1:]...)
			return namePattern{full: full, min: i}
		}
	}
	return namePattern{full: folded, min: len(folded)}
}

// overlaps reports whether some typed word matches both patterns. A word
// matches a pattern when it is a prefix of the pattern's full form at least
// min runes long, so a word matching both is a common prefix of the two full
// forms that is long enough for each. Such a word exists exactly when the
// longest common prefix is at least as long as the larger of the two
// minimums. Without abbreviation marks this reduces to plain equality.
func (a namePattern) overlaps(b namePattern) bool {
	common := 0
	for common < len(a.full) && common < len(b.full) && a.full[common] == b.full[common] {
		common++
	}
	return common >= max(a.min, b.min)
}

// methodNames returns m's name followed by its aliases.
func methodNames(m *Method) []string {
	return append([]string{m.Name}, m.Aliases...)
}

// checkMethodNames checks that every name and alias of m is well formed.
func checkMethodNames(m *Method) error {
	for _, n := range methodNames(m) {
		if err := checkMethodName(n); err != nil {
			return err
		}
	}
	return nil
}

// nameClash returns a description of the first clash between a name or
// alias of m and one of other's, or "" if there is none.
func nameClash(m, other *Method) string {
	for _, a := range methodNames(m) {
		pa := patternOf(a)
		for _, b := range methodNames(other) {
			if pa.overlaps(patternOf(b)) {
				return fmt.Sprintf("%q of method %q and %q of method %q", a, m.Name, b, other.Name)
			}
		}
	}
	return ""
}

// checkNoClash reports whether m could be defined on o beside o's other
// methods: no name or alias of m may clash with one of another method
// defined on o. The method m replaces, the one already kept under m's key,
// is not "another method".
func checkNoClash(o *Object, m *Method) error {
	key := MethodKey(m.Name)
	for _, k := range sortedNames(o.Methods) {
		if k == key {
			continue
		}
		other := o.Methods[k]
		if c := nameClash(m, &other); c != "" {
			return fmt.Errorf("%w: on %v, %s could both match one typed word", ErrNameTaken, o.ID, c)
		}
	}
	return nil
}
