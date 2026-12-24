// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package session

// This file holds whisper, a built-in without @ (§9.3, "Built-ins without
// @"; decided Dec 24, 2026). It was a mechanical method on #7 until writing
// the user guide showed two faults that no rule could fix: the parser split
// the line at the first preposition, so "whisper meet me in the hall to
// Bob" never reached the rule whole, and a rule cannot tell whether a
// player is connected, so a whisper to a player who was not was reported
// as sent. page became a built-in for the same kind of reason.

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"github.com/fpl9000/nl-moo/internal/engine"
	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/world"
)

// whisperUsage is what whisper says when it is given nothing at all.
const whisperUsage = "Usage: whisper <message> to <player>"

// splitWhisper splits whisper's arguments into the message and the player:
// the player is the last word, and the word before it must be "to" or
// "at", the words of the preposition group whisper's signature used when
// it was a method (§9.1, step 3). Any earlier "to", "in" or other
// preposition belongs to the message, which is everything before that
// last "to", as typed apart from surrounding white space. A player's name
// and aliases are one word each (§9.2, "Names"), so the player is never
// more than one word. ok is false when the line does not end in "to" and
// a word.
func splitWhisper(args string) (msg, player string, ok bool) {
	s := strings.TrimRightFunc(args, unicode.IsSpace)
	// The last word.
	i := strings.LastIndexFunc(s, unicode.IsSpace)
	if i < 0 {
		return "", "", false
	}
	player = s[i+1:]
	rest := strings.TrimRightFunc(s[:i], unicode.IsSpace)
	// The word before it, which must be the preposition.
	j := strings.LastIndexFunc(rest, unicode.IsSpace)
	prep := rest[j+1:]
	if !strings.EqualFold(prep, "to") && !strings.EqualFold(prep, "at") {
		return "", "", false
	}
	if j < 0 {
		return "", player, true // "to Bob": no message
	}
	return strings.TrimSpace(rest[:j]), player, true
}

// whisperTarget finds the player that phrase names for a whisper from me,
// matched in me's reach as the parser matches an object phrase (§9.1,
// step 4), and returns why the whisper cannot go to them, or "".
func whisperTarget(w *world.World, me world.ObjID, phrase string) (world.ObjID, string) {
	r := mech.MatchObject(w, me, phrase, mech.MatchOptions{})
	to := r.Obj
	if r.Ambiguous() {
		// A phrase that names a player and a thing, such as "b" beside
		// Bob and a brass lamp, means the player: only players can hear.
		to = world.Nothing
		for _, c := range r.Candidates {
			if o, ok := w.Object(c); ok && o.Flags.Has(world.FlagPlayer) {
				if to != world.Nothing {
					return world.Nothing, fmt.Sprintf("Which %s do you mean?", phrase)
				}
				to = c
			}
		}
	}
	if to == world.Nothing {
		// Someone by that name elsewhere is not here; anything else is
		// not anywhere.
		if p := FindPlayer(w, phrase); p != world.Nothing && p != me {
			return world.Nothing, fmt.Sprintf("%s is not here.", nameOf(w, p))
		}
		return world.Nothing, fmt.Sprintf("I see no %s here.", phrase)
	}
	o, _ := w.Object(to)
	switch {
	case to == me:
		return world.Nothing, "You can't whisper to yourself."
	case !o.Flags.Has(world.FlagPlayer):
		return world.Nothing, capitalizeFirst(theName(w, to)) + " can't hear you."
	}
	if me, ok := w.Object(me); !ok || o.Location != me.Location {
		return world.Nothing, fmt.Sprintf("%s is not here.", nameOf(w, to))
	}
	return to, ""
}

// capitalizeFirst puts the first letter of s in upper case.
func capitalizeFirst(s string) string {
	for i, c := range s {
		return string(unicode.ToUpper(c)) + s[i+len(string(c)):]
	}
	return s
}

// whisper is "whisper <message> to <player>" (§9.3, "Built-ins without
// @"): it sends the message to one connected player in the same room, as
// a recipient-scoped line that nobody else sees and that fires no hook
// (§4.3), and tells the speaker it was sent. A player who is not
// connected gets nothing, and the speaker reads "Bob is not connected.",
// as page says.
func (s *Session) whisper(args string) bool {
	if strings.TrimSpace(args) == "" {
		s.tell(whisperUsage)
		return false
	}
	msg, phrase, ok := splitWhisper(args)
	switch {
	case !ok:
		s.tell("Whisper to whom?")
		return false
	case msg == "":
		s.tell("Whisper what?")
		return false
	}
	me := s.currentPlayer()
	// Checked first on a snapshot, so that whether the player is connected
	// is read outside the writer goroutine, as page does.
	snap := s.srv.opt.Engine.Snapshot().World
	to, why := whisperTarget(snap, me, phrase)
	switch {
	case why != "":
		s.tell(why)
		return false
	case !s.srv.connected(to):
		s.tell(fmt.Sprintf("%s is not connected.", nameOf(snap, to)))
		return false
	}
	s.do("whispering", func(w *world.World) (engine.Change, error) {
		line := func(recipient world.ObjID, text string) world.Event {
			b, _ := json.Marshal(map[string]any{"text": text})
			return world.Event{Kind: engine.EventMessage, Actor: me, Room: world.Nothing, Recipient: recipient, Payload: b}
		}
		// Matched again on the writer goroutine, against the world as it is
		// now (§9.1, "When names are matched"): the player may have left.
		to, why := whisperTarget(w, me, phrase)
		if why != "" {
			return engine.Change{Events: []world.Event{line(me, why)}, SavedBy: me}, nil
		}
		return engine.Change{Events: []world.Event{
			line(to, fmt.Sprintf("%s whispers, \"%s\"", nameOf(w, me), msg)),
			line(me, fmt.Sprintf("You whisper, \"%s\" to %s.", msg, nameOf(w, to))),
		}, SavedBy: me}, nil
	})
	return false
}
