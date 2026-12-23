// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package main

// This file is "nl-moo serve <db>", the subcommand that serves a world:
// it reads nl-moo.toml (internal/config), opens the database, starts the
// engine's writer goroutine and the event bus, and listens for telnet
// players until it is interrupted (Ctrl-C), when it disconnects everyone,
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

	"github.com/fpl9000/nl-moo/internal/bus"
	"github.com/fpl9000/nl-moo/internal/config"
	"github.com/fpl9000/nl-moo/internal/engine"
	"github.com/fpl9000/nl-moo/internal/session"
	"github.com/fpl9000/nl-moo/internal/store"
)

// runServe parses serve's arguments and serves until interrupted.
func runServe(args []string, c *console) int {
	fs := flag.NewFlagSet("nl-moo serve", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	cfgPath := fs.String("config", "", "read the configuration from this `file` instead of nl-moo.toml beside the database")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: nl-moo serve [-config <file>] <db>\n\nServes the world database <db> to telnet players.\n\nFlags:\n")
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
	if err := serve(ctx, fs.Arg(0), *cfgPath, logger, nil); err != nil {
		fmt.Fprintf(c.stderr, "nl-moo serve: %v\n", err)
		return exitFail
	}
	return exitOK
}

// serve serves the world at dbPath until ctx is cancelled. ready, if not
// nil, receives the telnet listener's address once it is listening, which
// is how tests find the port when the configuration asks for port 0.
func serve(ctx context.Context, dbPath, cfgPath string, logger *log.Logger, ready func(addr string)) error {
	cfg, err := config.Load(dbPath, cfgPath)
	if err != nil {
		return err
	}
	if cfg.Path != "" {
		logger.Printf("read the configuration from %s", cfg.Path)
	}
	for _, n := range cfg.Notes {
		logger.Print(n)
	}
	if cfg.SSHListen != "" {
		logger.Printf("ssh_listen is set to %q, but this build has no SSH listener yet (plan M6b); serving telnet only", cfg.SSHListen)
	}
	if cfg.TelnetListen == "" {
		return errors.New("telnet_listen is empty, and telnet is the only listener this build has")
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

	srv, err := session.NewServer(session.Options{Engine: eng, Store: st, Bus: b, Config: cfg.Config, Log: logger})
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", cfg.TelnetListen)
	if err != nil {
		return fmt.Errorf("listening for telnet on %q: %w", cfg.TelnetListen, err)
	}
	logger.Printf("serving %s; telnet players connect to %s", dbPath, ln.Addr())
	if ready != nil {
		ready(ln.Addr().String())
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
		logger.Print("shutting down")
	case err = <-errc:
	}
	srv.Close() // disconnects everyone, sending them home, before the engine closes
	if err != nil {
		return fmt.Errorf("telnet listener: %w", err)
	}
	logger.Print("stopped")
	return nil
}
