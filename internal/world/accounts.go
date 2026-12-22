// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package world

import (
	"fmt"
	"slices"
)

// This file holds players' accounts: the rows of the players table of §5,
// apart from the player object itself. An account holds what a player needs
// that is not world state any method may see: the hash of the password that
// connect checks (§9.2), and the object quota (§12.5).
//
// The World keeps the accounts so that the whole database is in memory, as
// §5 says, and so that there is one record of each quota: players.quota is
// the only record of a player's quota (§4.1), and the read-only quota
// property, the validator's create check (§7.3, check 3) and @quota all
// read it here. Wizard and Programmer status are not in an account: the
// flags on the player object are their only records (§4.1, §5).

// Account is one player's row in the players table (§5).
type Account struct {
	// PwHash is the player's password, hashed with argon2id (§13.4) in the
	// encoded form that internal/password produces. It is never logged, and
	// nothing that builds an event, an executions row or a snapshot reads it
	// (§9.2, "Passwords").
	PwHash string
	// Quota is the most objects the player may own at once (§12.5). How
	// many they own is counted, never stored (OwnedCount).
	Quota int
	// LastSeen is when the player last connected, as an RFC 3339 time in
	// UTC, or "" if never. The session layer (M6) maintains it.
	LastSeen string
}

// Account returns p's account. The second result is false if p has none.
func (w *World) Account(p PlayerID) (Account, bool) {
	a, ok := w.accounts[p]
	return a, ok
}

// AccountIDs returns the players that have accounts, in increasing order.
func (w *World) AccountIDs() []ObjID {
	return sortedKeys(w.accounts)
}

// Quota returns p's object quota, the players.quota column of §5. It makes a
// World a contract.QuotaSource, so the validator's create check reads the
// one record of each quota (§4.1). A player without an account has no quota
// on record, which is an error rather than a default, so that a missing row
// is noticed instead of quietly granting the default.
func (w *World) Quota(p PlayerID) (int, error) {
	a, ok := w.accounts[p]
	if !ok {
		return 0, fmt.Errorf("%w: %v", ErrNoAccount, p)
	}
	return a.Quota, nil
}

// SetAccount creates or replaces p's account. p must be a live player, the
// password hash non-empty and the quota not negative. It checks no
// permissions: who may change a quota (@quota) or a password (@password,
// @newpassword) is decided by the commands of M6 and M7.
func (w *World) SetAccount(p PlayerID, a Account) error {
	if _, err := w.livePlayer(p); err != nil {
		return err
	}
	if err := checkAccount(p, a); err != nil {
		return err
	}
	w.accounts[p] = a
	return nil
}

// checkAccount checks an account's own fields.
func checkAccount(p PlayerID, a Account) error {
	switch {
	case a.PwHash == "":
		return fmt.Errorf("%w: the account of %v has no password hash", ErrInconsistent, p)
	case a.Quota < 0:
		return fmt.Errorf("%w: the account of %v has a negative quota", ErrInconsistent, p)
	}
	return nil
}

// InitPlayer finishes setting up the player object p as a player of the
// world: it puts p in start, makes start p's home by writing p's own value
// of the home property, and gives p an account (§9.2, "Accounts"; §12.1).
// The bootstrap uses it for #2, and M6's @make-player and open registration
// are to use it for every other player, after creating the object as a
// child of $player with the Player flag and owning itself, so that there is
// one creation path, as §9.2 asks. p must be a live player object, start a
// live object that p may be in (a room or vehicle), and p must inherit a
// home property; nothing here checks permissions.
func (w *World) InitPlayer(p PlayerID, start ObjID, a Account) error {
	// Three changes, made on a fork and adopted only if all succeed, so a
	// failure leaves w as it was, like every other mutator.
	return w.atomically(func(f *World) error {
		if _, err := f.livePlayer(p); err != nil {
			return err
		}
		if err := f.Move(p, start); err != nil {
			return err
		}
		if err := f.SetProp(p, "home", JSONValue(`"`+start.String()+`"`)); err != nil {
			return fmt.Errorf("home of %v: %w", p, err)
		}
		return f.SetAccount(p, a)
	})
}

// sortedKeys returns the keys of a map keyed by ObjID in increasing order.
func sortedKeys[V any](m map[ObjID]V) []ObjID {
	ids := make([]ObjID, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}
