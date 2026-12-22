# nl-moo

A multi-user MOO server where object behavior is specified in natural language rather than code.

NL-MOO is a LambdaMOO-inspired virtual world. Players connect over telnet, walk between rooms and handle objects much as in a classic MOO, but an object's methods are written in English. When a method runs, an LLM interprets it and proposes its effects as a structured document, and deterministic Go code checks that document against the method's declared contract and the world's permission rules before anything is committed. Correctness rests on the Go code, not on the model.

## Status

This repository is at milestone **M4**: the in-memory object model in `internal/world` (objects, properties, methods as data, inheritance lookup, the permission rules, the engine invariants and property schemas); in `internal/contract` the effect contracts, the selector language, the effects document and the validator that checks every document against its method's contract and the world's permission rules before anything changes; persistence: `internal/store` writes the world through to a SQLite database (pure Go, no C compiler needed) and loads it back at boot, and `internal/bootstrap` holds the starting world, objects `#0` to `#14`; and now `internal/engine`, the single writer through which every change flows, with lock-free snapshots for readers, per-property version stamps, and the freshness check and atomic commit of each effects document. The `nl-moo` binary can create a world and list one, and continuous integration runs on Linux and Windows. There is no server yet. The milestones that build it are listed in the plan below.

## Documents

- [`nl-moo-implementation-plan.md`](nl-moo-implementation-plan.md) is the plan of record: seventeen milestones, M0 to M15 plus M6b, each ending in a pull request. Changes to the plan land as edits to that file.
- [`docs/decisions.md`](docs/decisions.md) is a running log of decisions made along the way, including answers to the specification gaps the plan lists.
- The design itself is [`llm-moo-design-v2.md`](https://github.com/fpl9000/ai-docs/blob/main/llm-moo-design-v2.md) in the `fpl9000/ai-docs` repository. Section references such as §7.4 in the plan point into it.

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

On Linux, `go test -race ./...` also runs the tests under Go's data-race detector, which is what CI does. On Windows the race detector needs a C toolchain, so CI runs the tests there without it.

The version reported by `-version` is `dev` unless a release version is set at build time, for example `go build -ldflags "-X main.version=v0.1.0" ./cmd/nl-moo`. When the binary is built from a git checkout, the version line also shows the commit it was built from.

## License

NL-MOO is free software, licensed under the GNU Affero General Public License, version 3 (AGPLv3). See [`LICENSE`](LICENSE). Because of the AGPL's section 13, anyone who runs a modified version of this server for others to use over a network must offer those users the modified source code.
