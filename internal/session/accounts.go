// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package session

// This file holds what the account commands share (§9.2, "Accounts"):
// finding a player by name anywhere, the rules for a player's name, and the
// one creation path that @make-player and open registration both use.

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fpl9000/nl-moo/internal/bootstrap"
	"github.com/fpl9000/nl-moo/internal/world"
)

// FindPlayer finds a player anywhere in the world by name or alias, without
// regard to case, as connect, page and the wizard commands do (§9.2). It
// returns Nothing when no player has that name. Names are unique among
// players, so at most one can match, except in a world whose names were
// made before the rule; then the lowest-numbered player wins.
func FindPlayer(w *world.World, name string) world.ObjID {
	want := strings.ToLower(strings.TrimSpace(name))
	if want == "" {
		return world.Nothing
	}
	for _, id := range w.ObjectIDs() {
		o, _ := w.Object(id)
		if !o.Flags.Has(world.FlagPlayer) {
			continue
		}
		for _, n := range append([]string{o.Name}, o.Aliases...) {
			if strings.ToLower(n) == want {
				return id
			}
		}
	}
	return world.Nothing
}

// CheckPlayerName applies the rules for a new player's name (§9.2,
// "Names"): one word of letters, digits, - and _, from 2 to 20 characters,
// not starting with a digit, not me or here, and different, ignoring case,
// from every other player's name and aliases. It returns the reason a name
// is refused, or "" if it is accepted.
func CheckPlayerName(w *world.World, name string) string {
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
		return fmt.Sprintf("%q cannot be a player's name, because the parser gives it a meaning of its own.", name)
	}
	if FindPlayer(w, name) != world.Nothing {
		return fmt.Sprintf("There is already a player named %s.", name)
	}
	return ""
}

// NewPlayer creates a player: a child of $player with the Player flag set
// and the Programmer flag clear, owning itself, in $player_start, which is
// also its home, with an account holding the password hash and quota
// (§9.2, "One creation path"). It finishes with world.InitPlayer, the code
// the bootstrap uses for #2. It checks no permissions and no name rules;
// the commands do that first.
func NewPlayer(w *world.World, name, pwHash string, quota int) (world.ObjID, error) {
	proto, err := bootstrap.SystemName(w, "player")
	if err != nil {
		return world.Nothing, err
	}
	start, err := bootstrap.SystemName(w, "player_start")
	if err != nil {
		return world.Nothing, err
	}
	// An owner of Nothing makes the new object its own owner.
	id, err := w.Create(proto, world.Nothing, name, world.FlagPlayer)
	if err != nil {
		return world.Nothing, err
	}
	if err := w.InitPlayer(id, start, world.Account{PwHash: pwHash, Quota: quota}); err != nil {
		return world.Nothing, err
	}
	return id, nil
}

// homeOf returns where a disconnecting player is sent (§10, item 4): the
// player's home property when it names a live object that may hold
// players, and otherwise $player_start, or Nothing if that is gone too.
func homeOf(w *world.World, player world.ObjID) world.ObjID {
	canHold := func(id world.ObjID) bool {
		o, ok := w.Object(id)
		return ok && o.Flags&(world.FlagRoom|world.FlagVehicle) != 0
	}
	if p, _, err := w.LookupProp(player, "home"); err == nil {
		var s string
		if json.Unmarshal(p.Value, &s) == nil {
			if id, err := world.ParseObjID(s); err == nil && canHold(id) {
				return id
			}
		}
	}
	if id, err := bootstrap.SystemName(w, "player_start"); err == nil && canHold(id) {
		return id
	}
	return world.Nothing
}

// nameOf is an object's name, or its number when it has none.
func nameOf(w *world.World, id world.ObjID) string {
	if o, ok := w.Object(id); ok && o.Name != "" {
		return o.Name
	}
	return id.String()
}
