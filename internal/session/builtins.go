// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package session

// This file holds the built-in commands that M6 adds (§9.3): Go code, not
// methods, matched on the first word of a line before any method search
// (§9.1, "Built-in commands come first"). They are the account commands of
// §9.2 (@make-player, @wizard, @unwizard, @programmer, @unprogrammer,
// @password and @newpassword), the session setting @option, and the
// built-ins without @: page, whisper, who, quit and help. The table of built-ins
// below also lists M7's building commands, which are in building.go,
// show.go and program.go.
//
// A built-in that changes the world does so on the engine's writer
// goroutine (engine.Do), so it is stamped, persisted and logged like a
// method's change (§9.3). A wizard-only built-in reads the typing player's
// Wizard flag there, when the command runs, and refuses with "Only wizards
// may do that." before doing anything else (§9.3, "How wizard-only commands
// are enforced"). A quick check of the same flag on a snapshot comes first
// only so that a non-wizard cannot make the server hash passwords for
// nothing; the check on the writer is the one that counts.

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/fpl9000/nl-moo/internal/engine"
	"github.com/fpl9000/nl-moo/internal/world"
)

// builtin handles a built-in command. args is the line after the command's
// name, trimmed. It returns true when the session should end.
type builtin func(s *Session, args string) bool

// builtins maps each built-in's name, in lower case, to its handler. A line
// whose first word is one of these never reaches a method (§9.1).
var builtins map[string]builtin

func init() {
	builtins = map[string]builtin{
		"@make-player":  (*Session).makePlayer,
		"@wizard":       flagCommand(world.FlagWizard, true),
		"@unwizard":     flagCommand(world.FlagWizard, false),
		"@programmer":   flagCommand(world.FlagProgrammer, true),
		"@unprogrammer": flagCommand(world.FlagProgrammer, false),
		"@password":     (*Session).changePassword,
		"@newpassword":  (*Session).newPassword,
		"@option":       (*Session).option,
		// The building and reading built-ins of M7 (building.go, show.go,
		// program.go).
		"@dig":         (*Session).dig,
		"@chparent":    (*Session).chparent,
		"@recycle":     (*Session).recycle,
		"@perms":       (*Session).perms,
		"@chown":       (*Session).chown,
		"@freeze":      freezeCommand(true),
		"@unfreeze":    freezeCommand(false),
		"@quota":       (*Session).quota,
		"@rmprop":      (*Session).rmprop,
		"@rmmethod":    (*Session).rmmethod,
		"@show":        (*Session).show,
		"@methods":     (*Session).methods,
		"@props":       (*Session).props,
		"@program/raw": (*Session).programRaw,
		"page":         (*Session).page,
		"whisper":      (*Session).whisper,
		"who":          (*Session).whoCommand,
		"quit":         (*Session).quit,
		"help":         (*Session).help,
	}
}

// IsBuiltin reports whether a word names a built-in command, without
// regard to case.
func IsBuiltin(word string) bool {
	_, ok := builtins[strings.ToLower(word)]
	return ok
}

// notWizard is what a non-wizard reads from a wizard-only built-in (§9.3).
const notWizard = "Only wizards may do that."

// isWizardNow reads the typing player's Wizard flag on the latest snapshot.
func (s *Session) isWizardNow() bool {
	return s.srv.opt.Engine.Snapshot().World.IsWizard(s.currentPlayer())
}

// do runs a transaction for the session's player, telling the player about
// a server error.
func (s *Session) do(what string, fn func(w *world.World) (engine.Change, error)) bool {
	if _, err := s.srv.opt.Engine.Do(s.srv.ctx(), fn); err != nil {
		s.srv.fail(s, what, err)
		return false
	}
	return true
}

// makePlayer is "@make-player <name> [<password>]" (§9.2): a wizard creates
// a player, and when the password is omitted the server makes a random one
// and shows it to that wizard alone, never in a log.
func (s *Session) makePlayer(args string) bool {
	if !s.isWizardNow() {
		s.tell(notWizard)
		return false
	}
	f := strings.Fields(args)
	if len(f) < 1 || len(f) > 2 {
		s.tell("Usage: @make-player <name> [<password>]")
		return false
	}
	name := f[0]
	if why := CheckPlayerName(s.srv.opt.Engine.Snapshot().World, name); why != "" {
		s.tell(why)
		return false
	}
	pw, generated := "", false
	if len(f) == 2 {
		pw = f[1]
	} else {
		var err error
		if pw, err = s.srv.opt.Generate(); err != nil {
			s.srv.fail(s, "making a password", err)
			return false
		}
		generated = true
	}
	hash, err := s.srv.opt.Hash(pw)
	if err != nil {
		s.srv.fail(s, "hashing a password", err)
		return false
	}
	me := s.currentPlayer()
	var id world.ObjID
	reply := ""
	ok := s.do("creating a player", func(w *world.World) (engine.Change, error) {
		if !w.IsWizard(me) {
			reply = notWizard
			return engine.Change{}, nil
		}
		if why := CheckPlayerName(w, name); why != "" {
			reply = why
			return engine.Change{}, nil
		}
		var err error
		if id, err = NewPlayer(w, name, hash, s.srv.opt.Config.DefaultQuota); err != nil {
			return engine.Change{}, err
		}
		return engine.Change{Events: []world.Event{createdEvent(id, w, me)}, SavedBy: me}, nil
	})
	switch {
	case !ok:
	case reply != "":
		s.tell(reply)
	default:
		s.srv.log.Printf("session %s: %v made the player %s (%v)", s.remote, me, name, id)
		s.tell(fmt.Sprintf("Made the player %s (%v).", name, id))
		if generated {
			// A private line: told to this wizard's session only, never
			// written to the events log.
			s.tell(fmt.Sprintf("%s's password is: %s", name, pw))
		}
	}
	return false
}

// flagCommand makes @wizard, @unwizard, @programmer and @unprogrammer
// (§9.2): wizard commands that set or clear one flag on a player, each use
// recorded as a flag_set event with neither a room nor a recipient, which
// only wizards' world-wide subscriptions see, so that no change of
// wizardhood or programmer status is silent.
func flagCommand(flag world.ObjFlags, on bool) builtin {
	return func(s *Session, args string) bool {
		name := map[world.ObjFlags]string{world.FlagWizard: "wizard", world.FlagProgrammer: "programmer"}[flag]
		cmd := "@" + name
		if !on {
			cmd = "@un" + name
		}
		me := s.currentPlayer()
		f := strings.Fields(args)
		reply := ""
		ok := s.do("changing a flag", func(w *world.World) (engine.Change, error) {
			if !w.IsWizard(me) {
				reply = notWizard
				return engine.Change{}, nil
			}
			if len(f) != 1 {
				reply = fmt.Sprintf("Usage: %s <player>", cmd)
				return engine.Change{}, nil
			}
			p := FindPlayer(w, f[0])
			if p == world.Nothing {
				reply = fmt.Sprintf("There is no player named %s.", f[0])
				return engine.Change{}, nil
			}
			o, _ := w.Object(p)
			who := nameOf(w, p)
			if o.Flags.Has(flag) == on {
				if on {
					reply = fmt.Sprintf("%s is already a %s.", who, name)
				} else {
					reply = fmt.Sprintf("%s is not a %s.", who, name)
				}
				return engine.Change{}, nil
			}
			flags := o.Flags &^ flag
			if on {
				flags |= flag
			}
			if err := w.SetFlags(p, flags); err != nil {
				return engine.Change{}, err
			}
			b, _ := json.Marshal(map[string]any{
				"object": p.String(), "flag": name, "value": on, "by": me.String(),
			})
			if on {
				reply = fmt.Sprintf("%s is now a %s.", who, name)
			} else {
				reply = fmt.Sprintf("%s is no longer a %s.", who, name)
			}
			ev := world.Event{Kind: EventFlagSet, Actor: me, Room: world.Nothing, Recipient: world.Nothing, Payload: b}
			return engine.Change{Events: []world.Event{ev}, SavedBy: me}, nil
		})
		if ok {
			s.tell(reply)
		}
		return false
	}
}

// changePassword is "@password <old> <new>" (§9.2): any player changes
// their own password, after giving the current one.
func (s *Session) changePassword(args string) bool {
	f := strings.Fields(args)
	if len(f) != 2 {
		s.tell("Usage: @password <old password> <new password>")
		return false
	}
	me := s.currentPlayer()
	acct, ok := s.srv.opt.Engine.Snapshot().World.Account(me)
	if !ok {
		s.tell("You have no password to change.")
		return false
	}
	good, err := s.srv.opt.Verify(f[0], acct.PwHash)
	if err != nil {
		s.srv.log.Printf("session %s: checking the password of %v: %v", s.remote, me, err)
	}
	if !good {
		s.tell("That is not your current password. Nothing was changed.")
		return false
	}
	hash, err := s.srv.opt.Hash(f[1])
	if err != nil {
		s.srv.fail(s, "hashing a password", err)
		return false
	}
	reply := ""
	ok = s.do("changing a password", func(w *world.World) (engine.Change, error) {
		a, _ := w.Account(me)
		if a.PwHash != acct.PwHash {
			// Changed by a wizard, or another session, since it was checked.
			reply = "Your password was changed meanwhile. Nothing was changed; try again."
			return engine.Change{}, nil
		}
		a.PwHash = hash
		reply = "Your password is changed."
		return engine.Change{SavedBy: me}, w.SetAccount(me, a)
	})
	if ok {
		s.tell(reply)
	}
	return false
}

// newPassword is the wizard command "@newpassword <player> <new>" (§9.2).
func (s *Session) newPassword(args string) bool {
	if !s.isWizardNow() {
		s.tell(notWizard)
		return false
	}
	f := strings.Fields(args)
	if len(f) != 2 {
		s.tell("Usage: @newpassword <player> <new password>")
		return false
	}
	hash, err := s.srv.opt.Hash(f[1])
	if err != nil {
		s.srv.fail(s, "hashing a password", err)
		return false
	}
	me := s.currentPlayer()
	reply := ""
	ok := s.do("setting a password", func(w *world.World) (engine.Change, error) {
		if !w.IsWizard(me) {
			reply = notWizard
			return engine.Change{}, nil
		}
		p := FindPlayer(w, f[0])
		a, has := w.Account(p)
		if p == world.Nothing || !has {
			reply = fmt.Sprintf("There is no player named %s.", f[0])
			return engine.Change{}, nil
		}
		a.PwHash = hash
		reply = fmt.Sprintf("%s's password is changed.", nameOf(w, p))
		return engine.Change{SavedBy: me}, w.SetAccount(p, a)
	})
	if ok {
		s.tell(reply)
	}
	return false
}

// option is "@option", "@option width=N" and "@option colour=on|off"
// (§9.2): settings of this session, not world state, so they change nothing
// in the world and are lost when the session ends.
func (s *Session) option(args string) bool {
	if args == "" {
		s.mu.Lock()
		width, colour := s.optWidth, s.colour
		s.mu.Unlock()
		ws := "not set (the client's window, or 80)"
		if width > 0 {
			ws = strconv.Itoa(width)
		}
		cs := "off"
		if colour {
			cs = "on"
		}
		s.tell(fmt.Sprintf("width=%s (now %d)\ncolour=%s", ws, s.width(), cs))
		return false
	}
	for _, a := range strings.Fields(args) {
		key, val, found := strings.Cut(a, "=")
		key, val = strings.ToLower(key), strings.ToLower(val)
		switch {
		case !found:
			s.tell(fmt.Sprintf("Usage: @option width=<columns>, or @option colour=on or off (not %q).", a))
		case key == "width":
			n, err := strconv.Atoi(val)
			if err != nil || n < 20 || n > 1000 {
				s.tell("The width must be a number of columns from 20 to 1000.")
				continue
			}
			s.mu.Lock()
			s.optWidth = n
			s.mu.Unlock()
			s.tell(fmt.Sprintf("Lines are now wrapped at %d columns.", n))
		case key == "colour" || key == "color":
			switch val {
			case "on", "yes":
				s.mu.Lock()
				s.colour = true
				s.mu.Unlock()
				s.tell("Colour is on.")
			case "off", "no":
				s.mu.Lock()
				s.colour = false
				s.mu.Unlock()
				s.tell("Colour is off.")
			default:
				s.tell("Colour is on or off.")
			}
		default:
			s.tell(fmt.Sprintf("There is no option named %s. The options are width and colour.", key))
		}
	}
	return false
}

// page is "page <player> <message>" (§9.3, "Built-ins without @"): it finds
// a player anywhere and, if they are connected, sends them the message,
// each line a recipient-scoped event that fires no hook.
func (s *Session) page(args string) bool {
	name, msg, _ := strings.Cut(args, " ")
	msg = strings.TrimSpace(msg)
	if name == "" || msg == "" {
		s.tell("Usage: page <player> <message>")
		return false
	}
	me := s.currentPlayer()
	w := s.srv.opt.Engine.Snapshot().World
	to := FindPlayer(w, name)
	switch {
	case to == world.Nothing:
		s.tell(fmt.Sprintf("There is no player named %s.", name))
		return false
	case !s.srv.connected(to):
		s.tell(fmt.Sprintf("%s is not connected.", nameOf(w, to)))
		return false
	}
	s.do("paging", func(w *world.World) (engine.Change, error) {
		line := func(recipient world.ObjID, text string) world.Event {
			b, _ := json.Marshal(map[string]any{"text": text})
			return world.Event{Kind: engine.EventMessage, Actor: me, Room: world.Nothing, Recipient: recipient, Payload: b}
		}
		events := []world.Event{line(to, fmt.Sprintf("%s pages, \"%s\"", nameOf(w, me), msg))}
		if to != me {
			events = append(events, line(me, fmt.Sprintf("You page %s.", nameOf(w, to))))
		}
		return engine.Change{Events: events, SavedBy: me}, nil
	})
	return false
}

// whoCommand is "who" (§9.3): the connected players, with how long each
// has been connected and idle, as LambdaMOO's who did.
func (s *Session) whoCommand(string) bool {
	w := s.srv.opt.Engine.Snapshot().World
	now := s.srv.opt.Now()
	list := s.srv.who()
	var b strings.Builder
	fmt.Fprintf(&b, "%-20s %-14s %s\n", "Player", "Connected", "Idle")
	for _, e := range list {
		fmt.Fprintf(&b, "%-20s %-14s %s\n", nameOf(w, e.player), duration(now.Sub(e.since)), duration(now.Sub(e.lastInput)))
	}
	if len(list) == 1 {
		b.WriteString("1 player is connected.")
	} else {
		fmt.Fprintf(&b, "%d players are connected.", len(list))
	}
	s.tell(b.String())
	return false
}

// duration says how long, roughly, in LambdaMOO's style: "5 seconds",
// "3 minutes", "2 hours", "4 days".
func duration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	unit := func(n int, one string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %ss", n, one)
	}
	switch {
	case d < time.Minute:
		return unit(int(d/time.Second), "second")
	case d < time.Hour:
		return unit(int(d/time.Minute), "minute")
	case d < 24*time.Hour:
		return unit(int(d/time.Hour), "hour")
	}
	return unit(int(d/(24*time.Hour)), "day")
}

// quit is "quit" (§9.3): it ends the session. The session loop
// disconnects the player and says goodbye.
func (s *Session) quit(string) bool { return true }

// help is "help [<topic>]" (§9.3): text compiled into the server.
func (s *Session) help(args string) bool {
	s.tell(helpText(args))
	return false
}
