# nl-moo

A multi-user MOO server where object behavior is specified in natural language rather than code.

NL-MOO is a LambdaMOO-inspired virtual world. Players connect via SSH (or telnet), walk between rooms and handle objects much as in a classic MOO, but an object's methods are written in a natural language, such as English. When a method runs, an LLM interprets it and proposes its effects as a structured document, and deterministic code checks that document against the method's declared contract and the world's permission rules before anything is committed. Correctness rests on the deterministic code, not on the model.

## Status

This repository is at milestone **M9**. The next milestone in the [plan](nl-moo-implementation-plan.md) is M10: care levels, verification, budgets and dry runs.

### What works so far

**M0 to M7: a playable world with no LLM anywhere.**

- **Connecting:** `nl-moo serve` serves the world over telnet and SSH.
- **Players** walk between rooms; take, drop, give and put things; open, close, lock and unlock containers; and talk with `say`, `emote`, `whisper` and `page`.
- **Wizards** make players, hand out the wizard and programmer flags, and can install natural-language methods with `@program/raw`.
- **Builders** dig rooms, create objects and set their properties from inside the world, with `@dig`, `@create`, `@set` and the rest.
- Every command these milestones add is a mechanical method or a built-in.

**M8: the interpreter** (`internal/interp`), the only part of the server that talks to a model. It:

- picks a model for each care level;
- queues requests by priority;
- retries what is worth retrying;
- counts tokens;
- can be tried on its own with `nl-moo interp-smoke` (see [Running the server](#running-the-server)).

**M9: natural-language methods, end to end.** A command that reaches a natural-language method:

1. prints a short line at once, such as "You rub the brass lamp...";
2. builds a snapshot of what the method may read, and a sealed prompt;
3. asks the model;
4. checks the model's answer against the method's contract and the owner's permissions;
5. commits it.

So the brass lamp of the design's worked example summons its genie for everyone in the room. Without an API key, such a method runs its plainer fallback rule, if it has one.

**Outside the milestones: the manual inference provider.** This is test tooling (design §14.5): the server writes each prompt to a file and waits for someone to write the answer to another file, so that inference can be exercised with no API key. [`CONTRIBUTING.md`](CONTRIBUTING.md) says how to use it.

### Packages

| Package | What it holds |
| --- | --- |
| `internal/world` | The object model and permission rules |
| `internal/contract` | Effect contracts and the validator |
| `internal/store` | SQLite persistence (pure Go) |
| `internal/bootstrap` | The starting world |
| `internal/engine` | The single-writer engine |
| `internal/mech` | Mechanical methods |
| `internal/parser` | The stage-1 parser |
| `internal/telnet` | The telnet layer |
| `internal/sshserver` | The SSH listener |
| `internal/bus` | The event bus |
| `internal/session` | Sessions and built-in commands |
| `internal/config` | Reading `nl-moo.toml` |
| `internal/password` | Password hashing and random passwords |
| `internal/exec` | The interpreter's types, the execution log, and (from M9) the snapshot builder, the prompt and the orchestrator |
| `internal/interp` | The interpreter, including the manual provider |
| `internal/testkit` | What tests share: an in-process server, the session-transcript runner, and the interpreter's test doubles |

### Continuous integration

- Runs the tests on Linux and on Windows.
- Builds downloadable 64-bit executables for both on each merge to `main` that changes the program or its tests, and on each pushed release or milestone tag (see [Downloading a build](#downloading-a-build)). Pull requests are tested but not built into executables.

## Documents

- [`nl-moo-implementation-plan.md`](nl-moo-implementation-plan.md) is the plan of record: seventeen milestones, M0 to M15 plus M6b, each ending in a pull request. Changes to the plan land as edits to that file.
- [`docs/README.md`](docs/README.md) is the index of the documentation folder. It holds a user guide for players, whose first five chapters (connecting, your character, looking and moving around, handling objects, and talking) are written, and the outline of a wizard guide for the people who run a world; the remaining chapters will be written once milestones M9 to M15 have settled the commands they describe. It also holds the conventions for writing them.
- [`docs/decisions.md`](docs/decisions.md) is a running log of decisions made along the way, including answers to the specification gaps the plan lists.
- The design itself is [`llm-moo-design-v2.md`](https://github.com/fpl9000/ai-docs/blob/main/llm-moo-design-v2.md) in the `fpl9000/ai-docs` repository. Section references such as §7.4 in the plan point into it.
- [`CONTRIBUTING.md`](CONTRIBUTING.md) says how bugs are tracked: as [GitHub issues](https://github.com/fpl9000/nl-moo/issues), with feature ideas kept in the design instead.

## Downloading a build

Continuous integration builds 64-bit (amd64) executables for Windows and Linux, `nl-moo-windows-amd64.exe` and `nl-moo-linux-amd64`, so you don't have to build them yourself. Each is a single file with no other files to install.

- **The newest build.** Every merge to `main` that changes the program or its tests replaces a pre-release named [`latest`](https://github.com/fpl9000/nl-moo/releases/tag/latest) with a new one, dated that day, with both executables and a `SHA256SUMS` file attached and a note naming the commit they were built from. CI moves the `latest` tag to that commit itself, so nobody has to create a tag for this. Anyone can download these, but the files are replaced on every such merge (a merge that changes only documentation starts no CI run and leaves `latest` where it is), so use a tagged release when you want a build that stays put. `latest` is marked as a pre-release so that GitHub keeps showing the newest tagged release as the repository's "Latest" release.
- **Tagged releases.** Pushing a tag whose name starts with `v`, `m` or `M` (a release such as `v0.1.0`, or a milestone such as `m5` or `Milestone-M5`) creates a [GitHub release](https://github.com/fpl9000/nl-moo/releases) named after the tag, with both executables and a `SHA256SUMS` file attached. If you already made a release for that tag on GitHub, the files are added to it and its title and notes are kept. Anyone can download these, with no time limit. For example: `git tag Milestone-M5 && git push origin Milestone-M5`.
- **Every build.** Each CI run on `main` or for a tag also keeps both executables as artifacts of that run for 90 days. Open the run from the repository's [Actions](https://github.com/fpl9000/nl-moo/actions/workflows/ci.yml) tab and find them under **Artifacts** at the bottom of its summary page. GitHub lets only signed-in users download artifacts.

A downloaded Linux executable loses its execute permission, so run `chmod +x nl-moo-linux-amd64` once before `./nl-moo-linux-amd64 -version`. On Windows, `.\nl-moo-windows-amd64.exe -version` works as downloaded, though Windows may warn the first time that the file came from the internet. The version a CI build reports is the nearest release or milestone tag (or `dev` before the first tag; the moving `latest` tag never counts) followed by the commit it was built from.

## Building and testing

You need Go 1.27 or later. NL-MOO is pure Go and needs no C compiler, so the same commands work on Windows and Linux. From the repository root:

```
go build ./cmd/nl-moo
./nl-moo -version
go test ./...
```

On Windows the binary is `nl-moo.exe`, run as `.\nl-moo.exe -version` in PowerShell or `cmd`.

On Linux, `go test -race ./...` also runs the tests under Go's data-race detector, which is what CI does. On Windows the race detector needs a C toolchain, so CI runs the tests there without it.

The version reported by `-version` is `dev` unless a release version is set at build time, for example `go build -ldflags "-X main.version=v0.1.0" ./cmd/nl-moo`. When the binary is built from a git checkout, the version line also shows the commit it was built from.

## Creating a world

```
./nl-moo init world.db
./nl-moo dump world.db
```

`nl-moo init` creates a new world database holding the starting objects `#0` to `#14` and sets the password of the first wizard, `Wizard` (`#2`). Run from a terminal, it asks for the password twice without showing it; run any other way, such as from a script, it makes up a random password and prints it once. Only a hash of the password is stored. `nl-moo dump` prints a readable listing of a world's objects, properties, methods and players without changing anything, which is handy for checking a world without opening it in `sqlite3`.

`nl-moo init -demo world.db` also adds a little to play with before the building commands exist: a garden north of the first room, the exits `north` (`n`) and `south` (`s`), a brass lamp and an oak chest.

## Running the server

```
./nl-moo serve world.db
```

`nl-moo serve` serves the world to telnet players, and to SSH players when `ssh_listen` is set (below), until you press Ctrl-C, when it disconnects everyone and closes the database cleanly. Connect with `telnet localhost 8888` and type `connect Wizard <password>`; `help` lists the commands. A wizard makes players with `@make-player <name> [<password>]`.

Settings live in `nl-moo.toml` beside the database (or in the file named by `-config <file>`). With no file, every setting has its default; a key the server does not know stops it from starting, so that a misspelling is not silently ignored. For example:

```
telnet_listen = "127.0.0.1:8888"   # this computer only; the default ":8888" is every network interface
ssh_listen = ":2222"               # turns on the SSH listener; empty, the default, leaves it off
open_registration = false          # true lets strangers type "create <name> <password>"
```

### The model and the API key

Natural-language methods are interpreted by Claude models through the Anthropic API. The server reads the API key once, when it starts, from the environment variable that `api_key_env` names (`ANTHROPIC_API_KEY` by default); the key itself never goes in `nl-moo.toml`. If that variable is unset or empty, the server still starts, runs the world on mechanical methods alone (`mechanical_only` mode), and says so in its log; setting `mechanical_only = true` does the same on purpose. Each method's care level picks its model, and `max_concurrent_inferences` limits how many requests are sent at once; the rest wait in line, with players' commands ahead of housekeeping. The defaults are:

```
max_concurrent_inferences = 4

[models]
routine = "claude-haiku-5-5"
normal  = "claude-sonnet-5-6"
high    = "claude-opus-5-6"
```

To check that the key and the models work, run `nl-moo interp-smoke world.db` with the key set. It sends one small fixed prompt to each of the three models (three inferences, a fraction of a cent each), prints each answer with its token counts and time, and records an `executions` row for each in the database. On Windows, in PowerShell:

```
$env:ANTHROPIC_API_KEY = "<your key>"
.\nl-moo.exe interp-smoke world.db
```

Automated tests never call the API. They use a scripted interpreter, or replay model answers recorded earlier in cassette files; recording one takes `NLMOO_RECORD=1` and a key. A single live test is compiled only with `go test -tags live ./internal/interp`, and is skipped without a key.

### Connecting with SSH

Telnet sends passwords as plain text, so a server that people reach over a network other than your own should be reached by SSH, which encrypts everything. Set `ssh_listen`, for example to `":2222"`, and players connect with any SSH client, including the `ssh` that comes with Windows 10 and later, giving their player name as the user name:

```
ssh -p 2222 fran@moo.example.net
```

The client asks for the player's password, the same one `connect` takes, and the player is connected at once, without a `connect` line. Typing works as in a terminal: the server echoes what you type and handles backspace, the arrow keys and command history (up arrow), and when something happens while you are half way through a line, it prints the news and draws your line again. The wrap width follows the size of your window unless you set one with `@option width=`. `quit`, or Ctrl-D on an empty line, leaves; Ctrl-C is ignored. `ssh -T` gives plain lines with no echo, which suits scripts, such as `printf 'look\nquit\n' | ssh -T -p 2222 fran@moo.example.net`. SSH logins are by password only, running commands, file transfer and port forwarding are refused, and new players can be created only at the telnet prompt (with `open_registration` on).

The first time the server starts with `ssh_listen` set, it makes an SSH host key and saves it beside the database as `ssh_host_ed25519_key` (the `ssh_host_key` setting names another path, which, if relative, is taken from the folder of `nl-moo.toml`). Keep that file with the database: clients remember the key, and a new one makes them warn that the server may be an impostor. Each start writes the key's fingerprint to the log, so you can tell players what their client should show the first time it connects ("SHA256:..."). To try it on Windows, run `.\nl-moo.exe serve world.db` with `ssh_listen = "127.0.0.1:2222"` in `nl-moo.toml` beside `world.db`, then in another window `ssh -p 2222 wizard@127.0.0.1`, while someone else plays with `telnet 127.0.0.1 8888`.

### Connecting with telnet

Windows' own `telnet` client may not show what you type, because the server does not echo your typing (it refuses every telnet option but the window size, as the design asks); if so, type `set localecho` at its `Microsoft Telnet>` prompt (press Ctrl-] to reach it), or use a MUD client or PuTTY in "Raw" or "Telnet" mode.

## License

NL-MOO is free software, licensed under the GNU Affero General Public License, version 3 (AGPLv3). See [`LICENSE`](LICENSE). Because of the AGPL's section 13, anyone who runs a modified version of this server for others to use over a network must offer those users the modified source code.
