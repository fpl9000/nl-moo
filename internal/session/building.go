// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package session

// This file holds the building built-ins that M7 adds (§9.3): @dig,
// @chparent, @recycle, @perms, @chown, @quota, @freeze, @unfreeze,
// @rmprop and @rmmethod. The reading built-ins (@show, @methods, @props)
// are in show.go and @program/raw is in program.go; the helpers they all
// share are at the top of this file.
//
// Each runs on the engine's writer goroutine (engine.Do), matching the
// object names in its arguments in the same step that changes anything
// (§9.3, "Built-in commands and methods"), and checks the typing player
// against §4.4 with the rules in internal/world/perms.go, not with the
// validator, because a built-in has no contract. Each commits like any
// transaction, recording an event for each change so that nothing a
// building command does is silent in the events log. Events with neither
// a room nor a recipient are seen only by wizards' world-wide
// subscriptions (§10, "Event scope"), which are not built yet.

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/fpl9000/nl-moo/internal/bootstrap"
	"github.com/fpl9000/nl-moo/internal/engine"
	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/world"
)

// Event kinds the building built-ins record (§10). method_removed,
// prop_removed and object_recycled are named by §9.3; the others are
// M7's names for the changes §9.3 says are "recorded in the events log
// like a method's" without naming them.
const (
	EventMethodRemoved  = "method_removed"
	EventPropRemoved    = "prop_removed"
	EventObjectRecycled = "object_recycled"
	EventParentChanged  = "parent_changed"
	EventOwnerChanged   = "owner_changed"
	EventPermsChanged   = "perms_changed"
	EventQuotaSet       = "quota_set"
	EventMethodSaved    = "method_saved"
)

// notProgrammer is what a player with neither the Programmer nor the
// Wizard flag reads from @rmmethod (§9.3, "Who may program").
const notProgrammer = "Only programmers may do that."

// ---------------------------------------------------------------------------
// Shared helpers.

// matchArg matches an OBJECT argument of a built-in (§9.3, "Arguments of
// the other built-ins"): as @create matches its parent, so me, here, a name
// or alias of something in reach, or an object number or $name anywhere in
// the world. It returns the object, or Nothing and the reply that says why
// there is none.
func matchArg(w *world.World, me world.ObjID, phrase string) (world.ObjID, string) {
	phrase = strings.Join(strings.Fields(phrase), " ")
	if phrase == "" {
		return world.Nothing, "Which object?"
	}
	sys := func(name string) (world.ObjID, bool) {
		id, err := bootstrap.SystemName(w, name)
		return id, err == nil && w.IsLive(id)
	}
	r := mech.MatchObject(w, me, phrase, mech.MatchOptions{Anywhere: true, System: sys})
	if r.Ambiguous() {
		var names []string
		for _, c := range r.Candidates {
			names = append(names, named(w, c))
		}
		return world.Nothing, fmt.Sprintf("Which %s do you mean, %s? Type the command again with its number.",
			phrase, orList(names))
	}
	if r.Obj == world.Nothing {
		return world.Nothing, fmt.Sprintf("I see no %s here.", phrase)
	}
	return r.Obj, ""
}

// theName is an object's name as a sentence reads it, with its article
// when it takes one ("the brass lamp", "Fran"), rendered by the same
// template code as rules use, or its number when it cannot be rendered.
func theName(w *world.World, id world.ObjID) string {
	if !w.IsLive(id) {
		return id.String()
	}
	// The renderer capitalizes the first letter of a message, so the name
	// is rendered after two words that are then cut off, leaving its
	// article in lower case for the middle of a sentence.
	if s, ok := strings.CutPrefix(mech.RenderNotice(w, "X x {the(this)}", id, world.Nothing), "X x "); ok && s != "" {
		return s
	}
	return nameOf(w, id)
}

// named is theName with the object's number: "the brass lamp (#2077)".
// Nothing reads "nowhere".
func named(w *world.World, id world.ObjID) string {
	if id == world.Nothing {
		return "nowhere"
	}
	return fmt.Sprintf("%s (%v)", theName(w, id), id)
}

// capFirst capitalizes the article that begins s, for a sentence that
// starts with an object's name ("The brass lamp is frozen."). Only an
// article is capitalized, never a name, because the renderer never changes
// the case of a name (§4.5), so a player named "yduJ" keeps it.
func capFirst(s string) string {
	for _, a := range []string{"the ", "a ", "an ", "some "} {
		if strings.HasPrefix(s, a) {
			return strings.ToUpper(s[:1]) + s[1:]
		}
	}
	return s
}

// orList joins words as "a, b or c".
func orList(items []string) string { return joinList(items, "or") }

// andList joins words as "a, b and c".
func andList(items []string) string { return joinList(items, "and") }

func joinList(items []string, conj string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " " + conj + " " + items[len(items)-1]
}

// splitDotted splits "OBJECT.NAME" at its last dot, since a property or
// method name has no dot but an object's name may. ok is false when there
// is no dot, or either side is empty.
func splitDotted(s string) (obj, name string, ok bool) {
	i := strings.LastIndex(s, ".")
	if i <= 0 || i == len(s)-1 {
		return "", "", false
	}
	obj, name = strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:])
	return obj, name, obj != "" && name != ""
}

// cutWord splits s at the word kw, matched without regard to case and
// with white space on both sides: at its first occurrence, or at its last
// when last is set. ok is false when kw does not occur as a word there.
func cutWord(s, kw string, last bool) (before, after string, ok bool) {
	re := regexp.MustCompile(`(?i)\s+` + regexp.QuoteMeta(kw) + `\s+`)
	locs := re.FindAllStringIndex(s, -1)
	if len(locs) == 0 {
		return "", "", false
	}
	loc := locs[0]
	if last {
		loc = locs[len(locs)-1]
	}
	before, after = strings.TrimSpace(s[:loc[0]]), strings.TrimSpace(s[loc[1]:])
	return before, after, before != "" && after != ""
}

// event builds an event with neither a room nor a recipient, from a
// payload map.
func event(kind string, actor world.ObjID, payload map[string]any) world.Event {
	b, _ := json.Marshal(payload)
	return world.Event{Kind: kind, Actor: actor, Room: world.Nothing, Recipient: world.Nothing, Payload: b}
}

// noticeTo builds an engine notice (§10) of the given kind: text heard by
// the direct occupants of room, or by one recipient when room is Nothing.
func noticeTo(kind string, actor, room, recipient world.ObjID, text string, extra map[string]any) world.Event {
	p := map[string]any{"text": text, "exclude": []string{}, "personal": []string{}}
	for k, v := range extra {
		p[k] = v
	}
	b, _ := json.Marshal(p)
	return world.Event{Kind: kind, Actor: actor, Room: room, Recipient: recipient, Payload: b}
}

// movedEvent is the moved event (§10) of a move the engine makes, whose by
// is #-1: heard in the destination, or in the place left when the object
// went nowhere. It carries no text, so no player reads it.
func movedEvent(m world.Moved) world.Event {
	room := m.To
	if room == world.Nothing {
		room = m.From
	}
	b, _ := json.Marshal(map[string]any{
		"object": m.Obj.String(), "from": m.From.String(), "to": m.To.String(), "by": world.Nothing.String(),
	})
	return world.Event{Kind: engine.EventMoved, Actor: m.Obj, Room: room, Recipient: world.Nothing, Payload: b}
}

// checkQuota reports whether player p may make n more objects (§12.5),
// counting before any is made, as @dig asks. Wizards have no quota (a
// choice M2 recorded). The reply says why not.
func checkQuota(w *world.World, p world.PlayerID, n int) string {
	if w.IsWizard(p) {
		return ""
	}
	q, err := w.Quota(p)
	if err != nil {
		return "You have no quota."
	}
	room := q - w.OwnedCount(p)
	switch {
	case room >= n:
		return ""
	case room <= 0:
		return "You have no quota left."
	}
	return fmt.Sprintf("That needs quota for %d new objects, and you have room for %d. Nothing was made.", n, room)
}

// isProgrammer reports whether p has the Programmer or Wizard flag (§9.3,
// "Who may program").
func isProgrammer(w *world.World, p world.PlayerID) bool {
	o, ok := w.Object(p)
	return ok && o.Flags&(world.FlagProgrammer|world.FlagWizard) != 0
}

// frozenFor reports whether obj is frozen against p: it has the Frozen
// flag and p is not a wizard (§4.1).
func frozenFor(w *world.World, p world.PlayerID, obj world.ObjID) bool {
	o, ok := w.Object(obj)
	return ok && o.Flags.Has(world.FlagFrozen) && !w.IsWizard(p)
}

// build is the shape of most building built-ins: fn runs on the writer and
// returns the reply, the events and whether a method version was saved,
// and build tells the player the reply once the transaction has committed.
func (s *Session) build(what string, fn func(w *world.World, me world.ObjID) (reply string, ch engine.Change, err error)) {
	me := s.currentPlayer()
	reply := ""
	ok := s.do(what, func(w *world.World) (engine.Change, error) {
		r, ch, err := fn(w, me)
		reply = r
		if err != nil {
			return engine.Change{}, err
		}
		if ch.SavedBy == 0 {
			ch.SavedBy = me
		}
		return ch, nil
	})
	if ok && reply != "" {
		s.tell(reply)
	}
}

// refuse ends a building built-in with a reply and no change.
func refuse(reply string) (string, engine.Change, error) { return reply, engine.Change{}, nil }

// ---------------------------------------------------------------------------
// @dig.

// compass gives the messages of an exit named for a direction (§9.3,
// "@dig"): what the room it leaves hears ("leaves north") and what the room
// it reaches hears ("arrives from the south"). up and down read "goes up"
// and "arrives from below", and the reverse, which the design leaves open.
var compass = func() map[string][2]string {
	m := map[string][2]string{
		"up":   {"goes up", "arrives from below"},
		"down": {"goes down", "arrives from above"},
	}
	for _, p := range [][2]string{
		{"north", "south"}, {"east", "west"},
		{"northeast", "southwest"}, {"northwest", "southeast"},
	} {
		m[p[0]] = [2]string{"leaves " + p[0], "arrives from the " + p[1]}
		m[p[1]] = [2]string{"leaves " + p[1], "arrives from the " + p[0]}
	}
	return m
}()

// exitSpec is one exit of @dig's EXIT|RETURN-EXIT: a name and its aliases.
type exitSpec struct {
	name    string
	aliases []string
}

// parseExit reads "north,n" into an exitSpec.
func parseExit(s string) (exitSpec, bool) {
	var parts []string
	for _, p := range strings.Split(s, ",") {
		p = strings.Join(strings.Fields(p), " ")
		if p == "" {
			return exitSpec{}, false
		}
		parts = append(parts, p)
	}
	if len(parts) == 0 {
		return exitSpec{}, false
	}
	return exitSpec{name: parts[0], aliases: parts[1:]}, true
}

const digUsage = "Usage: @dig <room name>, or @dig <exit>[|<return exit>] to <room>, as in @dig north,n|south,s to Kitchen"

// dig is "@dig ROOM-NAME" and "@dig EXIT|RETURN-EXIT to ROOM" (§9.3,
// "Arguments of the other built-ins").
func (s *Session) dig(args string) bool {
	if args == "" {
		s.tell(digUsage)
		return false
	}
	spec, roomArg, isExit := cutWord(args, "to", false)
	s.build("digging", func(w *world.World, me world.ObjID) (string, engine.Change, error) {
		roomProto, err := bootstrap.SystemName(w, "room")
		if err != nil {
			return "", engine.Change{}, err
		}
		var events []world.Event
		var lines []string
		newRoom := func(name string) (world.ObjID, error) {
			id, err := w.Create(roomProto, me, name, world.FlagRoom)
			if err != nil {
				return world.Nothing, err
			}
			events = append(events, createdEvent(id, w, me))
			lines = append(lines, fmt.Sprintf("Made the room %s (%v).", name, id))
			return id, nil
		}

		if !isExit {
			// The first form: a room alone, in #-1.
			name := strings.Join(strings.Fields(args), " ")
			if err := w.CheckCreateChild(me, roomProto); err != nil {
				return refuse(fmt.Sprintf("You may not make children of %s.", named(w, roomProto)))
			}
			if why := checkQuota(w, me, 1); why != "" {
				return refuse(why)
			}
			if _, err := newRoom(name); err != nil {
				return "", engine.Change{}, err
			}
			return strings.Join(lines, "\n"), engine.Change{Events: events}, nil
		}

		// The second form: one or two exits, and perhaps a new room.
		out, back, two := strings.Cut(spec, "|")
		exit, ok1 := parseExit(out)
		var ret exitSpec
		ok2 := true
		if two {
			ret, ok2 = parseExit(back)
		}
		if !ok1 || !ok2 {
			return refuse(digUsage)
		}
		exitProto, err := bootstrap.SystemName(w, "exit")
		if err != nil {
			return "", engine.Change{}, err
		}
		meObj, _ := w.Object(me)
		here, ok := w.Object(meObj.Location)
		if !ok {
			return refuse("You are nowhere, so there is nowhere to put an exit.")
		}
		if !w.Controls(me, here.Owner) {
			return refuse(fmt.Sprintf("You may not add exits to %s.", named(w, here.ID)))
		}
		// ROOM: a number names an existing room; anything else is the
		// name of a new one.
		target, makeRoom := world.Nothing, false
		roomName := strings.Join(strings.Fields(roomArg), " ")
		if strings.HasPrefix(roomName, "#") {
			id, err := world.ParseObjID(roomName)
			o, live := w.Object(id)
			switch {
			case err != nil || !live:
				return refuse(fmt.Sprintf("There is no room %s.", roomName))
			case !o.Flags.Has(world.FlagRoom):
				return refuse(fmt.Sprintf("%s is not a room.", capFirst(named(w, id))))
			}
			target = id
			if two {
				if o, _ := w.Object(target); !w.Controls(me, o.Owner) {
					return refuse(fmt.Sprintf("You may not add exits to %s.", named(w, target)))
				}
			}
		} else {
			makeRoom = true
		}
		need := 1
		if two {
			need++
		}
		if makeRoom {
			need++
			if err := w.CheckCreateChild(me, roomProto); err != nil {
				return refuse(fmt.Sprintf("You may not make children of %s.", named(w, roomProto)))
			}
		}
		if err := w.CheckCreateChild(me, exitProto); err != nil {
			return refuse(fmt.Sprintf("You may not make children of %s.", named(w, exitProto)))
		}
		if why := checkQuota(w, me, need); why != "" {
			return refuse(why)
		}
		if makeRoom {
			if target, err = newRoom(roomName); err != nil {
				return "", engine.Change{}, err
			}
		}
		makeExit := func(e exitSpec, from, to world.ObjID) error {
			id, err := w.Create(exitProto, me, e.name, world.FlagExit)
			if err != nil {
				return err
			}
			if err := w.SetAliases(id, e.aliases); err != nil {
				return err
			}
			leave, arrive := "leaves", "arrives"
			if c, ok := compass[strings.ToLower(e.name)]; ok {
				leave, arrive = c[0], c[1]
			}
			for prop, v := range map[string]string{"destination": to.String(), "oleave_msg": leave, "oarrive_msg": arrive} {
				b, _ := json.Marshal(v)
				if err := w.SetProp(id, prop, b); err != nil {
					return fmt.Errorf("%v.%s: %w", id, prop, err)
				}
			}
			if err := w.Move(id, from); err != nil {
				return err
			}
			events = append(events, createdEvent(id, w, me), movedEvent(world.Moved{Obj: id, From: world.Nothing, To: from}))
			lines = append(lines, fmt.Sprintf("Made the exit %s (%v) from %s to %s.", e.name, id, named(w, from), named(w, to)))
			return nil
		}
		if err := makeExit(exit, here.ID, target); err != nil {
			return "", engine.Change{}, err
		}
		if two {
			if err := makeExit(ret, target, here.ID); err != nil {
				return "", engine.Change{}, err
			}
		}
		return strings.Join(lines, "\n"), engine.Change{Events: events}, nil
	})
	return false
}

// ---------------------------------------------------------------------------
// @chparent.

// chparent is "@chparent OBJECT to PARENT" (§9.3, "Changing a parent").
func (s *Session) chparent(args string) bool {
	objArg, parentArg, ok := cutWord(args, "to", true)
	if !ok {
		s.tell("Usage: @chparent <object> to <parent>")
		return false
	}
	s.build("changing a parent", func(w *world.World, me world.ObjID) (string, engine.Change, error) {
		obj, why := matchArg(w, me, objArg)
		if why != "" {
			return refuse(why)
		}
		parent, why := matchArg(w, me, parentArg)
		if why != "" {
			return refuse(why)
		}
		o, _ := w.Object(obj)
		if !w.Controls(me, o.Owner) {
			return refuse(fmt.Sprintf("You may not change the parent of %s.", theName(w, obj)))
		}
		if err := w.CheckCreateChild(me, parent); err != nil {
			return refuse(fmt.Sprintf("You may not make children of %s.", named(w, parent)))
		}
		if parent == obj {
			return refuse(fmt.Sprintf("%s cannot be a child of itself.", capFirst(named(w, obj))))
		}
		if slices.Contains(w.Descendants(obj), parent) {
			return refuse(fmt.Sprintf("%s cannot be a child of itself or of its own descendant, %s.",
				capFirst(named(w, obj)), named(w, parent)))
		}
		old := o.Parent
		if old == parent {
			return refuse(fmt.Sprintf("%s is already a child of %s.", capFirst(named(w, obj)), named(w, parent)))
		}
		removed, err := w.Chparent(obj, parent)
		var clash *world.ChparentClash
		if errors.As(err, &clash) {
			where := named(w, clash.Lower)
			if clash.Lower != obj {
				where += ", a descendant of " + theName(w, obj) + ","
			}
			more := ""
			switch clash.More {
			case 0:
			case 1:
				more = ", and 1 other property clashes"
			default:
				more = fmt.Sprintf(", and %d other properties clash", clash.More)
			}
			return refuse(fmt.Sprintf("%s is defined on %s and on %s, so %s cannot be a child of %s%s. Remove one of them first.",
				clash.Prop, where, named(w, clash.Upper), theName(w, obj), theName(w, parent), more))
		}
		if err != nil {
			return "", engine.Change{}, err
		}
		reply := fmt.Sprintf("%s is now a child of %s.", capFirst(named(w, obj)), named(w, parent))
		var gone []string
		var payload []map[string]string
		for _, r := range removed {
			if !slices.Contains(gone, r.Prop) {
				gone = append(gone, r.Prop)
			}
			payload = append(payload, map[string]string{"object": r.Obj.String(), "property": r.Prop})
		}
		if len(gone) > 0 {
			reply += fmt.Sprintf(" Removed the own values of %s.", andList(gone))
		}
		ev := event(EventParentChanged, me, map[string]any{
			"object": obj.String(), "from": old.String(), "to": parent.String(), "by": me.String(),
			"removed": payload,
		})
		return reply, engine.Change{Events: []world.Event{ev}}, nil
	})
	return false
}

// ---------------------------------------------------------------------------
// @recycle.

// recycle is "@recycle OBJECT" (§9.3, "Recycling an object").
func (s *Session) recycle(args string) bool {
	if args == "" {
		s.tell("Usage: @recycle <object>")
		return false
	}
	s.build("recycling", func(w *world.World, me world.ObjID) (string, engine.Change, error) {
		obj, why := matchArg(w, me, args)
		if why != "" {
			return refuse(why)
		}
		o, _ := w.Object(obj)
		switch {
		case !w.Controls(me, o.Owner):
			return refuse(fmt.Sprintf("You may not recycle %s.", theName(w, obj)))
		case frozenFor(w, me, obj):
			return refuse(fmt.Sprintf("%s is frozen.", capFirst(theName(w, obj))))
		case o.Flags.Has(world.FlagPlayer):
			return refuse("Players cannot be recycled.")
		}
		// Render what must be said while the object still exists.
		label := named(w, obj)
		vanish := mech.RenderNotice(w, "{the(this)} {conj(this, 'vanish')}.", obj, world.Nothing)
		if vanish == "" {
			vanish = capFirst(theName(w, obj)) + " vanishes."
		}
		room := w.RoomOf(obj)
		start, _ := bootstrap.SystemName(w, "player_start")
		home := func(p world.ObjID) world.ObjID {
			// A player inside goes home, or to $player_start when the
			// home is the recycled object or not valid (§9.3).
			h := homeOf(w, p)
			if h == obj || !w.IsLive(h) {
				h = start
			}
			if h == obj {
				return world.Nothing
			}
			return h
		}
		rep, err := w.Recycle(obj, home)
		if err != nil {
			return "", engine.Change{}, err
		}
		var events []world.Event
		extra := map[string]any{"object": obj.String(), "by": me.String()}
		if room != world.Nothing {
			events = append(events, noticeTo(EventObjectRecycled, me, room, world.Nothing, vanish, extra))
		} else {
			events = append(events, event(EventObjectRecycled, me, map[string]any{"object": obj.String(), "by": me.String()}))
		}
		lines := []string{fmt.Sprintf("Recycled %s.", label)}
		for _, c := range rep.Children {
			lines = append(lines, fmt.Sprintf("%s is now a child of %s.", capFirst(named(w, c)), named(w, rep.Parent)))
		}
		for _, m := range rep.SentHome {
			// Each player sent home from inside hears the notice before
			// they move.
			events = append(events, noticeTo(EventObjectRecycled, me, world.Nothing, m.Obj, vanish, extra), movedEvent(m))
		}
		for _, id := range rep.ToNowhere {
			lines = append(lines, fmt.Sprintf("Moved %s to nowhere.", named(w, id)))
			events = append(events, movedEvent(world.Moved{Obj: id, From: obj, To: world.Nothing}))
		}
		events = append(events, movedEvent(world.Moved{Obj: obj, From: rep.Location, To: world.Nothing}))
		return strings.Join(lines, "\n"), engine.Change{Events: events}, nil
	})
	return false
}

// ---------------------------------------------------------------------------
// @perms.

const permsUsage = "Usage: @perms <object>.<name> [property|method] <bits>, or @perms <object> f or -"

// parseBits reads BITS for a property ("rwc") or a method ("rx"), or "-"
// for none. ok is false for any other letter or a repeated one.
func parseBits(bits, allowed string) (int, bool) {
	if bits == "-" {
		return 0, true
	}
	n := 0
	for _, c := range bits {
		i := strings.IndexRune(allowed, unicode.ToLower(c))
		if i < 0 || n&(1<<i) != 0 {
			return 0, false
		}
		n |= 1 << i
	}
	return n, bits != ""
}

// propBits converts parseBits' result over "rwc" to PropPerms.
func propBits(n int) world.PropPerms {
	var p world.PropPerms
	if n&1 != 0 {
		p |= world.PropRead
	}
	if n&2 != 0 {
		p |= world.PropWrite
	}
	if n&4 != 0 {
		p |= world.PropCopy
	}
	return p
}

// methodBits converts parseBits' result over "rx" to MethodPerms.
func methodBits(n int) world.MethodPerms {
	var p world.MethodPerms
	if n&1 != 0 {
		p |= world.MethodRead
	}
	if n&2 != 0 {
		p |= world.MethodExec
	}
	return p
}

// bitsText shows a bit set, or "-" for none.
func bitsText(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// splitKind takes a trailing "property" or "method" off a list of words,
// the word @perms and @chown need when a name is both (§9.3).
func splitKind(words []string) ([]string, string) {
	if n := len(words); n > 1 {
		if k := strings.ToLower(words[n-1]); k == "property" || k == "method" {
			return words[:n-1], k
		}
	}
	return words, ""
}

// nameTarget is what an OBJECT.NAME argument names on an object: a
// property, a method, or (when kind is "") whichever exists. It returns
// the kind, or a reply saying why it cannot be told.
func nameTarget(w *world.World, obj world.ObjID, name, kind, cmd string) (string, string) {
	hasProp := false
	if !world.IsReservedName(name) {
		_, _, err := w.LookupProp(obj, name)
		hasProp = err == nil
	}
	_, _, err := w.LookupMethod(obj, name)
	hasMethod := err == nil
	switch {
	case kind == "" && hasProp && hasMethod:
		return "", fmt.Sprintf("%s has both a property and a method named %s. Say which, as in %s %s.%s property ...",
			capFirst(theName(w, obj)), name, cmd, obj, name)
	case kind == "" && hasProp, kind == "property" && hasProp:
		return "property", ""
	case kind == "" && hasMethod, kind == "method" && hasMethod:
		return "method", ""
	case world.IsReservedName(name) && kind != "method":
		return "", fmt.Sprintf("%s is kept by the server and has no owner or permission bits of its own.", name)
	case kind == "property":
		return "", fmt.Sprintf("%s has no property named %s.", capFirst(theName(w, obj)), name)
	case kind == "method":
		return "", fmt.Sprintf("%s has no method named %s.", capFirst(theName(w, obj)), name)
	}
	return "", fmt.Sprintf("%s has no property or method named %s.", capFirst(theName(w, obj)), name)
}

// inheritsReply says that obj inherits a property or method from where it
// is defined (§9.3's wording for @rmmethod and @rmprop).
func inheritsReply(w *world.World, obj world.ObjID, name string, def world.ObjID) string {
	return fmt.Sprintf("%s inherits %s from %s.", capFirst(theName(w, obj)), name, named(w, def))
}

// perms is "@perms OBJECT.NAME [property|method] BITS" and "@perms OBJECT f"
// or "@perms OBJECT -" (§9.3, "Arguments of the other built-ins").
func (s *Session) perms(args string) bool {
	f := strings.Fields(args)
	if len(f) < 2 {
		s.tell(permsUsage)
		return false
	}
	bits := f[len(f)-1]
	words, kind := splitKind(f[:len(f)-1])
	target := strings.Join(words, " ")
	s.build("changing permissions", func(w *world.World, me world.ObjID) (string, engine.Change, error) {
		objArg, name, dotted := splitDotted(target)
		if !dotted {
			// The Fertile flag of an object.
			if kind != "" || (bits != "f" && bits != "F" && bits != "-") {
				return refuse(permsUsage)
			}
			obj, why := matchArg(w, me, target)
			if why != "" {
				return refuse(why)
			}
			if err := w.CheckSetFlag(me, obj, world.FlagFertile); err != nil {
				return refuse(fmt.Sprintf("You may not change the flags of %s.", theName(w, obj)))
			}
			o, _ := w.Object(obj)
			on := bits != "-"
			who := capFirst(theName(w, obj))
			if o.Flags.Has(world.FlagFertile) == on {
				if on {
					return refuse(fmt.Sprintf("%s is already fertile.", who))
				}
				return refuse(fmt.Sprintf("%s is not fertile.", who))
			}
			flags := o.Flags &^ world.FlagFertile
			if on {
				flags |= world.FlagFertile
			}
			if err := w.SetFlags(obj, flags); err != nil {
				return "", engine.Change{}, err
			}
			ev := event(EventFlagSet, me, map[string]any{"object": obj.String(), "flag": "fertile", "value": on, "by": me.String()})
			reply := who + " is now fertile."
			if !on {
				reply = who + " is no longer fertile."
			}
			return reply, engine.Change{Events: []world.Event{ev}}, nil
		}

		obj, why := matchArg(w, me, objArg)
		if why != "" {
			return refuse(why)
		}
		kind, why := nameTarget(w, obj, name, kind, "@perms")
		if why != "" {
			return refuse(why)
		}
		on := fmt.Sprintf("%s on %s", name, theName(w, obj))
		if kind == "property" {
			n, ok := parseBits(bits, "rwc")
			if !ok {
				return refuse("A property's bits are any of r, w and c, or - for none.")
			}
			o, _ := w.Object(obj)
			slot, local := o.Props[name]
			if !local {
				def, _ := w.DefiningObject(obj, name)
				return refuse(inheritsReply(w, obj, name, def))
			}
			if err := w.CheckChangePropInfo(me, obj, name); err != nil {
				return refuse(fmt.Sprintf("You may not change the permissions of %s.", on))
			}
			p := propBits(n)
			if slot.Perms == p {
				return refuse(fmt.Sprintf("%s already has the bits %s.", capFirst(on), bitsText(p.String())))
			}
			if err := w.SetPropInfo(obj, name, slot.Owner, p); err != nil {
				return "", engine.Change{}, err
			}
			ev := event(EventPermsChanged, me, map[string]any{"object": obj.String(), "property": name, "bits": p.String(), "by": me.String()})
			return fmt.Sprintf("%s now has the bits %s.", capFirst(on), bitsText(p.String())), engine.Change{Events: []world.Event{ev}}, nil
		}

		n, ok := parseBits(bits, "rx")
		if !ok {
			return refuse("A method's bits are any of r and x, or - for none.")
		}
		m, def, _ := w.LookupMethod(obj, name)
		if def != obj {
			return refuse(inheritsReply(w, obj, m.Name, def))
		}
		on = fmt.Sprintf("%s on %s", m.Name, theName(w, obj))
		if err := w.CheckProgramMethod(me, obj, m.Name); err != nil {
			if frozenFor(w, me, obj) {
				return refuse(fmt.Sprintf("%s is frozen.", capFirst(theName(w, obj))))
			}
			return refuse(fmt.Sprintf("You may not change the permissions of %s.", on))
		}
		p := methodBits(n)
		if p&world.MethodExec != 0 && actsAsPlayer(m) {
			return refuse(fmt.Sprintf("%s acts as the player who types it, so its x bit stays clear.", m.Name))
		}
		if m.Perms == p {
			return refuse(fmt.Sprintf("%s already has the bits %s.", capFirst(on), bitsText(p.String())))
		}
		// A change of bits is a new version of the method (plan M7,
		// "Method versions on @chown and @perms").
		m.Perms = p
		if err := w.SetMethod(obj, m); err != nil {
			return "", engine.Change{}, err
		}
		saved, _ := w.MethodByName(obj, m.Name)
		ev := event(EventPermsChanged, me, map[string]any{"object": obj.String(), "method": m.Name, "bits": p.String(),
			"version": saved.Version, "by": me.String()})
		return fmt.Sprintf("%s now has the bits %s (version %d).", capFirst(on), bitsText(p.String()), saved.Version),
			engine.Change{Events: []world.Event{ev}, SavedBy: me}, nil
	})
	return false
}

// actsAsPlayer reports whether m's contract sets runs_as "player".
func actsAsPlayer(m world.Method) bool {
	var c struct {
		RunsAs string `json:"runs_as"`
	}
	_ = json.Unmarshal(m.Contract, &c)
	return c.RunsAs == "player"
}

// ---------------------------------------------------------------------------
// @chown, @freeze, @unfreeze and @quota: the wizards' building commands.

// chown is "@chown OBJECT to PLAYER" and "@chown OBJECT.NAME [property|
// method] to PLAYER" (§9.3), wizard-only. The owners of an object's
// properties and methods do not change with it.
func (s *Session) chown(args string) bool {
	if !s.isWizardNow() {
		s.tell(notWizard)
		return false
	}
	targetArg, playerArg, ok := cutWord(args, "to", true)
	if !ok {
		s.tell("Usage: @chown <object> to <player>, or @chown <object>.<name> [property|method] to <player>")
		return false
	}
	words, kind := splitKind(strings.Fields(targetArg))
	target := strings.Join(words, " ")
	s.build("changing an owner", func(w *world.World, me world.ObjID) (string, engine.Change, error) {
		if !w.IsWizard(me) {
			return refuse(notWizard)
		}
		p := FindPlayer(w, playerArg)
		if p == world.Nothing {
			return refuse(fmt.Sprintf("There is no player named %s.", playerArg))
		}
		objArg, name, dotted := splitDotted(target)
		if !dotted {
			if kind != "" {
				return refuse("Usage: @chown <object> to <player>, or @chown <object>.<name> [property|method] to <player>")
			}
			obj, why := matchArg(w, me, target)
			if why != "" {
				return refuse(why)
			}
			o, _ := w.Object(obj)
			old := o.Owner
			if old == p {
				return refuse(fmt.Sprintf("%s already belongs to %s.", capFirst(named(w, obj)), named(w, p)))
			}
			if err := w.SetOwner(obj, p); err != nil {
				return "", engine.Change{}, err
			}
			ev := event(EventOwnerChanged, me, map[string]any{"object": obj.String(), "from": old.String(), "to": p.String(), "by": me.String()})
			return fmt.Sprintf("%s now belongs to %s.", capFirst(named(w, obj)), named(w, p)), engine.Change{Events: []world.Event{ev}}, nil
		}
		obj, why := matchArg(w, me, objArg)
		if why != "" {
			return refuse(why)
		}
		kind, why := nameTarget(w, obj, name, kind, "@chown")
		if why != "" {
			return refuse(why)
		}
		if kind == "property" {
			o, _ := w.Object(obj)
			slot, local := o.Props[name]
			if !local {
				def, _ := w.DefiningObject(obj, name)
				return refuse(inheritsReply(w, obj, name, def))
			}
			if err := w.SetPropInfo(obj, name, p, slot.Perms); err != nil {
				return "", engine.Change{}, err
			}
			ev := event(EventOwnerChanged, me, map[string]any{"object": obj.String(), "property": name,
				"from": slot.Owner.String(), "to": p.String(), "by": me.String()})
			return fmt.Sprintf("%s on %s now belongs to %s.", name, theName(w, obj), named(w, p)), engine.Change{Events: []world.Event{ev}}, nil
		}
		m, def, _ := w.LookupMethod(obj, name)
		if def != obj {
			return refuse(inheritsReply(w, obj, m.Name, def))
		}
		if actsAsPlayer(m) && !w.IsWizard(p) {
			return refuse(fmt.Sprintf("%s acts as the player who types it, so only a wizard may own it.", m.Name))
		}
		old := m.Owner
		if old == p {
			return refuse(fmt.Sprintf("%s on %s already belongs to %s.", m.Name, theName(w, obj), named(w, p)))
		}
		m.Owner = p
		if err := w.SetMethod(obj, m); err != nil {
			return "", engine.Change{}, err
		}
		saved, _ := w.MethodByName(obj, m.Name)
		ev := event(EventOwnerChanged, me, map[string]any{"object": obj.String(), "method": m.Name,
			"from": old.String(), "to": p.String(), "version": saved.Version, "by": me.String()})
		return fmt.Sprintf("%s on %s now belongs to %s (version %d).", m.Name, theName(w, obj), named(w, p), saved.Version),
			engine.Change{Events: []world.Event{ev}, SavedBy: me}, nil
	})
	return false
}

// freezeCommand makes @freeze and @unfreeze (§9.3), wizard-only, which set
// and clear an object's Frozen flag.
func freezeCommand(on bool) builtin {
	return func(s *Session, args string) bool {
		if !s.isWizardNow() {
			s.tell(notWizard)
			return false
		}
		cmd := "@freeze"
		if !on {
			cmd = "@unfreeze"
		}
		if args == "" {
			s.tell(fmt.Sprintf("Usage: %s <object>", cmd))
			return false
		}
		s.build("changing a flag", func(w *world.World, me world.ObjID) (string, engine.Change, error) {
			if !w.IsWizard(me) {
				return refuse(notWizard)
			}
			obj, why := matchArg(w, me, args)
			if why != "" {
				return refuse(why)
			}
			o, _ := w.Object(obj)
			who := capFirst(theName(w, obj))
			if o.Flags.Has(world.FlagFrozen) == on {
				if on {
					return refuse(who + " is already frozen.")
				}
				return refuse(who + " is not frozen.")
			}
			flags := o.Flags &^ world.FlagFrozen
			if on {
				flags |= world.FlagFrozen
			}
			if err := w.SetFlags(obj, flags); err != nil {
				return "", engine.Change{}, err
			}
			ev := event(EventFlagSet, me, map[string]any{"object": obj.String(), "flag": "frozen", "value": on, "by": me.String()})
			if on {
				return who + " is now frozen.", engine.Change{Events: []world.Event{ev}}, nil
			}
			return who + " is no longer frozen.", engine.Change{Events: []world.Event{ev}}, nil
		})
		return false
	}
}

// quota is "@quota" for every player, and the wizard-only "@quota PLAYER"
// and "@quota PLAYER is N" (§9.3; §12.5).
func (s *Session) quota(args string) bool {
	f := strings.Fields(args)
	if len(f) != 0 && len(f) != 1 && !(len(f) == 3 && strings.EqualFold(f[1], "is")) {
		s.tell("Usage: @quota, or (for wizards) @quota <player> or @quota <player> is <number>")
		return false
	}
	if len(f) > 0 && !s.isWizardNow() {
		s.tell(notWizard)
		return false
	}
	s.build("reading a quota", func(w *world.World, me world.ObjID) (string, engine.Change, error) {
		objects := func(n int) string {
			if n == 1 {
				return "1 object"
			}
			return fmt.Sprintf("%d objects", n)
		}
		if len(f) == 0 {
			q, err := w.Quota(me)
			if err != nil {
				return refuse("You have no quota.")
			}
			reply := fmt.Sprintf("Your quota is %d, and you own %s.", q, objects(w.OwnedCount(me)))
			if w.IsWizard(me) {
				reply += " A wizard's objects are not counted against a quota."
			}
			return refuse(reply)
		}
		if !w.IsWizard(me) {
			return refuse(notWizard)
		}
		p := FindPlayer(w, f[0])
		a, has := w.Account(p)
		if p == world.Nothing || !has {
			return refuse(fmt.Sprintf("There is no player named %s.", f[0]))
		}
		who := nameOf(w, p)
		if len(f) == 1 {
			return refuse(fmt.Sprintf("%s's quota is %d; %s owns %s.", who, a.Quota, who, objects(w.OwnedCount(p))))
		}
		n, err := strconv.Atoi(f[2])
		if err != nil || n < 0 || n > 1_000_000 {
			return refuse("A quota is a whole number from 0 to 1000000.")
		}
		a.Quota = n
		if err := w.SetAccount(p, a); err != nil {
			return "", engine.Change{}, err
		}
		ev := event(EventQuotaSet, me, map[string]any{"player": p.String(), "quota": n, "by": me.String()})
		return fmt.Sprintf("%s's quota is now %d; %s owns %s.", who, n, who, objects(w.OwnedCount(p))),
			engine.Change{Events: []world.Event{ev}}, nil
	})
	return false
}

// ---------------------------------------------------------------------------
// @rmprop and @rmmethod.

// rmprop is "@rmprop OBJECT.PROPERTY" (§9.3, "Removing a property").
func (s *Session) rmprop(args string) bool {
	objArg, name, ok := splitDotted(args)
	if !ok {
		s.tell("Usage: @rmprop <object>.<property>")
		return false
	}
	s.build("removing a property", func(w *world.World, me world.ObjID) (string, engine.Change, error) {
		if world.IsBuiltinProp(name) || world.IsReservedName(name) {
			return refuse(fmt.Sprintf("%s is built in and cannot be removed.", name))
		}
		obj, why := matchArg(w, me, objArg)
		if why != "" {
			return refuse(why)
		}
		o, _ := w.Object(obj)
		switch {
		case !w.Controls(me, o.Owner):
			return refuse(fmt.Sprintf("You may not remove properties from %s.", theName(w, obj)))
		case frozenFor(w, me, obj):
			return refuse(fmt.Sprintf("%s is frozen.", capFirst(theName(w, obj))))
		}
		def, err := w.DefiningObject(obj, name)
		if err != nil {
			return refuse(fmt.Sprintf("%s has no property named %s.", capFirst(theName(w, obj)), name))
		}
		if def != obj {
			return refuse(inheritsReply(w, obj, name, def))
		}
		cleared, err := w.RemoveProp(obj, name)
		if err != nil {
			return "", engine.Change{}, err
		}
		reply := fmt.Sprintf("Removed %s from %s", name, named(w, obj))
		switch len(cleared) {
		case 0:
			reply += "."
		case 1:
			reply += " and from 1 of its descendants."
		default:
			reply += fmt.Sprintf(" and from %d of its descendants.", len(cleared))
		}
		// The event carries no value, because the property may not have
		// been readable (§9.3).
		ev := event(EventPropRemoved, me, map[string]any{"object": obj.String(), "property": name, "by": me.String()})
		return reply, engine.Change{Events: []world.Event{ev}}, nil
	})
	return false
}

// rmmethod is "@rmmethod OBJECT.METHOD" (§9.3, "Removing a method").
func (s *Session) rmmethod(args string) bool {
	objArg, name, ok := splitDotted(args)
	s.build("removing a method", func(w *world.World, me world.ObjID) (string, engine.Change, error) {
		// The flag is checked before anything else, even the usage.
		if !isProgrammer(w, me) {
			return refuse(notProgrammer)
		}
		if !ok {
			return refuse("Usage: @rmmethod <object>.<method>")
		}
		obj, why := matchArg(w, me, objArg)
		if why != "" {
			return refuse(why)
		}
		o, _ := w.Object(obj)
		switch {
		case !w.Controls(me, o.Owner):
			return refuse(fmt.Sprintf("You may not remove methods from %s.", theName(w, obj)))
		case frozenFor(w, me, obj):
			return refuse(fmt.Sprintf("%s is frozen.", capFirst(theName(w, obj))))
		}
		if _, defined := w.MethodByName(obj, name); !defined {
			if real := w.MethodAliasOf(obj, name); real != "" {
				return refuse(fmt.Sprintf("%s has no method named %s; %s is an alias of %s.",
					capFirst(theName(w, obj)), name, name, real))
			}
			if m, def, err := w.LookupMethod(obj, name); err == nil {
				return refuse(inheritsReply(w, obj, m.Name, def))
			}
			return refuse(fmt.Sprintf("%s has no method named %s.", capFirst(theName(w, obj)), name))
		}
		m, err := w.RemoveMethod(obj, name)
		if err != nil {
			return "", engine.Change{}, err
		}
		ev := event(EventMethodRemoved, me, map[string]any{"object": obj.String(), "method": m.Name,
			"version": m.Version, "by": me.String()})
		return fmt.Sprintf("Removed %s from %s.", m.Name, named(w, obj)), engine.Change{Events: []world.Event{ev}}, nil
	})
	return false
}
