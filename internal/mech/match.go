// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package mech

// This file is the object-phrase matcher of §9.1, step 4, which the rule
// function match() uses (§4.5) and which the parser of M6 is to reuse
// unchanged: a phrase is matched against the player's inventory and the
// contents of the player's location by name and aliases, as in LambdaMOO,
// with "me" naming the player and "here" naming the location. A phrase that
// matches nothing as typed is tried again without a leading "the", "a", "an"
// or "some". An object number, such as #2077, or a $name names that object
// anywhere only when the caller allows it (a method that acts as the typing
// player, §4.4); otherwise it must be within the same reach.
//
// As in LambdaMOO, matching ignores case, and an exact match of a name or
// alias wins over a match of a prefix of one: "lamp" matches an object named
// "lamp" before one named "lamplighter", and "lamp" alone matches
// "lamplighter" when nothing is named exactly "lamp". Two or more objects
// that match equally well make the phrase ambiguous, and the caller decides
// what to do: match() gives #-1, and M6's parser asks which one was meant.

import (
	"strings"

	"github.com/fpl9000/nl-moo/internal/world"
)

// MatchOptions adjusts MatchObject.
type MatchOptions struct {
	// Anywhere lets an object number or a $name name an object out of
	// reach (§9.1, step 4).
	Anywhere bool
	// Compare, if set, is called once for each object compared, so that a
	// rule can count the work (§4.5, "Functions").
	Compare func()
	// System resolves a $name. nil means $names match nothing.
	System func(name string) (world.ObjID, bool)
}

// MatchResult is what a phrase matched. Obj is the object, or world.Nothing
// when the phrase matched nothing or several objects; Candidates holds the
// objects of an ambiguous match, in object-number order.
type MatchResult struct {
	Obj        world.ObjID
	Candidates []world.ObjID
}

// Ambiguous reports whether the phrase matched several objects equally well.
func (m MatchResult) Ambiguous() bool { return len(m.Candidates) > 1 }

// articles are the leading words dropped when a phrase matches nothing as
// typed (§9.1, step 4).
var articles = []string{"the ", "a ", "an ", "some "}

// MatchObject matches phrase for the player or object who (§9.1, step 4).
func MatchObject(w *world.World, who world.ObjID, phrase string, opt MatchOptions) MatchResult {
	none := MatchResult{Obj: world.Nothing}
	p := strings.Join(strings.Fields(phrase), " ") // single spaces, trimmed
	me, ok := w.Object(who)
	if !ok || p == "" {
		return none
	}
	reach := reachOf(w, me)
	switch strings.ToLower(p) {
	case "me":
		return MatchResult{Obj: who}
	case "here":
		if me.Location == world.Nothing {
			return none
		}
		return MatchResult{Obj: me.Location}
	}
	// An object number or a $name.
	if strings.HasPrefix(p, "#") || strings.HasPrefix(p, "$") {
		id := world.Nothing
		if strings.HasPrefix(p, "#") {
			if n, err := world.ParseObjID(p); err == nil {
				id = n
			}
		} else if opt.System != nil {
			if n, ok := opt.System(p[1:]); ok {
				id = n
			}
		}
		if id == world.Nothing || !w.IsLive(id) {
			return none
		}
		if opt.Anywhere || id == who || id == me.Location || contains(reach, id) {
			return MatchResult{Obj: id}
		}
		return none
	}
	if r := matchNames(w, reach, p, opt.Compare); r.Obj != world.Nothing || r.Ambiguous() {
		return r
	}
	lower := strings.ToLower(p)
	for _, a := range articles {
		if strings.HasPrefix(lower, a) && len(p) > len(a) {
			return matchNames(w, reach, p[len(a):], opt.Compare)
		}
	}
	return none
}

// MatchIn matches phrase by name and alias among the contents of where
// only, as the rule function match(s, where) does (§4.5, "Functions"): an
// exact name or alias first, then a prefix of one, and the same again
// without a leading article. "me", "here", object numbers and $names are
// not special here. compare, if not nil, is called once per object
// compared. The result is Nothing for a where that is not live, for a phrase
// that names nothing there, and, with Candidates set, for an ambiguous one.
func MatchIn(w *world.World, where world.ObjID, phrase string, compare func()) MatchResult {
	none := MatchResult{Obj: world.Nothing}
	p := strings.Join(strings.Fields(phrase), " ")
	o, ok := w.Object(where)
	if !ok || p == "" {
		return none
	}
	if r := matchNames(w, o.Contents, p, compare); r.Obj != world.Nothing || r.Ambiguous() {
		return r
	}
	lower := strings.ToLower(p)
	for _, a := range articles {
		if strings.HasPrefix(lower, a) && len(p) > len(a) {
			return matchNames(w, o.Contents, p[len(a):], compare)
		}
	}
	return none
}

// reachOf returns what who can reach: its inventory, then the contents of
// its location, in that order and without repeats.
func reachOf(w *world.World, me *world.Object) []world.ObjID {
	out := append([]world.ObjID(nil), me.Contents...)
	if loc, ok := w.Object(me.Location); ok {
		for _, id := range loc.Contents {
			if !contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out
}

func contains(list []world.ObjID, id world.ObjID) bool {
	for _, x := range list {
		if x == id {
			return true
		}
	}
	return false
}

// matchNames matches p by name and alias among the objects in reach:
// exact matches first, then prefix matches.
func matchNames(w *world.World, reach []world.ObjID, p string, compare func()) MatchResult {
	want := strings.ToLower(p)
	var exact, partial []world.ObjID
	for _, id := range reach {
		if compare != nil {
			compare()
		}
		o, ok := w.Object(id)
		if !ok {
			continue
		}
		e, pa := false, false
		for _, n := range append([]string{o.Name}, o.Aliases...) {
			n = strings.ToLower(n)
			switch {
			case n == want:
				e = true
			case strings.HasPrefix(n, want):
				pa = true
			}
		}
		switch {
		case e:
			exact = append(exact, id)
		case pa:
			partial = append(partial, id)
		}
	}
	for _, set := range [][]world.ObjID{exact, partial} {
		switch len(set) {
		case 0:
			continue
		case 1:
			return MatchResult{Obj: set[0], Candidates: set}
		default:
			sortIDs(set)
			return MatchResult{Obj: world.Nothing, Candidates: set}
		}
	}
	return MatchResult{Obj: world.Nothing}
}

func sortIDs(ids []world.ObjID) {
	for i := 1; i < len(ids); i++ {
		for j := i; j > 0 && ids[j] < ids[j-1]; j-- {
			ids[j], ids[j-1] = ids[j-1], ids[j]
		}
	}
}
