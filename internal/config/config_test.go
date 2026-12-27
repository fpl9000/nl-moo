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
	if _, err := Parse("[retention]\ndays = 30\n"); err == nil || !strings.Contains(err.Error(), "retention") {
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
	want.ManualInferenceDir, _ = filepath.Abs(filepath.Join(dir, want.ManualInferenceDir))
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

// The care-level model map (§7.5, §14.4) and the queue's concurrency limit
// (§15.4), added at M8.
func TestModelsAndConcurrency(t *testing.T) {
	c, err := Parse("")
	if err != nil {
		t.Fatal(err)
	}
	if c.Models.Routine != DefaultRoutineModel || c.Models.Normal != DefaultNormalModel || c.Models.High != DefaultHighModel {
		t.Errorf("default models %+v", c.Models)
	}
	if c.MaxConcurrentInferences != 4 {
		t.Errorf("max_concurrent_inferences = %d", c.MaxConcurrentInferences)
	}

	// A table that names one level keeps the others' defaults.
	c, err = Parse("max_concurrent_inferences = 2\n[models]\nhigh = \"claude-fable-5-2\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if c.Models.High != "claude-fable-5-2" || c.Models.Normal != DefaultNormalModel || c.MaxConcurrentInferences != 2 {
		t.Errorf("%+v", c)
	}
	if m, ok := c.Models.For("high"); !ok || m != "claude-fable-5-2" {
		t.Errorf("For(high) = %q, %v", m, ok)
	}
	if _, ok := c.Models.For("urgent"); ok {
		t.Error("For accepted an unknown care level")
	}

	// A misspelled level inside the table is an unknown key like any other.
	if _, err := Parse("[models]\nhihg = \"x\"\n"); err == nil || !strings.Contains(err.Error(), "models.hihg") {
		t.Errorf("misspelled level: %v", err)
	}
	for _, text := range []string{
		"max_concurrent_inferences = 0\n",
		"[models]\nnormal = \"\"\n",
		"[models]\nnormal = \" claude-sonnet-5-6\"\n",
	} {
		if _, err := Parse(text); err == nil {
			t.Errorf("%q parsed", text)
		}
	}
}

// The manual provider's settings (design §14.5): the provider's name is
// checked, its directory may not be empty when it is chosen, and a relative
// directory resolves against the file like any other path.
func TestInferenceProvider(t *testing.T) {
	c, err := Parse("")
	if err != nil || c.InferenceProvider != ProviderAnthropic || c.ManualInferenceDir != "inference" {
		t.Fatalf("defaults: %q %q %v", c.InferenceProvider, c.ManualInferenceDir, err)
	}
	if c, err := Parse("inference_provider = \"manual\"\n"); err != nil || c.InferenceProvider != ProviderManual {
		t.Errorf("manual: %q %v", c.InferenceProvider, err)
	}
	for _, text := range []string{
		"inference_provider = \"openai\"\n",
		"inference_provider = \"\"\n",
		"inference_provider = \"manual\"\nmanual_inference_dir = \"\"\n",
	} {
		if _, err := Parse(text); err == nil {
			t.Errorf("%q parsed", text)
		}
	}
	// An empty directory is allowed while the provider is the API's.
	if _, err := Parse("manual_inference_dir = \"\"\n"); err != nil {
		t.Errorf("empty dir with the API provider: %v", err)
	}

	dbDir, cfgDir := t.TempDir(), t.TempDir()
	cfg := write(t, cfgDir, "m.toml", "inference_provider = \"manual\"\nmanual_inference_dir = \"answers/here\"\n")
	l, err := Load(filepath.Join(dbDir, "world.db"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := filepath.Abs(filepath.Join(cfgDir, "answers", "here")); l.ManualInferenceDir != want {
		t.Errorf("manual_inference_dir = %q, want %q", l.ManualInferenceDir, want)
	}
}
