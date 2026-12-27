// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

// Package config reads nl-moo.toml, the operator's configuration file
// (design §14.4).
//
// The rules for finding and reading the file (§14.4, "Finding and reading
// the file", decided Dec 20, 2026):
//
//   - If the server is started with -config <path>, that file is read, and
//     it is an error for it not to exist.
//   - Otherwise nl-moo.toml is read from the directory that holds the
//     world's database. If that default file does not exist, every option
//     takes its documented default, and Load says so in its notes, which the
//     server writes to its log.
//   - A path inside the file, such as ssh_host_key, is resolved against the
//     directory that holds the file (or, with no file, the database's).
//   - A key the server does not know stops it from starting, and the error
//     names the key, so a misspelling cannot silently leave an option at its
//     default.
//
// TOML is a small configuration language: "key = value" lines, with strings
// in double quotes, and true, false and integers written plainly. Lines
// starting with # are comments. The file is decoded with
// github.com/BurntSushi/toml, the package the plan names (plan section 2).
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// FileName is the name of the configuration file looked for beside the
// world's database.
const FileName = "nl-moo.toml"

// Config holds every setting of nl-moo.toml. The toml tags are the keys as
// written in the file. Settings that later milestones use are read and
// checked now, so a file written for the finished server starts this one;
// each field's comment says which milestone acts on it.
type Config struct {
	// TelnetListen is the address of the telnet listener (§9.2,
	// "Connections"), such as ":8888" for port 8888 on every interface, or
	// "127.0.0.1:8888" for this computer only. Empty turns telnet off.
	TelnetListen string `toml:"telnet_listen"`
	// SSHListen is the address of the SSH listener, empty (off) by default.
	// M6b builds the listener.
	SSHListen string `toml:"ssh_listen"`
	// SSHHostKey is the path of the SSH host key, made on first start
	// (M6b). Relative paths are resolved against the file's directory.
	SSHHostKey string `toml:"ssh_host_key"`

	// SourceURL is the link to the server's source code that the login
	// banner shows. The AGPLv3 (section 13) requires a modified server to
	// offer its source to the people who use it over a network, so an
	// operator who changes the server points this at their own copy.
	SourceURL string `toml:"source_url"`

	// APIKeyEnv names the environment variable that holds the Anthropic API
	// key, never the key itself (§14.4; plan A3). The server reads the
	// variable once at startup (internal/interp.Open); if it is unset or
	// empty, the server starts in mechanical_only mode and says so in its
	// log.
	APIKeyEnv string `toml:"api_key_env"`
	// MechanicalOnly disables all inference (§14.4), the operator's panic
	// switch. M8 reads it and builds no interpreter when it is set; M10
	// makes every path that would infer honor it.
	MechanicalOnly bool `toml:"mechanical_only"`
	// Models maps each care level to the model that serves it (§7.5, §14.4),
	// written in the file as a table:
	//
	//	[models]
	//	routine = "claude-haiku-5-5"
	//	normal  = "claude-sonnet-5-6"
	//	high    = "claude-opus-5-6"
	//
	// A level the table leaves out keeps its default. Model IDs are passed
	// to the API as written, so pinning one here pins the model a world's
	// methods run on (plan section 6, "Model churn").
	Models Models `toml:"models"`
	// MaxConcurrentInferences is how many requests the interpreter sends to
	// the API at once; the rest wait in its priority queue (§15.4). It
	// should stay within the API account's rate limits. At least 1.
	MaxConcurrentInferences int `toml:"max_concurrent_inferences"`
	// InferenceProvider says what answers the interpreter's prompts:
	// "anthropic" (the default) sends them to the Anthropic API, and
	// "manual" writes each one to a file in ManualInferenceDir and waits,
	// with no timeout, for its answer in another file (design §14.5). The
	// manual provider is for testing the inference code paths where no API
	// key is available, not for a real world. "nl-moo serve
	// -inference-provider" overrides it.
	InferenceProvider string `toml:"inference_provider"`
	// ManualInferenceDir is the directory of the manual provider's request
	// and answer files (design §14.5). Relative paths are resolved against
	// the file's directory, as ssh_host_key's are.
	ManualInferenceDir string `toml:"manual_inference_dir"`
	// ParserStage2 turns on the LLM fallback parse of §9.1 (M13). Until
	// then a line that stage 1 cannot place gets "I don't understand that."
	ParserStage2 bool `toml:"parser_stage2"`

	// OpenRegistration lets strangers create their own players with
	// "create <name> <password>" at the login prompt (§9.2, "Accounts").
	OpenRegistration bool `toml:"open_registration"`
	// RegistrationRateLimit is how many players one network address may
	// create in an hour through open registration. 0 means no limit.
	RegistrationRateLimit int `toml:"registration_rate_limit"`
	// SelfRegisteredDailyBudget is the daily inference budget of a player
	// made through open registration (§9.2; used from M10).
	SelfRegisteredDailyBudget int `toml:"self_registered_daily_budget"`

	// DefaultQuota is the object quota of a new player (§12.5).
	DefaultQuota int `toml:"default_quota"`
	// The daily inference budgets of §12.5, counted in inferences (M10).
	DefaultDailyBudget int `toml:"default_daily_budget"`
	BuilderDailyBudget int `toml:"builder_daily_budget"`
	WorldDailyBudget   int `toml:"world_daily_budget"`

	// The hook rate limits of §12.5 and the hook depth limit of §4.3 (M12).
	HookRatePerObject int `toml:"hook_rate_per_object"`
	HookBurst         int `toml:"hook_burst"`
	HookRatePerRoom   int `toml:"hook_rate_per_room"`
	HookDepthLimit    int `toml:"hook_depth_limit"`
}

// Models is the [models] table of nl-moo.toml: one model ID per care level
// (§7.5).
type Models struct {
	Routine string `toml:"routine"`
	Normal  string `toml:"normal"`
	High    string `toml:"high"`
}

// For returns the model configured for a care level, named by its
// lower-case word ("routine", "normal" or "high"), and whether the level is
// one of those three. It takes a string rather than world.CareLevel so that
// this package need not import internal/world.
func (m Models) For(level string) (string, bool) {
	switch level {
	case "routine":
		return m.Routine, true
	case "normal":
		return m.Normal, true
	case "high":
		return m.High, true
	}
	return "", false
}

// The default models, one per care level (§7.5: fast and cheap, mid-tier,
// strong). They are the current Haiku, Sonnet and Opus model IDs as of
// December 2026; an operator pins others in the [models] table.
const (
	DefaultRoutineModel = "claude-haiku-5-5"
	DefaultNormalModel  = "claude-sonnet-5-6"
	DefaultHighModel    = "claude-opus-5-6"
)

// The values of inference_provider (design §14.5).
const (
	ProviderAnthropic = "anthropic"
	ProviderManual    = "manual"
)

// Default returns the documented default of every setting (§9.2, §12.5,
// §14.4; plan B28).
func Default() Config {
	return Config{
		TelnetListen:              ":8888",
		SSHListen:                 "",
		SSHHostKey:                "ssh_host_ed25519_key",
		SourceURL:                 "https://github.com/fpl9000/nl-moo",
		APIKeyEnv:                 "ANTHROPIC_API_KEY",
		MechanicalOnly:            false,
		Models:                    Models{Routine: DefaultRoutineModel, Normal: DefaultNormalModel, High: DefaultHighModel},
		MaxConcurrentInferences:   4,
		InferenceProvider:         ProviderAnthropic,
		ManualInferenceDir:        "inference",
		ParserStage2:              true,
		OpenRegistration:          false,
		RegistrationRateLimit:     1,
		SelfRegisteredDailyBudget: 0,
		DefaultQuota:              20,
		DefaultDailyBudget:        200,
		BuilderDailyBudget:        100,
		WorldDailyBudget:          1000,
		HookRatePerObject:         6,
		HookBurst:                 3,
		HookRatePerRoom:           20,
		HookDepthLimit:            4,
	}
}

// Loaded is the result of Load: the settings, the file they came from ("" if
// none), and notes for the server's log.
type Loaded struct {
	Config
	// Path is the file read, or "" when the defaults were used.
	Path string
	// Notes are lines for the log, such as that the default file was absent.
	Notes []string
}

// Load reads the configuration for the world whose database is dbPath. If
// explicit is not empty, it is the -config path, which must exist; otherwise
// nl-moo.toml beside the database is read if it exists. Paths in the file
// are made absolute against the file's directory.
func Load(dbPath, explicit string) (*Loaded, error) {
	path := explicit
	if path == "" {
		path = filepath.Join(filepath.Dir(dbPath), FileName)
	}
	cfg := Default()
	out := &Loaded{}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		out.Path = path
		if err := decode(string(data), &cfg); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	case errors.Is(err, fs.ErrNotExist) && explicit == "":
		out.Notes = append(out.Notes, fmt.Sprintf("no %s beside the database (%s), so every setting has its default", FileName, path))
	case errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("the configuration file %s does not exist", path)
	default:
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	if err := cfg.check(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	// Resolve relative paths against the directory of the file, which is
	// the database's directory when there is no file.
	base := filepath.Dir(path)
	cfg.SSHHostKey = resolve(base, cfg.SSHHostKey)
	cfg.ManualInferenceDir = resolve(base, cfg.ManualInferenceDir)
	out.Config = cfg
	return out, nil
}

// resolve makes a relative path absolute against base, the directory of
// the configuration file. An empty or absolute path is returned unchanged.
func resolve(base, p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	p = filepath.Join(base, p)
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return p
}

// Parse decodes a configuration from TOML text over the defaults, refusing
// unknown keys, and checks the values. It resolves no paths; tests and Load
// use it.
func Parse(text string) (Config, error) {
	cfg := Default()
	if err := decode(text, &cfg); err != nil {
		return Config{}, err
	}
	if err := cfg.check(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// decode decodes text into cfg, whose fields already hold the defaults, so
// a key the file leaves out keeps its default. A key the file has but
// Config does not is an error naming every such key.
func decode(text string, cfg *Config) error {
	md, err := toml.Decode(text, cfg)
	if err != nil {
		return err
	}
	if und := md.Undecoded(); len(und) > 0 {
		keys := make([]string, len(und))
		for i, k := range und {
			keys[i] = k.String()
		}
		sort.Strings(keys)
		word := "key"
		if len(keys) > 1 {
			word = "keys"
		}
		return fmt.Errorf("unknown %s %s; the server will not start with a key it does not know, in case it is misspelled (§14.4)",
			word, strings.Join(keys, ", "))
	}
	return nil
}

// check rejects values that make no sense, such as a negative quota.
func (c *Config) check() error {
	nonNeg := []struct {
		key string
		v   int
	}{
		{"registration_rate_limit", c.RegistrationRateLimit},
		{"self_registered_daily_budget", c.SelfRegisteredDailyBudget},
		{"default_quota", c.DefaultQuota},
		{"default_daily_budget", c.DefaultDailyBudget},
		{"builder_daily_budget", c.BuilderDailyBudget},
		{"world_daily_budget", c.WorldDailyBudget},
		{"hook_rate_per_object", c.HookRatePerObject},
		{"hook_burst", c.HookBurst},
		{"hook_rate_per_room", c.HookRatePerRoom},
		{"hook_depth_limit", c.HookDepthLimit},
	}
	for _, x := range nonNeg {
		if x.v < 0 {
			return fmt.Errorf("%s may not be negative (it is %d)", x.key, x.v)
		}
	}
	if c.MaxConcurrentInferences < 1 {
		return fmt.Errorf("max_concurrent_inferences must be at least 1 (it is %d)", c.MaxConcurrentInferences)
	}
	for _, m := range []struct{ key, v string }{
		{"models.routine", c.Models.Routine}, {"models.normal", c.Models.Normal}, {"models.high", c.Models.High},
	} {
		if strings.TrimSpace(m.v) == "" {
			return fmt.Errorf("%s may not be empty; leave it out to use the default", m.key)
		}
		if strings.TrimSpace(m.v) != m.v {
			return fmt.Errorf("%s has spaces around the model ID %q", m.key, m.v)
		}
	}
	switch c.InferenceProvider {
	case ProviderAnthropic:
	case ProviderManual:
		if strings.TrimSpace(c.ManualInferenceDir) == "" {
			return errors.New("manual_inference_dir may not be empty when inference_provider is \"manual\"")
		}
	default:
		return fmt.Errorf("inference_provider must be %q or %q (it is %q)", ProviderAnthropic, ProviderManual, c.InferenceProvider)
	}
	if c.TelnetListen == "" && c.SSHListen == "" {
		return errors.New("telnet_listen and ssh_listen are both empty, so no one could connect")
	}
	return nil
}
