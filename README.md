# nl-moo

A multi-user MOO server where object behavior is specified in natural language rather than code.

NL-MOO is a LambdaMOO-inspired virtual world. Players connect over telnet, walk between rooms and handle objects much as in a classic MOO, but an object's methods are written in English. When a method runs, an LLM interprets it and proposes its effects as a structured document, and deterministic Go code checks that document against the method's declared contract and the world's permission rules before anything is committed. Correctness rests on the Go code, not on the model.

## Status

This repository is at milestone **M6**: the first playable world. `nl-moo serve` runs the server, and players connect with any telnet client, log in, walk between rooms, take, drop, give and put things, take them out of containers, open, close, lock and unlock them, and talk (`say`, `emote`, `whisper`, `page`), with no LLM anywhere: every command so far is a mechanical method or a built-in. Wizards make players and hand out the wizard and programmer flags. Underneath are the object model and permission rules (`internal/world`), effect contracts and the validator (`internal/contract`), SQLite persistence (`internal/store`, pure Go), the starting world (`internal/bootstrap`), the single-writer engine (`internal/engine`), mechanical methods (`internal/mech`), and now the stage-1 parser (`internal/parser`), the telnet layer (`internal/telnet`), the event bus (`internal/bus`), sessions and built-in commands (`internal/session`), and `nl-moo.toml` (`internal/config`). Continuous integration runs on Linux and Windows and builds downloadable 64-bit executables for both. Building from inside the world (`@dig`, `@create` and the rest) is the next milestone, M7, and natural-language methods follow from M8 on.

## Documents

- [`nl-moo-implementation-plan.md`](nl-moo-implementation-plan.md) is the plan of record: seventeen milestones, M0 to M15 plus M6b, each ending in a pull request. Changes to the plan land as edits to that file.
- [`docs/decisions.md`](docs/decisions.md) is a running log of decisions made along the way, including answers to the specification gaps the plan lists.
- The design itself is [`llm-moo-design-v2.md`](https://github.com/fpl9000/ai-docs/blob/main/llm-moo-design-v2.md) in the `fpl9000/ai-docs` repository. Section references such as §7.4 in the plan point into it.

## Downloading a build

Continuous integration builds 64-bit (amd64) executables for Windows and Linux, `nl-moo-windows-amd64.exe` and `nl-moo-linux-amd64`, so you don't have to build them yourself. Each is a single file with no other files to install.

- **Tagged releases.** Pushing a tag whose name starts with `v`, `m` or `M` (a release such as `v0.1.0`, or a milestone such as `m5` or `Milestone-M5`) creates a [GitHub release](https://github.com/fpl9000/nl-moo/releases) named after the tag, with both executables and a `SHA256SUMS` file attached. If you already made a release for that tag on GitHub, the files are added to it and its title and notes are kept. Anyone can download these, with no time limit. For example: `git tag Milestone-M5 && git push origin Milestone-M5`.
- **Every other build.** Each CI run on `main` or on a pull request keeps both executables as artifacts of that run for 90 days. Open the run from the repository's [Actions](https://github.com/fpl9000/nl-moo/actions/workflows/ci.yml) tab and find them under **Artifacts** at the bottom of its summary page. GitHub lets only signed-in users download artifacts.

A downloaded Linux executable loses its execute permission, so run `chmod +x nl-moo-linux-amd64` once before `./nl-moo-linux-amd64 -version`. On Windows, `.\nl-moo-windows-amd64.exe -version` works as downloaded, though Windows may warn the first time that the file came from the internet. The version a CI build reports is the nearest tag (or `dev` before the first tag) followed by the commit it was built from.

## Building and testing

You need Go 1.27 or later. NL-MOO is pure Go and needs no C compiler, so the same commands work on Windows and Linux. From the repository root:

```
go build ./cmd/nl-moo
./nl-moo -version
go test ./...
```

On Windows the binary is `nl-moo.exe`, run as `.\nl-moo.exe -version` in PowerShell or `cmd`.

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

`nl-moo serve` serves the world to telnet players until you press Ctrl-C, when it disconnects everyone and closes the database cleanly. Connect with `telnet localhost 8888` and type `connect Wizard <password>`; `help` lists the commands. A wizard makes players with `@make-player <name> [<password>]`.

Settings live in `nl-moo.toml` beside the database (or in the file named by `-config <file>`). With no file, every setting has its default; a key the server does not know stops it from starting, so that a misspelling is not silently ignored. For example:

```
telnet_listen = "127.0.0.1:8888"   # this computer only; the default ":8888" is every network interface
open_registration = false          # true lets strangers type "create <name> <password>"
```

Telnet sends passwords as plain text, so keep the server on a trusted network until the SSH listener (milestone M6b) exists. Windows' own `telnet` client may not show what you type, because the server does not echo your typing (it refuses every telnet option but the window size, as the design asks); if so, type `set localecho` at its `Microsoft Telnet>` prompt (press Ctrl-] to reach it), or use a MUD client or PuTTY in "Raw" or "Telnet" mode.

On Linux, `go test -race ./...` also runs the tests under Go's data-race detector, which is what CI does. On Windows the race detector needs a C toolchain, so CI runs the tests there without it.

The version reported by `-version` is `dev` unless a release version is set at build time, for example `go build -ldflags "-X main.version=v0.1.0" ./cmd/nl-moo`. When the binary is built from a git checkout, the version line also shows the commit it was built from.

## License

NL-MOO is free software, licensed under the GNU Affero General Public License, version 3 (AGPLv3). See [`LICENSE`](LICENSE). Because of the AGPL's section 13, anyone who runs a modified version of this server for others to use over a network must offer those users the modified source code.
