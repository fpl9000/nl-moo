// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package session

// This file connects and disconnects players: one session per player
// (§9.2), the engine's notices "Fran has connected." and "Fran has
// disconnected." with the trip home on disconnecting (§10, item 4), and the
// diagnostics a player missed while away (§7.4, "Diagnostics").

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/fpl9000/nl-moo/internal/engine"
	"github.com/fpl9000/nl-moo/internal/world"
)

// maxMissedDiagnostics is how many diagnostics recorded while a player was
// away are shown when they connect, newest last (§7.4, decided Dec 21,
// 2026).
const maxMissedDiagnostics = 10

// banner is the login banner: a short AGPLv3 notice with a link to the
// server's source, which a modified server points at its own copy with
// source_url, because the AGPL (section 13) requires it to offer its source
// to the people who use it over a network.
func (s *Server) banner() string {
	return s.bannerText() + "\n" + s.loginCommands()
}

// bannerText is the banner without the login prompt's list of commands,
// which is what an SSH session shows, its player being connected already
// (§9.2, "Banners appear on both").
func (s *Server) bannerText() string {
	var b strings.Builder
	b.WriteString("Welcome to NL-MOO.\n")
	b.WriteString("This server is free software under the GNU Affero General Public License,\n")
	b.WriteString("version 3, and comes with ABSOLUTELY NO WARRANTY.\n")
	if u := s.opt.Config.SourceURL; u != "" {
		fmt.Fprintf(&b, "Its source code is at %s\n", u)
	}
	return b.String()
}

// Authenticate checks a player's name and password, as connect does and as
// the SSH listener's password check does (§9.2, "SSH login is by
// password"): the name is found without regard to case among players'
// names and aliases, and the password is checked against the player's
// argon2id hash in players (§13.4). remote, the client's address, goes
// into the log line of a failure, which never holds the password.
func (s *Server) Authenticate(name, pw, remote string) (world.ObjID, bool) {
	w := s.opt.Engine.Snapshot().World
	p := FindPlayer(w, name)
	acct, ok := w.Account(p)
	if p == world.Nothing || !ok {
		// The name is not logged: a player who typed their password
		// where the name goes would otherwise put it in the log.
		s.log.Printf("session %s: failed login with a name that is no player's", remote)
		return world.Nothing, false
	}
	good, err := s.opt.Verify(pw, acct.PwHash)
	if err != nil {
		s.log.Printf("session %s: checking the password of %v: %v", remote, p, err)
	}
	if !good {
		s.log.Printf("session %s: failed login as %s", remote, nameOf(w, p))
		return world.Nothing, false
	}
	return p, true
}

// loginPreauth connects the player an SSH login authenticated. The player
// is looked up again, because a wizard could have recycled it between the
// password check and the start of the session; then it returns false, and
// the session ends.
func (s *Server) loginPreauth(sess *Session, player world.ObjID) bool {
	if _, ok := s.opt.Engine.Snapshot().World.Account(player); !ok {
		sess.writeDirect(badLogin)
		return false
	}
	s.login(sess, player)
	return true
}

// loginCommands says what may be typed before connecting.
func (s *Server) loginCommands() string {
	if s.opt.Config.OpenRegistration {
		return `Type "connect <name> <password>" to connect, "create <name> <password>" to make a new player, "help" for help, or "quit" to leave.`
	}
	return `Type "connect <name> <password>" to connect, "help" for help, or "quit" to leave.`
}

// login connects sess as player. If the player already has a session, the
// new one replaces it, and nobody else is told anything (§9.2, "One session
// per player"). Otherwise the player's room hears "Fran has connected." and
// the player is shown the diagnostics recorded since they were last seen.
// Either way the player reads "*** Connected ***" and a look at the room.
func (s *Server) login(sess *Session, player world.ObjID) {
	s.connMu.Lock()
	locked := true
	unlock := func() {
		if locked {
			s.connMu.Unlock()
			locked = false
		}
	}
	defer unlock()
	now := s.opt.Now()
	s.mu.Lock()
	old := s.sessions[player]
	s.sessions[player] = sess
	q := s.opt.Bus.Attach(player) // the old session's queue, if there was one
	s.mu.Unlock()

	sess.mu.Lock()
	sess.player, sess.queue = player, q
	sess.connectedAt, sess.lastInput = now, now
	sess.mu.Unlock()

	w := s.opt.Engine.Snapshot().World
	name := nameOf(w, player)
	if old != nil {
		old.replace()
		s.log.Printf("session %s: %s (%v) connected, replacing the session from %s", sess.remote, name, player, old.remote)
		unlock()
		sess.tell("*** Connected ***")
		sess.runLine("look")
		return
	}
	s.log.Printf("session %s: %s (%v) connected", sess.remote, name, player)

	// The diagnostics recorded since the player was last seen, read before
	// last_seen moves on.
	var since time.Time
	if a, ok := w.Account(player); ok && a.LastSeen != "" {
		since, _ = time.Parse(time.RFC3339Nano, a.LastSeen)
	}
	diags, older, err := s.opt.Store.RecipientEventsSince(s.ctx(), player, engine.EventDiagnostic, since, maxMissedDiagnostics)
	if err != nil {
		s.log.Printf("session %s: reading the diagnostics of %v: %v", sess.remote, player, err)
	}

	_, err = s.opt.Engine.Do(s.ctx(), func(w *world.World) (engine.Change, error) {
		var events []world.Event
		if o, ok := w.Object(player); ok && o.Location != world.Nothing {
			events = append(events, noticeEvent(EventConnected, w, player, o.Location, "{this} has connected.", player))
		}
		if err := touchLastSeen(w, player, now); err != nil {
			return engine.Change{}, err
		}
		return engine.Change{Events: events, SavedBy: player}, nil
	})
	if err != nil {
		s.log.Printf("session %s: recording the connection of %v: %v", sess.remote, player, err)
	}
	unlock()

	sess.tell("*** Connected ***")
	if older > 0 || len(diags) > 0 {
		sess.tell(missedHeader(len(diags), older))
		for _, d := range diags {
			var p struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(d.Payload, &p)
			sess.tell(fmt.Sprintf("[diagnostic] %s %s", d.Time.UTC().Format("2006-01-02 15:04 MST"), p.Text))
		}
	}
	sess.runLine("look")
}

// missedHeader introduces the diagnostics shown at login: "While you
// were away, 12 diagnostics were recorded; here are the newest 10:".
func missedHeader(shown, older int) string {
	total := shown + older
	h := fmt.Sprintf("While you were away, %d diagnostics were recorded", total)
	if total == 1 {
		h = "While you were away, 1 diagnostic was recorded"
	}
	if older > 0 {
		h += fmt.Sprintf("; here are the newest %d", shown)
	}
	return h + ":"
}

// touchLastSeen sets players.last_seen to now (§5).
func touchLastSeen(w *world.World, player world.ObjID, now time.Time) error {
	a, ok := w.Account(player)
	if !ok {
		return nil // a player with no account cannot have connected
	}
	a.LastSeen = now.UTC().Format(time.RFC3339Nano)
	return w.SetAccount(player, a)
}

// logout disconnects sess's player, unless another session has replaced
// it: the player's room hears "Fran has disconnected.", the engine sends
// the player home, a move that M12 will let fire hooks with caller #-1
// (§10, item 4; §4.3), and last_seen is set, so the next login shows only
// the diagnostics recorded after this.
func (s *Server) logout(sess *Session) {
	sess.mu.Lock()
	player, replaced := sess.player, sess.replaced
	sess.mu.Unlock()
	if player == world.Nothing || replaced {
		return
	}
	s.connMu.Lock()
	defer s.connMu.Unlock()
	s.mu.Lock()
	if s.sessions[player] != sess {
		s.mu.Unlock()
		return
	}
	delete(s.sessions, player)
	s.opt.Bus.Detach(player)
	s.mu.Unlock()

	now := s.opt.Now()
	_, err := s.opt.Engine.Do(s.ctx(), func(w *world.World) (engine.Change, error) {
		// A player who connected again in the meantime stays where they are.
		if s.connected(player) {
			return engine.Change{}, nil
		}
		o, ok := w.Object(player)
		if !ok {
			return engine.Change{}, nil // recycled meanwhile
		}
		var events []world.Event
		from := o.Location
		if from != world.Nothing {
			events = append(events, noticeEvent(EventDisconnected, w, player, from, "{this} has disconnected."))
		}
		acc := s.opt.Engine.NewAcceptor(w)
		if home := homeOf(w, player, from, world.Nothing, acc); home != world.Nothing && home != from {
			if err := w.Move(player, home); err != nil {
				return engine.Change{}, err
			}
			b, _ := json.Marshal(map[string]any{
				"object": player.String(), "from": from.String(), "to": home.String(), "by": world.Nothing.String(),
			})
			events = append(events, world.Event{Kind: engine.EventMoved, Actor: player, Room: home, Recipient: world.Nothing, Payload: b})
		}
		if err := touchLastSeen(w, player, now); err != nil {
			return engine.Change{}, err
		}
		return engine.Change{Events: events, SavedBy: player, Accept: acc}, nil
	})
	if err != nil {
		s.log.Printf("session %s: recording the disconnection of %v: %v", sess.remote, player, err)
	}
	s.log.Printf("session %s: %s (%v) disconnected", sess.remote, nameOf(s.opt.Engine.Snapshot().World, player), player)
}
