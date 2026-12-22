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
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/fpl9000/nl-moo/internal/bootstrap"
	"github.com/fpl9000/nl-moo/internal/password"
	"github.com/fpl9000/nl-moo/internal/store"
)

// wizardHash reads #2's stored password hash back from the database at path.
func wizardHash(t *testing.T, path string) string {
	t.Helper()
	ctx := context.Background()
	s, err := store.Open(ctx, path, store.Options{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w, err := s.LoadWorld(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a, ok := w.Account(bootstrap.FirstPlayer)
	if !ok {
		t.Fatal("#2 has no account")
	}
	return a.PwHash
}

// TestInitGenerated: with input that is not a terminal, init generates a
// password, prints it exactly once, and stores a hash that the password
// verifies against (§12.1). The password appears nowhere else in the output.
func TestInitGenerated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "world.db")
	var stdout, stderr bytes.Buffer
	if status := run([]string{"init", path}, testConsole(&stdout, &stderr, nil)); status != 0 {
		t.Fatalf("status %d: %s", status, stderr.String())
	}
	m := regexp.MustCompile(`The password of Wizard \(#2\) is: (\S+)\n`).FindStringSubmatch(stdout.String())
	if m == nil {
		t.Fatalf("no password in %q", stdout.String())
	}
	pw := m[1]
	if n := strings.Count(stdout.String()+stderr.String(), pw); n != 1 {
		t.Errorf("the password appears %d times in the output", n)
	}
	hash := wizardHash(t, path)
	if strings.Contains(hash, pw) {
		t.Error("the stored hash contains the password")
	}
	if ok, err := password.Verify(pw, hash); !ok || err != nil {
		t.Errorf("the printed password does not verify: %v, %v", ok, err)
	}
	if ok, _ := password.Verify(pw+"x", hash); ok {
		t.Error("a wrong password verifies")
	}

	// A second init of the same path changes nothing.
	stdout.Reset()
	stderr.Reset()
	if status := run([]string{"init", path}, testConsole(&stdout, &stderr, nil)); status != 1 || !strings.Contains(stderr.String(), "already exists") {
		t.Errorf("second init: status %d, %q", status, stderr.String())
	}
	if wizardHash(t, path) != hash {
		t.Error("the second init changed the world")
	}
}

// TestInitTyped: at a terminal, init asks twice; matching passwords are
// used and not printed, and passwords that do not match, or an empty one,
// create nothing.
func TestInitTyped(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name   string
		typed  []string
		status int
		want   string
	}{
		{"match", []string{"swordfish", "swordfish"}, 0, "created the world"},
		{"mismatch", []string{"swordfish", "swordfihs"}, 1, "do not match"},
		{"empty", []string{"", ""}, 1, "may not be empty"},
		{"input ends", []string{"swordfish"}, 1, "reading the password"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(dir, c.name+".db")
			var stdout, stderr bytes.Buffer
			status := run([]string{"init", path}, testConsole(&stdout, &stderr, c.typed))
			if status != c.status || !strings.Contains(stderr.String(), c.want) {
				t.Fatalf("status %d, stderr %q; want %d and %q", status, stderr.String(), c.status, c.want)
			}
			if !strings.Contains(stderr.String(), "Password for Wizard (#2): ") {
				t.Errorf("no prompt in %q", stderr.String())
			}
			if strings.Contains(stdout.String()+stderr.String(), "swordfish") {
				t.Error("the typed password was echoed")
			}
			_, err := os.Stat(path)
			if c.status != 0 {
				if !os.IsNotExist(err) {
					t.Errorf("a failed init left %s behind", path)
				}
				return
			}
			if ok, _ := password.Verify("swordfish", wizardHash(t, path)); !ok {
				t.Error("the typed password does not verify")
			}
		})
	}
}

// TestDump: dump lists the bootstrap world readably, without password
// hashes, and leaves the database unchanged.
func TestDump(t *testing.T) {
	path := filepath.Join(t.TempDir(), "world.db")
	var stdout, stderr bytes.Buffer
	if status := run([]string{"init", path}, testConsole(&stdout, &stderr, nil)); status != 0 {
		t.Fatalf("init: %s", stderr.String())
	}
	hash := wizardHash(t, path)

	stdout.Reset()
	stderr.Reset()
	if status := run([]string{"dump", path}, testConsole(&stdout, &stderr, nil)); status != 0 {
		t.Fatalf("dump: status %d, %s", status, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{
		"(schema version 1)",
		"15 objects, next object #15, recycled: none",
		"#2 \"Wizard\"\n  parent #7, owner #2, location #14, flags player|wizard",
		"#14 \"first room\"\n  parent #3, owner #2, location #-1, flags room\n  contents #2",
		`.player_start = "#14"  (defined here, owner #2, perms r, type string)`,
		`.proper = true  (own value, owner #2, perms rc)`,
		`.home = "#14"  (own value, owner #2, perms rc)`,
		`.home = null  (defined here, owner #2, perms rc, type string)`,
		"#2 \"Wizard\": quota 20, owns 14, last seen never, password set",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("dump lacks %q", want)
		}
	}
	if strings.Contains(out, "argon2") || strings.Contains(out, hash) {
		t.Error("dump printed the password hash")
	}

	// Two dumps are identical.
	var again bytes.Buffer
	run([]string{"dump", path}, testConsole(&again, &stderr, nil))
	if again.String() != out {
		t.Error("two dumps differ")
	}

	// A missing database is an error, not a new empty one.
	missing := filepath.Join(t.TempDir(), "missing.db")
	if status := run([]string{"dump", missing}, testConsole(&stdout, &stderr, nil)); status != 1 {
		t.Errorf("dump of a missing file: status %d", status)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Error("dump created the missing database")
	}
}
