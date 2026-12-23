// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

// Command nl-moo is the NL-MOO server: a multi-user MOO in which object
// behavior is written in natural language and interpreted by an LLM, while all
// state changes are validated and committed by deterministic Go code.
//
// It has these subcommands, besides printing its version:
//
//	nl-moo init <db>                     create a new world database (design §12.1)
//	nl-moo serve [-config <file>] <db>   serve a world to telnet and SSH players (§9, §14.4)
//	nl-moo dump <db>                     print a readable listing of a world's objects
//	nl-moo interp-smoke [-config <file>] <db>
//	                                     send one fixed prompt through each care level's
//	                                     model and record executions rows (plan M8)
//
// Go note: a directory under cmd/ holding a "package main" with a main
// function is the conventional layout for a Go executable. "go build
// ./cmd/nl-moo" names the resulting binary after the directory, so it is
// nl-moo (nl-moo.exe on Windows).
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"runtime/debug"

	"golang.org/x/term"
)

// version is the release version reported by -version. It defaults to "dev"
// and can be overridden at build time without editing source, using the
// linker's -X flag, which sets a package-level string variable:
//
//	go build -ldflags "-X main.version=v0.1.0" ./cmd/nl-moo
//
// It is a var rather than a const because -X can only set variables.
var version = "dev"

// console is the program's connection to the person running it: where it
// writes, and how it reads a password. Passing it to run, instead of using
// os.Stdout and the terminal directly, lets tests supply buffers and a fake
// terminal.
type console struct {
	stdout, stderr io.Writer
	// isTerminal reports whether standard input is an interactive
	// terminal, where a person can type a password.
	isTerminal func() bool
	// readPassword reads one line from the terminal without echoing it.
	readPassword func() ([]byte, error)
}

// realConsole is the console of the running process. golang.org/x/term
// switches the terminal's echo off and on again on both Windows and Linux;
// os.Stdin.Fd() is a file descriptor on Linux and a handle on Windows, and
// the package accepts either as an int.
func realConsole() *console {
	fd := int(os.Stdin.Fd())
	return &console{
		stdout:       os.Stdout,
		stderr:       os.Stderr,
		isTerminal:   func() bool { return term.IsTerminal(fd) },
		readPassword: func() ([]byte, error) { return term.ReadPassword(fd) },
	}
}

// main is deliberately tiny: it hands the real work to run, which takes its
// arguments and console as parameters and returns an exit status instead of
// calling os.Exit itself. That separation lets tests call run directly with
// fake arguments and in-memory buffers, which is a common Go pattern for
// testing a command's behavior without building and spawning the binary.
func main() {
	os.Exit(run(os.Args[1:], realConsole()))
}

// Exit statuses: 0 for success, 1 for a failure, and 2 for a command-line
// usage error (the status the standard flag package uses).
const (
	exitOK    = 0
	exitFail  = 1
	exitUsage = 2
)

// usage is the overall usage text.
const usage = `Usage:
  nl-moo [-version]
  nl-moo init <db>                     create a new world database
  nl-moo serve [-config <file>] <db>   serve a world to telnet and SSH players
  nl-moo dump <db>                     list the objects of a world database
  nl-moo interp-smoke [-config <file>] <db>
                                       send one fixed prompt to each care level's model (uses the API)

Flags:
`

// run parses args (the command line without the program name), does what
// they ask, and returns the process exit status.
func run(args []string, c *console) int {
	// A FlagSet is an independent set of flags. Using our own, rather than
	// the package-level flag.CommandLine, keeps run free of global state so
	// tests can call it repeatedly. ContinueOnError makes Parse return an
	// error instead of exiting the process, which run turns into a status.
	fs := flag.NewFlagSet("nl-moo", flag.ContinueOnError)
	fs.SetOutput(c.stderr)

	// fs.Bool returns a *bool that Parse fills in. Go's flag package accepts
	// both -version and --version, so either spelling works.
	showVersion := fs.Bool("version", false, "print the version and exit")

	fs.Usage = func() {
		fmt.Fprint(fs.Output(), usage)
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		// flag.ErrHelp means the user asked for -h or -help; Parse has
		// already printed the usage text, so that is a success. Any other
		// error (an unknown flag, say) has also been reported by Parse.
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}

	if *showVersion {
		fmt.Fprintln(c.stdout, versionString())
		return exitOK
	}

	// Parse stops at the first argument that is not a flag, which is the
	// subcommand, and leaves it and everything after it in fs.Args().
	if fs.NArg() == 0 {
		fmt.Fprintln(c.stderr, versionString())
		fs.Usage()
		return exitOK
	}
	switch cmd, rest := fs.Arg(0), fs.Args()[1:]; cmd {
	case "init":
		return runInit(rest, c)
	case "serve":
		return runServe(rest, c)
	case "dump":
		return runDump(rest, c)
	case "interp-smoke":
		return runInterpSmoke(rest, c)
	default:
		fmt.Fprintf(c.stderr, "nl-moo: unknown command %q\n", cmd)
		fs.Usage()
		return exitUsage
	}
}

// dbArg parses a subcommand's arguments, which are its own flags (none yet,
// but -h works) followed by exactly one database path, and returns the
// path, or the exit status to stop with.
func dbArg(name, summary string, args []string, c *console) (string, int, bool) {
	return dbArgWith(name, summary, args, c, nil)
}

// dbArgWith is dbArg for a subcommand with flags of its own, which flags
// defines on the subcommand's FlagSet.
func dbArgWith(name, summary string, args []string, c *console, flags func(fs *flag.FlagSet)) (string, int, bool) {
	fs := flag.NewFlagSet("nl-moo "+name, flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	if flags != nil {
		flags(fs)
	}
	fs.Usage = func() {
		if flags != nil {
			fmt.Fprintf(fs.Output(), "Usage: nl-moo %s [flags] <db>\n\n%s\n\nFlags:\n", name, summary)
			fs.PrintDefaults()
			return
		}
		fmt.Fprintf(fs.Output(), "Usage: nl-moo %s <db>\n\n%s\n", name, summary)
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return "", exitOK, false
		}
		return "", exitUsage, false
	}
	if fs.NArg() != 1 {
		fmt.Fprintf(c.stderr, "nl-moo %s: want one database path, got %d arguments\n", name, fs.NArg())
		fs.Usage()
		return "", exitUsage, false
	}
	return fs.Arg(0), exitOK, true
}

// versionString returns a one-line description of this build, for example:
//
//	nl-moo dev (commit 1a2b3c4d5e6f, go1.27.4, windows/amd64)
//
// The commit comes from the build information that the go command embeds in
// every binary it builds from inside a git checkout (Go 1.18 and later). It
// is omitted when that information is unavailable, for example in a test
// binary. A "+dirty" suffix means the working tree had uncommitted changes.
func versionString() string {
	commit := ""
	if info, ok := debug.ReadBuildInfo(); ok {
		dirty := false
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				commit = s.Value
			case "vcs.modified":
				dirty = s.Value == "true"
			}
		}
		// A full git hash is 40 hex digits; 12 is plenty to identify it.
		if len(commit) > 12 {
			commit = commit[:12]
		}
		if commit != "" && dirty {
			commit += "+dirty"
		}
	}

	details := fmt.Sprintf("%s, %s/%s", runtime.Version(), runtime.GOOS, runtime.GOARCH)
	if commit != "" {
		details = "commit " + commit + ", " + details
	}
	return fmt.Sprintf("nl-moo %s (%s)", version, details)
}
