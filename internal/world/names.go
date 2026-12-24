// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package world

// This file holds the rules for players' names (§9.2, "Names"), which every
// path that names a player applies: @make-player and open registration when
// they create one, and every change to a player's name or aliases, a
// wizard's included (§4.4, "Players' names"). Keeping them here, beside the
// mutators, means the validator and the session commands apply one set of
// rules.

import (
	"fmt"
	"strings"
)

// PlayerNameProblem returns why name may not be the name, or one of the
// aliases, of the player p, or "" if it may. Pass Nothing for p when the
// player does not exist yet. The rules (§9.2, "Names"): one word of
// letters, digits, - and _, from 2 to 20 characters, not starting with a
// digit, not me or here, and different, ignoring case, from the name and
// every alias of every other player, because connect, page and whisper
// find players by name and alias. p's own name and aliases do not count
// against it, so a player may be renamed to a different capitalization of
// their own name, or given an alias that is already their name.
//
// The text is written to be shown to whoever asked for the name.
func (w *World) PlayerNameProblem(p ObjID, name string) string {
	if len(name) < 2 || len(name) > 20 {
		return "A player's name must be 2 to 20 characters long."
	}
	for i, c := range name {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '-', c == '_':
		case c >= '0' && c <= '9':
			if i == 0 {
				return "A player's name may not start with a digit."
			}
		default:
			return "A player's name may use only letters, digits, - and _."
		}
	}
	switch strings.ToLower(name) {
	case "me", "here":
		return fmt.Sprintf("%q is a word the parser uses, so it cannot be a player's name.", name)
	}
	if other := w.playerNamed(name, p); other != Nothing {
		return fmt.Sprintf("There is already a player named %s.", name)
	}
	return ""
}

// playerNamed returns the lowest-numbered player other than except whose
// name or one of whose aliases is name, ignoring case, or Nothing.
func (w *World) playerNamed(name string, except ObjID) ObjID {
	want := strings.ToLower(name)
	for _, id := range w.ObjectIDs() {
		if id == except {
			continue
		}
		o := w.objects[id]
		if !o.Flags.Has(FlagPlayer) {
			continue
		}
		if strings.ToLower(o.Name) == want {
			return id
		}
		for _, a := range o.Aliases {
			if strings.ToLower(a) == want {
				return id
			}
		}
	}
	return Nothing
}

// playerNamesProblem applies PlayerNameProblem to each of names, as the
// name or aliases of p, and returns the first problem found, or "".
func (w *World) playerNamesProblem(p ObjID, names []string) string {
	for _, n := range names {
		if why := w.PlayerNameProblem(p, n); why != "" {
			return why
		}
	}
	return ""
}
