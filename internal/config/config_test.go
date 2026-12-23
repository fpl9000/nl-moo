// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// write puts a file in dir and returns its path.
func write(t *testing.T, dir, name, text string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMisspelledKeyStopsStartup(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "world.db")
	write(t, dir, FileName, "hook_depth_limt = 3\ntelnet_listen = \":7777\"\n")
	_, err := Load(db, "")
	if err == nil || !strings.Contains(err.Error(), "hook_depth_limt") {
		t.Fatalf("err = %v, want one naming hook_depth_limt", err)
	}
	// A table of unknown keys is named too.
	if _, err := Parse("[models]\nroutine = \"x\"\n"); err == nil || !strings.Contains(err.Error(), "models") {
		t.Errorf("unknown table: err = %v", err)
	}
}

func TestMissingConfigFlagFileStopsStartup(t *testing.T) {
	dir := t.TempDir()
	_, err := Load(filepath.Join(dir, "world.db"), filepath.Join(dir, "nope.toml"))
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("err = %v", err)
	}
}

func TestMissingDefaultFileFallsBackToDefaults(t *testing.T) {
	dir := t.TempDir()
	l, err := Load(filepath.Join(dir, "world.db"), "")
	if err != nil {
		t.Fatal(err)
	}
	want := Default()
	want.SSHHostKey = filepath.Join(dir, want.SSHHostKey)
	if abs, err := filepath.Abs(want.SSHHostKey); err == nil {
		want.SSHHostKey = abs
	}
	if l.Config != want || l.Path != "" || len(l.Notes) != 1 {
		t.Errorf("got %+v (path %q, notes %q)\nwant %+v", l.Config, l.Path, l.Notes, want)
	}
	if l.TelnetListen != ":8888" || !l.ParserStage2 || l.OpenRegistration || l.DefaultQuota != 20 {
		t.Errorf("defaults: %+v", l.Config)
	}
}

func TestRelativePathsResolveAgainstTheFile(t *testing.T) {
	dbDir, cfgDir := t.TempDir(), t.TempDir()
	cfg := write(t, cfgDir, "custom.toml", "ssh_host_key = \"keys/host\"\nopen_registration = true\n")
	l, err := Load(filepath.Join(dbDir, "world.db"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.Abs(filepath.Join(cfgDir, "keys", "host"))
	if l.SSHHostKey != want {
		t.Errorf("ssh_host_key = %q, want %q", l.SSHHostKey, want)
	}
	if !l.OpenRegistration || l.Path != cfg {
		t.Errorf("open_registration %v path %q", l.OpenRegistration, l.Path)
	}
	// An absolute path is kept.
	abs := filepath.Join(dbDir, "abs-key")
	cfg2 := write(t, cfgDir, "abs.toml", "ssh_host_key = '"+abs+"'\n")
	if l, err := Load(filepath.Join(dbDir, "world.db"), cfg2); err != nil || l.SSHHostKey != abs {
		t.Errorf("absolute ssh_host_key: %v, %v", l, err)
	}
	// The default file beside the database resolves against its own
	// directory, which is the database's.
	write(t, dbDir, FileName, "ssh_host_key = \"k\"\n")
	l, err = Load(filepath.Join(dbDir, "world.db"), "")
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := filepath.Abs(filepath.Join(dbDir, "k")); l.SSHHostKey != want {
		t.Errorf("ssh_host_key = %q, want %q", l.SSHHostKey, want)
	}
}

func TestBadValues(t *testing.T) {
	for _, text := range []string{
		"default_quota = -1\n",
		"telnet_listen = \"\"\n",
		"default_quota = \"twenty\"\n",
		"this is not toml\n",
	} {
		if _, err := Parse(text); err == nil {
			t.Errorf("%q parsed", text)
		}
	}
	c, err := Parse("default_quota = 5\nparser_stage2 = false\n")
	if err != nil || c.DefaultQuota != 5 || c.ParserStage2 || c.HookDepthLimit != 4 {
		t.Errorf("%+v %v", c, err)
	}
}
