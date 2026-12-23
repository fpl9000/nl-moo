// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/fpl9000/nl-moo/internal/bootstrap"
	"github.com/fpl9000/nl-moo/internal/contract"
	"github.com/fpl9000/nl-moo/internal/password"
	"github.com/fpl9000/nl-moo/internal/store"
)

// runInit is "nl-moo init <db>": it creates a new world database holding the
// bootstrap world of design §12.1, and sets the password of #2, the first
// wizard, named Wizard (§12.1, "Its name and first password"):
//
//   - Run from a terminal, it asks for the password twice without echoing
//     it, and creates nothing if the two do not match.
//   - Run any other way, as from a script or with its input redirected, it
//     generates a random password and prints it once on standard output, as
//     @make-player does when no password is given (§9.2).
//
// Only the password's argon2id hash is stored, and the password itself is
// never logged or written anywhere else.
func runInit(args []string, c *console) int {
	demo := false
	path, status, ok := dbArgWith("init", "Creates a new world database at <db>, which must not exist yet, and sets the password of Wizard (#2).", args, c,
		func(fs *flag.FlagSet) {
			fs.BoolVar(&demo, "demo", false, "add a second room, exits between the two, a lamp and a chest, to try the world before the building commands exist")
		})
	if !ok {
		return status
	}
	// Check before asking for a password, so nobody types one for nothing.
	// store.Create checks again, without a gap, when it makes the file.
	if _, err := os.Stat(path); err == nil {
		fmt.Fprintf(c.stderr, "nl-moo init: %s already exists; nothing was changed\n", path)
		return exitFail
	}

	pw, generated, err := firstPassword(c)
	if err != nil {
		fmt.Fprintf(c.stderr, "nl-moo init: %v; no world was created\n", err)
		return exitFail
	}
	hash, err := password.Hash(pw)
	if err != nil {
		fmt.Fprintf(c.stderr, "nl-moo init: %v; no world was created\n", err)
		return exitFail
	}

	if err := createWorld(path, hash, demo); err != nil {
		fmt.Fprintf(c.stderr, "nl-moo init: %v; no world was created\n", err)
		return exitFail
	}

	fmt.Fprintf(c.stderr, "nl-moo init: created the world %s (objects #0 to #%d, schema version %d)\n",
		path, bootstrap.LastObject, store.SchemaVersion)
	if demo {
		fmt.Fprintln(c.stderr, "nl-moo init: added the demo objects: a garden north of the first room, the exits north and south, a brass lamp and an oak chest")
	}
	if generated {
		// The one place the password appears, so the operator can copy it.
		fmt.Fprintf(c.stdout, "The password of Wizard (#2) is: %s\n", pw)
		fmt.Fprintln(c.stdout, "It is shown only this once. Connect with \"connect Wizard <password>\" and change it with @password.")
	}
	return exitOK
}

// firstPassword gets #2's password: typed twice at a terminal, or generated.
// generated reports which.
func firstPassword(c *console) (pw string, generated bool, err error) {
	if !c.isTerminal() {
		pw, err := password.Generate()
		return pw, true, err
	}
	fmt.Fprint(c.stderr, "Password for Wizard (#2): ")
	first, err := c.readPassword()
	fmt.Fprintln(c.stderr) // the terminal did not echo the Enter key either
	if err != nil {
		return "", false, fmt.Errorf("reading the password: %w", err)
	}
	fmt.Fprint(c.stderr, "Type it again: ")
	second, err := c.readPassword()
	fmt.Fprintln(c.stderr)
	if err != nil {
		return "", false, fmt.Errorf("reading the password: %w", err)
	}
	switch {
	case !bytes.Equal(first, second):
		return "", false, errors.New("the two passwords do not match")
	case len(first) == 0:
		return "", false, errors.New("the password may not be empty")
	}
	return string(first), false, nil
}

// createWorld builds the bootstrap world, with the demo objects when demo
// is set, and writes it to a new database at path in one commit. If the
// commit fails, it removes the database.
func createWorld(path, hash string, demo bool) error {
	ctx := context.Background()
	// #2's quota is the default_quota of §12.5, though as a wizard it has
	// none in practice (§4.4). nl-moo.toml, which could change the default
	// for new players, is read by the server, not by init.
	w, err := bootstrap.Build(hash, contract.DefaultQuota)
	if err != nil {
		return err
	}
	if demo {
		if _, err := bootstrap.AddDemo(w); err != nil {
			return err
		}
	}
	s, err := store.Create(ctx, path)
	if err != nil {
		return err
	}
	tx := w.Delta(nil)
	tx.SavedBy = bootstrap.FirstPlayer
	tx.Time = time.Now()
	if err := s.Commit(ctx, &tx); err != nil {
		s.Close()
		store.Remove(path)
		return err
	}
	return s.Close()
}
