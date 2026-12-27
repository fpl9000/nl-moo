// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package main

// This file is "nl-moo serve <db>", the subcommand that serves a world:
// it reads nl-moo.toml (internal/config), opens the database, starts the
// engine's writer goroutine and the event bus, and listens for telnet and
// SSH players (each listener on when its address is set) until it is
// interrupted (Ctrl-C), when it disconnects everyone,
// sending each player home, and closes the database cleanly.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/crypto/ssh"

	"github.com/fpl9000/nl-moo/internal/bus"
	"github.com/fpl9000/nl-moo/internal/config"
	"github.com/fpl9000/nl-moo/internal/engine"
	"github.com/fpl9000/nl-moo/internal/exec"
	"github.com/fpl9000/nl-moo/internal/interp"
	"github.com/fpl9000/nl-moo/internal/session"
	"github.com/fpl9000/nl-moo/internal/sshserver"
	"github.com/fpl9000/nl-moo/internal/store"
	"github.com/fpl9000/nl-moo/internal/world"
)

// runServe parses serve's arguments and serves until interrupted.
func runServe(args []string, c *console) int {
	fs := flag.NewFlagSet("nl-moo serve", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	cfgPath := fs.String("config", "", "read the configuration from this `file` instead of nl-moo.toml beside the database")
	provider := fs.String("inference-provider", "", "answer natural-language methods with this `provider`, \"anthropic\" or \"manual\", instead of the configuration's inference_provider; \"manual\" is for testing (design §14.5)")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: nl-moo serve [-config <file>] [-inference-provider <provider>] <db>\n\nServes the world database <db> to telnet and SSH players.\n\nFlags:\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() != 1 {
		fmt.Fprintf(c.stderr, "nl-moo serve: want one database path, got %d arguments\n", fs.NArg())
		fs.Usage()
		return exitUsage
	}
	// Ctrl-C (os.Interrupt, on Windows and Linux alike) or a termination
	// request (SIGTERM, which Go also delivers on Windows when the console
	// closes) cancels ctx, and the server shuts down cleanly.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger := log.New(c.stderr, "nl-moo: ", log.LstdFlags)
	if err := serve(ctx, fs.Arg(0), *cfgPath, *provider, logger, nil); err != nil {
		fmt.Fprintf(c.stderr, "nl-moo serve: %v\n", err)
		return exitFail
	}
	return exitOK
}

// listening holds the addresses the server listens on, for a test: each is
// "" when its listener is off.
type listening struct{ Telnet, SSH string }

// serve serves the world at dbPath until ctx is cancelled. provider, if not
// empty, replaces the configuration's inference_provider
// (-inference-provider). ready, if not nil, receives the telnet listener's
// address once it is listening, which is how tests find the port when the
// configuration asks for port 0.
func serve(ctx context.Context, dbPath, cfgPath, provider string, logger *log.Logger, ready func(listening)) error {
	cfg, err := config.Load(dbPath, cfgPath)
	if err != nil {
		return err
	}
	if provider != "" {
		if provider != config.ProviderAnthropic && provider != config.ProviderManual {
			return fmt.Errorf("-inference-provider must be %q or %q, not %q", config.ProviderAnthropic, config.ProviderManual, provider)
		}
		cfg.InferenceProvider = provider
	}
	if cfg.Path != "" {
		logger.Printf("read the configuration from %s", cfg.Path)
	}
	for _, n := range cfg.Notes {
		logger.Print(n)
	}

	// The interpreter (plan M8): the API key is read once, here, from the
	// variable api_key_env names, and without one the world runs
	// mechanical_only (§14.4; plan A3). The log says which, and which
	// model serves each care level. The orchestrator (M9) is its user: a
	// command that reaches a natural-language method is interpreted, and
	// with no interpreter it runs the method's fallback rule.
	inference := interp.Open(cfg.Config, os.Getenv)
	for _, n := range inference.Notes {
		logger.Print(n)
	}

	// The SSH host key is read, or made and saved, before anything else
	// starts, so that a key that cannot be read or saved stops the server
	// at once (§9.2, "The host key is made once").
	var hostKey ssh.Signer
	if cfg.SSHListen != "" {
		var created bool
		hostKey, created, err = sshserver.LoadOrCreateHostKey(cfg.SSHHostKey)
		if err != nil {
			return err
		}
		if created {
			logger.Printf("made a new SSH host key and saved it in %s", cfg.SSHHostKey)
		}
		// Players can check this against what their ssh client shows the
		// first time it connects.
		logger.Printf("the SSH host key's fingerprint is %s", ssh.FingerprintSHA256(hostKey.PublicKey()))
	}

	st, err := store.Open(ctx, dbPath, store.Options{})
	if err != nil {
		return err
	}
	defer st.Close()
	w, err := st.LoadWorld(ctx)
	if err != nil {
		return err
	}

	b := bus.New()
	eng, err := engine.Start(w, engine.Config{Store: st, Publish: b.Publish})
	if err != nil {
		return err
	}
	defer eng.Close()

	nl := &exec.Orchestrator{Engine: eng, Store: st, ModelFor: func(c world.CareLevel) string {
		m, _ := cfg.Models.For(string(c))
		return m
	}}
	if inference.Interp != nil {
		nl.Interp = inference.Interp
	}
	// The manual provider's answers are written by a test driver and take
	// minutes, so its inferences have no timeout, and the log names each
	// request file as it is written (design §14.5).
	if inference.Manual != nil {
		nl.Timeout = -1
		inference.Manual.Announce = func(line string) { logger.Print(line) }
	}
	srv, err := session.NewServer(session.Options{Engine: eng, Store: st, Bus: b, Config: cfg.Config, Log: logger, NL: nl})
	if err != nil {
		return err
	}

	// Open both listeners before serving either, so that a port already in
	// use stops the server before any player has connected.
	var telnetLn, sshLn net.Listener
	if cfg.TelnetListen != "" {
		if telnetLn, err = net.Listen("tcp", cfg.TelnetListen); err != nil {
			return fmt.Errorf("listening for telnet on %q: %w", cfg.TelnetListen, err)
		}
	}
	var sshSrv *sshserver.Server
	if cfg.SSHListen != "" {
		if sshLn, err = net.Listen("tcp", cfg.SSHListen); err != nil {
			if telnetLn != nil {
				telnetLn.Close()
			}
			return fmt.Errorf("listening for SSH on %q: %w", cfg.SSHListen, err)
		}
		if sshSrv, err = sshserver.New(sshserver.Options{Sessions: srv, HostKey: hostKey, Log: logger}); err != nil {
			return err
		}
	}

	var addrs listening
	errc := make(chan error, 2)
	if telnetLn != nil {
		addrs.Telnet = telnetLn.Addr().String()
		logger.Printf("serving %s; telnet players connect to %s", dbPath, addrs.Telnet)
		go func() {
			if err := srv.Serve(telnetLn); err != nil {
				errc <- fmt.Errorf("telnet listener: %w", err)
			}
		}()
	}
	if sshLn != nil {
		addrs.SSH = sshLn.Addr().String()
		logger.Printf("serving %s; SSH players connect to %s", dbPath, addrs.SSH)
		go func() {
			if err := sshSrv.Serve(sshLn); err != nil {
				errc <- fmt.Errorf("SSH listener: %w", err)
			}
		}()
	}
	if ready != nil {
		ready(addrs)
	}

	select {
	case <-ctx.Done():
		logger.Print("shutting down")
	case err = <-errc:
	}
	// The session server goes first: it tells every player, telnet and
	// SSH alike, that the server is shutting down, and disconnects them,
	// sending them home, before the engine closes. Then the SSH listener
	// closes whatever connections had not reached a session.
	srv.Close()
	if sshSrv != nil {
		sshSrv.Close()
	}
	if err != nil {
		return err
	}
	logger.Print("stopped")
	return nil
}
