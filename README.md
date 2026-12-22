# nl-moo

A multi-user MOO server where object behavior is specified in natural language rather than code.

NL-MOO is a LambdaMOO-inspired virtual world. Players connect over telnet, walk between rooms and handle objects much as in a classic MOO, but an object's methods are written in English. When a method runs, an LLM interprets it and proposes its effects as a structured document, and deterministic Go code checks that document against the method's declared contract and the world's permission rules before anything is committed. Correctness rests on the Go code, not on the model.

## Status

This repository is at milestone **M5**: the in-memory object model in `internal/world` (objects, properties, methods as data, inheritance lookup, the permission rules, the engine invariants and property schemas); in `internal/contract` the effect contracts, the selector language, the effects document and the validator that checks every document against its method's contract and the world's permission rules before anything changes; persistence: `internal/store` writes the world through to a SQLite database (pure Go, no C compiler needed) and loads it back at boot, and `internal/bootstrap` holds the starting world, objects `#0` to `#14`; and now `internal/engine`, the single writer through which every change flows, with lock-free snapshots for readers, per-property version stamps, and the freshness check and atomic commit of each effects document; and now `internal/mech`, which runs mechanical methods: rules of guards, effects and message templates, with calls between methods, `accept` on moves, and the starting world's commands (`look`, `examine`, `inventory`, `take`, `drop`, `give`, `put`, `open`, `close`, `lock`, `unlock` and `go`). The `nl-moo` binary can create a world and list one, and continuous integration runs on Linux and Windows and builds downloadable 64-bit executables for both. There is no server yet. The milestones that build it are listed in the plan below.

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

On Linux, `go test -race ./...` also runs the tests under Go's data-race detector, which is what CI does. On Windows the race detector needs a C toolchain, so CI runs the tests there without it.

The version reported by `-version` is `dev` unless a release version is set at build time, for example `go build -ldflags "-X main.version=v0.1.0" ./cmd/nl-moo`. When the binary is built from a git checkout, the version line also shows the commit it was built from.

## License

NL-MOO is free software, licensed under the GNU Affero General Public License, version 3 (AGPLv3). See [`LICENSE`](LICENSE). Because of the AGPL's section 13, anyone who runs a modified version of this server for others to use over a network must offer those users the modified source code.
