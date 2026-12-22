// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpl9000/nl-moo/internal/world"
)

// These tests need a real file, so they use a temporary directory that the
// testing package removes afterwards.

// TestCreateAndOpen: Create makes a database with the current schema, marked
// as an NL-MOO world, in WAL mode; Open opens it again and reads back what
// was committed; a read-only open works and refuses writes.
func TestCreateAndOpen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "world.db")
	s, err := Create(ctx, path)
	must(t, err)
	w := sample(t)
	must(t, s.Commit(ctx, initTx(w)))

	var appID, version int
	var mode string
	must(t, s.db.QueryRow("PRAGMA application_id").Scan(&appID))
	must(t, s.db.QueryRow("PRAGMA user_version").Scan(&version))
	must(t, s.db.QueryRow("PRAGMA journal_mode").Scan(&mode))
	if appID != applicationID || version != SchemaVersion || mode != "wal" {
		t.Errorf("application_id %#x, user_version %d, journal_mode %s", appID, version, mode)
	}
	must(t, s.Close())

	// Create refuses to overwrite an existing world.
	if _, err := Create(ctx, path); err == nil {
		t.Error("Create overwrote an existing database")
	}

	s, err = Open(ctx, path, Options{})
	must(t, err)
	got, err := s.LoadWorld(ctx)
	must(t, err)
	sameWorld(t, w, got)
	must(t, s.Close())

	ro, err := Open(ctx, path, Options{ReadOnly: true})
	must(t, err)
	defer ro.Close()
	got, err = ro.LoadWorld(ctx)
	must(t, err)
	sameWorld(t, w, got)
	tx := got.Delta(got)
	tx.Time = when
	tx.Events = []world.Event{{Kind: "said", Actor: 2, Room: 14, Recipient: world.Nothing, Payload: world.JSONValue(`{}`)}}
	if err := ro.Commit(ctx, &tx); err == nil {
		t.Error("a read-only store accepted a commit")
	}
}

// TestOpenRefuses: Open will not create a missing file, open a database that
// another program made, open one with a newer schema than it knows, or take
// a path the driver cannot handle.
func TestOpenRefuses(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	if _, err := Open(ctx, filepath.Join(dir, "missing.db"), Options{}); err == nil {
		t.Error("opened a file that does not exist")
	}
	if _, err := os.Stat(filepath.Join(dir, "missing.db")); !os.IsNotExist(err) {
		t.Error("Open created the missing file")
	}

	// Another program's SQLite database.
	other := filepath.Join(dir, "other.db")
	db, err := sql.Open("sqlite", other)
	must(t, err)
	_, err = db.Exec("CREATE TABLE notes (x TEXT)")
	must(t, err)
	db.Close()
	if _, err := Open(ctx, other, Options{}); err == nil || !strings.Contains(err.Error(), "not an NL-MOO") {
		t.Errorf("opened another program's database: %v", err)
	}

	// A world from a newer nl-moo.
	newer := filepath.Join(dir, "newer.db")
	s, err := Create(ctx, newer)
	must(t, err)
	_, err = s.db.Exec("PRAGMA user_version = 99")
	must(t, err)
	s.Close()
	if _, err := Open(ctx, newer, Options{}); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Errorf("opened a newer schema: %v", err)
	}

	if _, err := Create(ctx, filepath.Join(dir, "what?.db")); err == nil {
		t.Error("accepted a path with a question mark")
	}
}

// TestMigration: a database at an older schema version is brought up to
// date when opened for writing, and refused by a read-only open. The test
// adds a pretend second migration, as a later milestone would.
func TestMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "world.db")
	s, err := Create(ctx, path)
	must(t, err)
	w := sample(t)
	must(t, s.Commit(ctx, initTx(w)))
	s.Close()

	saved := migrations
	migrations = append(migrations[:len(migrations):len(migrations)], `CREATE TABLE later_milestone (x INTEGER);`)
	SchemaVersion = len(migrations)
	t.Cleanup(func() { migrations = saved; SchemaVersion = len(saved) })

	if _, err := Open(ctx, path, Options{ReadOnly: true}); err == nil || !strings.Contains(err.Error(), "needs upgrading") {
		t.Errorf("a read-only open of an old schema: %v", err)
	}
	s, err = Open(ctx, path, Options{})
	must(t, err)
	defer s.Close()
	if v, err := s.SchemaVersion(ctx); err != nil || v != 2 {
		t.Errorf("schema version %d, %v", v, err)
	}
	if _, err := s.db.Exec("INSERT INTO later_milestone VALUES (1)"); err != nil {
		t.Errorf("the migration did not run: %v", err)
	}
	// The world survives the upgrade.
	got, err := s.LoadWorld(ctx)
	must(t, err)
	sameWorld(t, w, got)
}

// TestCreateCleansUp: when Create fails after making the file, it removes it.
func TestCreateCleansUp(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "world.db")
	saved := migrations
	migrations = []string{`THIS IS NOT SQL`}
	t.Cleanup(func() { migrations = saved })
	if _, err := Create(ctx, path); err == nil {
		t.Fatal("Create succeeded with a broken migration")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("Create left %s behind", path)
	}
}
