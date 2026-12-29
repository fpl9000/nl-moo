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
	"strings"

	"github.com/fpl9000/nl-moo/internal/bootstrap"
	"github.com/fpl9000/nl-moo/internal/mech"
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
// "Names"; world.PlayerNameProblem): one word of letters, digits, - and _,
// from 2 to 20 characters, not starting with a digit, not me or here, and
// different, ignoring case, from every other player's name and aliases. It
// returns the reason a name is refused, or "" if it is accepted.
func CheckPlayerName(w *world.World, name string) string {
	return w.PlayerNameProblem(world.Nothing, name)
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

// homeOf returns where the engine sends a player it moves on its own: a
// disconnecting player (§10, item 4), or one inside an object being
// recycled (§9.3, "@recycle"). That is the player's home property when it
// names a live object that may hold players, other than avoid (the object
// being recycled, or Nothing), and the home's accept method admits the
// player (§4.3, "Refusing a move"; nl-moo issue 86). A player already at
// home, in from, stays there without asking, since nothing moves. Otherwise it is
// $player_start, which is never asked, so that the trip always ends
// somewhere, or Nothing if that is gone too. Without the check, a player
// could set their home to a locked room and get in by reconnecting.
//
// acc runs the accept method; the caller returns it in engine.Change so
// that the run is logged. A nil acc asks nothing.
func homeOf(w *world.World, player, from, avoid world.ObjID, acc *mech.Acceptor) world.ObjID {
	canHold := func(id world.ObjID) bool {
		o, ok := w.Object(id)
		return ok && o.Flags&(world.FlagRoom|world.FlagVehicle) != 0
	}
	start := world.Nothing
	if id, err := bootstrap.SystemName(w, "player_start"); err == nil && canHold(id) {
		start = id
	}
	if p, _, err := w.LookupProp(player, "home"); err == nil {
		var s string
		if json.Unmarshal(p.Value, &s) == nil {
			id, err := world.ParseObjID(s)
			if err == nil && id != avoid && canHold(id) && (id == start || id == from || acc == nil || acc.Admits(w, player, id)) {
				return id
			}
		}
	}
	if start == avoid {
		return world.Nothing
	}
	return start
}

// nameOf is an object's name, or its number when it has none.
func nameOf(w *world.World, id world.ObjID) string {
	if o, ok := w.Object(id); ok && o.Name != "" {
		return o.Name
	}
	return id.String()
}
