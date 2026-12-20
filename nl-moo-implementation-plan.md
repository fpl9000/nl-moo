# NL-MOO implementation and test plan

Nov 17, 2026 · Draft for discussion. Nothing here is implemented yet.

This plan proposes how to build the NL-MOO server described in `llm-moo-design-v2.md` (in `fpl9000/ai-docs`, `main` branch, the version dated 2026-07-14) in small, independently testable increments. Section references such as §7.4 point into that design document so each milestone can be cross-checked against it. The superseded v1 design (`llm-moo-design.md`, distributed inference over MCP) was not used except to understand what v2 deliberately removed.

## 1. Principles behind the sequence

**Build from the trusted core outward.** The design's central claim (§1, §3.2) is that correctness rests on deterministic Go code, not on the model. The plan therefore builds the object model, then the validator, then persistence, then the engine, and only then anything that talks to a network or a model. By the time the first inference runs (M9), every effect it proposes is checked by code that already has hundreds of tests.

**A mechanical-only world is playable before any inference exists.** Milestones M0 through M7 produce a LambdaMOO-like world over telnet with no LLM at all. This is not just a convenient staging point: it directly exercises the design's `mechanical_only` claim (§14.4), that a world whose layering is right still half-works with inference switched off.

**Every milestone is runnable and ends in a PR.** Each milestone produces something you can build, run and poke at, plus tests that pin its behavior. A large milestone may be split into two or three PRs; the milestone is complete when its last PR merges, and I would tag that merge commit (`m0`, `m1`, ...) so each milestone is a durable checkpoint you can check out later.

**No live model in automated tests.** From the moment LLM code exists (M8), it sits behind the `Interpreter` interface of §14.2, and continuous-integration tests use scripted or recorded interpreters only. Live API calls run only when you deliberately ask for them.

**Defer what the design says to defer.** §17 recommends not solving public-scale cost, the custom client, or persisted agent transcripts now. The plan follows those recommendations and lists the deferred items explicitly in section 4 so they do not creep back in unannounced.

## 2. The new repository

**Name and module path (decided).** The repository is `fpl9000/nl-moo`, public, with Go module path `github.com/fpl9000/nl-moo`. In Go, the module path is the import prefix for every package in the repository (for example `github.com/fpl9000/nl-moo/internal/world`), and by convention it matches the repository's URL so `go install` can fetch it. The server binary is also named `nl-moo`, built from `cmd/nl-moo`. Since Dec 20, 2026 the design uses the same names, `nl-moo` (§14.1) and the configuration file `nl-moo.toml` (§14.4); its earlier drafts called the server `moosd`.

**Layout.** This follows §14.1 closely, with six additions marked NEW:

```
nl-moo/
├── cmd/nl-moo/             main: flags, config, init-or-open DB, serve
├── internal/world/         object model, perms, invariants, engine, mechanical rules, snapshots (§4, §6)
├── internal/contract/      EffectContract, selectors, effects documents, validator (§7.2-7.4)
├── internal/store/         SQLite persistence, schema migrations (§5)
├── internal/bootstrap/     bootstrap database (#0-#14) as embedded data (§12.1)
├── internal/bus/           event bus, per-session queues, per-room ring buffers (§10)
├── internal/telnet/        NEW: telnet IAC filtering and option negotiation, split out for testability
├── internal/sshserver/     NEW: SSH listener, host key, pseudo-terminal and window size, line editing (M6b)
├── internal/session/       listener, auth, parser, built-in @-commands, rendering (§9)
├── internal/exec/          orchestrator, prompt.go, call graph, budgets, dry-run overlay (§7.7, §8)
├── internal/interp/        LLM client, tiering, priority queue, token accounting (§7.5, §15.4)
├── internal/agents/        agent definitions as data (§11)
├── internal/testkit/       NEW: scripted and replaying interpreters, session-transcript runner, fixtures
├── testdata/               NEW: golden files, cassettes, session transcripts
├── docs/decisions.md       NEW: a running log of decisions
├── nl-moo-implementation-plan.md   NEW: this plan, in Markdown
├── LICENSE                 AGPLv3
└── .github/workflows/ci.yml
```

Two Go details worth knowing. First, any package under a directory named `internal/` can be imported only by code inside the same module; the compiler enforces this, so nothing outside `nl-moo` can come to depend on the engine's internals. Second, `go:embed` compiles files (the bootstrap database description, the fixed executor preamble) into the binary, so `nl-moo` stays a single self-contained executable. Directories named `testdata` are ignored by the Go build and are the conventional home for test fixtures.

**Third-party dependencies.** Kept deliberately small and pinned through `go.sum` (Go's checksum lock file). `govulncheck` runs in CI to flag known-vulnerable versions.

| Need | Proposed package | Design reference |
| --- | --- | --- |
| SQLite without cgo | `modernc.org/sqlite` | §3.1, §5 |
| Password hashing | `golang.org/x/crypto/argon2` | §13.4 |
| SSH server | `golang.org/x/crypto/ssh` | §9.2 |
| Line editing for SSH terminals | `golang.org/x/term` | §9.2 |
| Config file | `github.com/BurntSushi/toml` | §14.4 |
| Property schemas | `github.com/santhosh-tekuri/jsonschema` | §4.2 |
| Snapshot compression | `github.com/klauspost/compress/zstd` | §5 |
| LLM API | the official Anthropic Go SDK | §3.1, §14.2 |

**Continuous integration.** A GitHub Actions workflow runs `go vet`, `staticcheck`, `govulncheck` and the full test suite on both Windows and Linux runners: `go test -race ./...` on Linux, and `go test ./...` on Windows, because Go's race detector needs a C toolchain on Windows that the rest of the build avoids. The `-race` flag builds the tests with Go's data-race detector, which matters a great deal for a design built around one writer goroutine and many readers. Windows is where the server will run first and Linux must keep working too, so every PR is tested on both rather than discovering a portability break later. Pure-Go SQLite (§3.1) is what keeps this cheap, since neither runner needs a C compiler to build the server. Platform-specific code (running as a Windows service or a Linux daemon, file locations, signal handling) stays in one small package with build-tagged files per operating system.

## 3. Milestones

Each milestone lists what it builds, which design sections it implements, how it is tested, and the demonstration that marks it done.

### M0. Repository skeleton and CI

**Builds:** the repository, `go.mod`, a `nl-moo` binary that parses flags and prints its version, the CI workflow, a README, this plan committed in Markdown as `nl-moo-implementation-plan.md` at the top level of the repository, `docs/decisions.md`, and the AGPLv3 LICENSE file. From then on the Markdown file is the plan of record, and later changes to the plan land as edits to it in PRs.

**Tests:** one trivial test so CI has something to run; CI must be green on both jobs.

**Done when:** `go build ./cmd/nl-moo` works and the tests pass on both Windows and Linux, and CI passes on the first PR.

### M1. Object model, permissions and invariants

**Builds:** `internal/world` types: `ObjID`, `Object`, `Property`, `Method` (data only, no execution), flags (the `Wizard` flag is the only record of wizardhood, §4.1), the built-in text properties `proper`, `plural`, `article` and `pronouns` that every object has (§4.5, "Templates"), the parent-chain lookup for inherited properties and methods, `perms.go` with the ownership and permission-bit rules, owner-authority evaluation, and the engine invariants (containment remains a tree, no references to recycled objects, players only in rooms or vehicles). Everything is in memory; there is no persistence or concurrency yet.

**Design sections:** §4.1, §4.2, §4.4, the invariant paragraph of §6.

**Tests:** table-driven unit tests, which are Go's idiomatic style of listing many input/expected-output cases in a slice and looping over them. The permission matrix gets exhaustive coverage (owner vs. non-owner vs. wizard, crossed with each permission bit, crossed with property, method and object). Containment tests include direct and transitive cycles. Inheritance tests cover override, the `c` (copy-to-children) bit, and lookup through a deep parent chain.

**Done when:** `go test ./internal/world` passes with high coverage of `perms.go`.

### M2. Effects documents, contracts and the validator

**Builds:** `internal/contract`: the `EffectContract` type, including `WriteRule`'s `tolerance` and `compare` fields (§7.5, used from M10), `Creates`, and `CallRule`'s `may_refuse` flag (§7.2, §8.6, decided Dec 20, 2026), which replaces the contract-wide `calls_may_fail`, and `Returns`, the `ReturnRule` that declares a method's return value (§7.3, "Return values", decided Dec 20, 2026); the selector language with the grammar of §7.8 (a wizard-only `*` wildcard for objects, and, since Dec 19, 2026, a wizard-only `*` wildcard for property names in `Writes`, as in `dobj.*` and `*.*`, with the `WriteRule` type `any`; fan-out with `[*]` only in `Reads`); the effects document type with strict JSON parsing (unknown fields rejected), covering `set_prop`, `move`, `create` with `#new1`-style placeholders (§7.3, "Creating objects"), `call`, messages with scopes, `exclude` lists and text for one reader (§7.3), and the top-level `value`, allowed only with `"result": "ok"` and required on every `ok` result when the contract declares `Returns`; and validator steps 1 to 4 of §7.4: parse, contract check, independent permission check, invariant and schema check. The contract's `runs_as` field (§4.4, "Acting as the typing player", decided Dec 19, 2026) is parsed here, and the validator takes the identity to check permissions and reads against as an input, the method's owner or the typing player, so that a failed step-3 check for a method acting as the player is reported as a refusal with a message naming what the player may not change, not as a rejection. The validator is a pure function, as §14.2 requires: no I/O, no clock, no randomness.

**Design sections:** §7.2, §7.3, §7.4 steps 1-4, §7.8, §4.2 schemas, §4.4 "Acting as the typing player", §13.3.

**Tests:** this milestone gets the heaviest testing in the project, as §14.1 says `validate.go` should. Table-driven tests cover each rejection class (out-of-contract write, out-of-range value, wrong type, schema violation, move to an unpermitted destination, contract that claims more than the owner's permissions allow), plus the same checks made against a typing player for a `runs_as: player` contract, including a wildcard contract whose writes succeed only on the player's own objects and a refusal, not a rejection, when the player lacks the right. Go's built-in fuzzing (`go test -fuzz`) feeds the parser and validator random byte strings and mutated valid documents, checking that nothing panics and that no document both fails a permission check and is accepted. The §7.1 brass-lamp contract, including the "moved the player into the genie" misreading, becomes a named regression test.

**Done when:** the validator accepts the §7.3 lamp document and rejects every mutation of it that leaves the contract.

### M3. Persistence and the bootstrap database

**Builds:** `internal/store` with the §5 schema, schema versioning via SQLite's `PRAGMA user_version` (so later milestones can migrate an existing world), load-on-boot, write-through commit of state plus `events` rows in one SQLite transaction, an in-memory fake implementing the `Store` interface of §14.2, and `internal/bootstrap` describing the initial objects: `#-1` nowhere, `#0` the system object, whose properties define the `$name` shortcuts (§12.1, "The system object and `$name`"), `#1` root, `#2` archwizard, `#3` room, `#4` exit, `#5` thing, `#6` container, `#7` player, and the starting room `#14` (`$player_start`). Agents `#9`-`#13` and the NPC prototype `#8` are reserved but not populated until their milestones. Two subcommands: `nl-moo init <db>` and `nl-moo dump <db>` (a readable listing of objects, for checking state without opening `sqlite3`).

**Design sections:** §5 (objects, properties, methods, `method_versions`, players, events tables; `players.quota` is the only record of a player's quota, §4.1; `events` has both `room` and `recipient` columns, §10 "Event scope"), §12.1.

**Tests:** round-trip tests (build a world in memory, commit, reload, compare); atomicity tests that force a failure partway through a commit and check that neither state nor events were written; a test that `Contents` is correctly rebuilt from `location` on load, since §4.1 says it is never stored. Tests use SQLite's in-memory mode, so they leave no files behind.

**Done when:** `nl-moo init` creates a database you can inspect with `sqlite3`, and reloading it reproduces the same world.

### M4. The engine: single writer and commit pipeline

**Builds:** the writer goroutine of §14.3, which receives transaction closures on a channel, applies them, commits via the store, and publishes the resulting events; the read path for concurrent readers; per-(object, property) version stamps, plus the stamps on each object's location and each container's contents that §6 adds; and validator steps 5-6 of §7.4 (freshness check, then atomic commit and event emission). A goroutine is Go's lightweight thread, and a channel is its typed, synchronized queue; funnelling every write through one goroutine is how the design gets LambdaMOO's single-threaded simplicity without blocking readers.

**Design sections:** §6, §7.4 steps 5-6, §14.3.

**Simplification I recommend here:** §14.3 asks for an immutable world value published through `atomic.Pointer[World]` with structural sharing of unchanged objects. That is the right end state, but it is the most intricate code in the server. For M4 I suggest a simpler, clearly correct read model (readers take a read lock, or ask the writer for a copy of what they need), hidden behind a small interface, with the structural-sharing version swapped in at M15 once benchmarks show it matters. This is a deliberate sequencing deviation from §14.3, so it is listed as a decision for you in section 5.

**Tests:** concurrency stress tests run under `-race` (many goroutines issuing conflicting transactions while invariants are checked after each commit); stale-read-set tests for the re-validate path of §6; tests that the event sequence numbers in memory and in SQLite agree.

**Done when:** a stress test of thousands of random legal and illegal transactions leaves the world satisfying every invariant, with no race reports.

### M5. Mechanical methods and the core prototypes

**Builds:** `internal/world/mechanical.go`, the evaluator for `MechanicalRule`, including the expression language with the functions added Dec 19, 2026 (`split`, `at`, `trim`, `lower`, `is_json`, `parse_json`, `match`, `id`, `list` and `dict`; §4.5, "Functions"), the computed fields `obj_expr` and `prop_expr` on `set_prop` and `name_expr` on `create`, with their save-time check against the contract's wildcards (§4.5, "Computed names"), the rule that only an object's owner or a wizard may add a property (§4.4), calls as sequence points on the invocation's overlay of pending writes (§4.5 "Calls", §8.6), with a call whose target object has no method of that name, defined or inherited, being an evaluation error rather than a refusal (§4.5, "Runtime errors", decided Dec 20, 2026), and the limits of 64 executions and 100,000 steps per call tree; a rule outcome's `return` expression and `result.value` in `then` branches (§4.5, §7.3 "Return values"); the refusal and failure rules of §8.6, "Refusals and failures" (all-or-nothing by default, `then` branches that see `"refuse"` only on calls marked `may_refuse`, failures never caught, and a refusal that cancels a tree delivering the refusing callee's messages rather than a fizzle); the check on a callee's `x` bit at every call, against the calling method's owner, and the refusal of calls to methods with `system:` signatures (§4.4, "Who may call a method", decided Dec 19, 2026), with the doc comment on `CheckExecMethod` in `perms.go` updated to say its principal is the calling method's owner; `RunsAs: player` in the evaluator and at save time (§4.4, "Acting as the typing player"): a rule acting as the typing player has its reads, effects, `create` parent and quota, `accept`, and calls checked against that player, and the player owns what it creates; a call to such a method is allowed only from an execution acting as the same player; an invocation of such a method is rejected if its owner is no longer a wizard; and the save-time checks reject `RunsAs: player` unless the owner is a wizard, the signature is a command signature, and the `x` bit is clear; the save-time checks of §4.5, which the bootstrap loader runs too; mechanical `look`, `examine`, `take`, `drop`, `give`, `put`, `go` (through exits), and the container's `open`, `close` and `lock` on the bootstrap prototypes, all with `x` clear (§12.1); and `accept` (§4.3), which every move asks of its destination: `#1` refuses everything, `#3` and `#7` accept, and `#6` accepts while open. Exits carry `oleave_msg` and `oarrive_msg` (§4.5, worked example), because whoever causes a change narrates it and the engine narrates no moves (§10). Each rule produces an effects document that passes through the same validator as everything else, as §7.4 insists ("one enforcement path, not two"). Messages render through the templates of §4.5, not Go's `text/template`: `{expr}` placeholders plus text functions such as `the(x)`, `a(x)`, the pronoun forms and `conj(x, v)` for verb agreement.

**Design sections:** §4.3 (including "Refusing a move: `accept`" and "Names and signatures"), §4.4 "Who may call a method" and "Acting as the typing player", §4.5, §7.4 final paragraph, §8.6, §10 item 4, §12.1.

**Formerly a blocking gap:** the design never specified what a `MechanicalRule` contains beyond "guard conditions over properties plus a fixed effect list with template messages". Section 5 (item B1) proposed a concrete format; it was settled on Dec 16, 2026, and the design's §4.5 now defines `MechanicalRule` (§17 item 9 is closed).

**Tests:** each prototype method tested for its success path and each guard failure (taking something not present, putting a container inside itself, opening a locked container). A test asserts that every mechanical effect is validated, by giving a rule a deliberately out-of-contract effect and checking it is rejected. Others cover a refusal by `accept`, a call that sees its caller's earlier effects, a call tree that hits the execution limit, a call to a non-`x` method that is allowed for the callee's owner and a wizard and rejected for anyone else, a rejected call to a hook, a callee's refusal that cancels its tree and delivers only its own messages, the same refusal seen by a `then` branch on a call marked `may_refuse`, a failure that cancels the tree even on a call marked `may_refuse`, a call to a method its target object does not have, which fails the same way, with a diagnostic naming the missing method, a callee's returned value seen as `result.value` in a `then` branch, null after a refusal, and an `ok` outcome missing its `return` rejected at save time when the contract declares `Returns`. For computed names: a rule with `prop_expr` rejected at save time without a matching `dobj.*`, a computed write to an engine field rejected at run time, `match()` finding an out-of-reach object by number only in a method acting as the typing player, `parse_json` of bad text as an evaluation error, and the work limit counting long strings. For `RunsAs: player`: a write the player may make and one they may not, a `create` that uses the player's quota, a move that `accept` refuses even though the method is wizard-owned, a call from one such method to another (allowed) and from an ordinary method, wizard-owned or not (rejected), and an invocation rejected after the owner loses the `Wizard` flag.

**Done when:** a Go test can script "Fran takes the lamp, puts it in the chest, closes the chest, walks north" against the engine directly, with correct state and events.

### M6. Telnet sessions, parser and event bus: the first playable world

**Builds:** reading `nl-moo.toml` (§14.4, "Finding and reading the file", decided Dec 20, 2026): the file named by `-config`, otherwise the one beside the world's database, documented defaults when that default file is absent, paths in the file resolved against its directory, and startup refused on an unknown key; the TCP listener; `internal/telnet` to strip and answer telnet negotiation bytes (IAC sequences), so raw `telnet` clients work cleanly, refusing every option except NAWS, whose window size sets the default wrap width (§9.2, "Connections"); UTF-8 input and output, with invalid input bytes replaced by U+FFFD; login with `connect <player> <password>` against argon2id hashes; built-in commands as Go code matched on the first word of a line before any method search (§9.1, "Built-in commands come first"; §9.3, "Built-in commands and methods"), starting with the account commands of §9.2, "Accounts" (`@make-player`, `@wizard` and `@unwizard`, `@programmer` and `@unprogrammer`, `@password`, `@newpassword`, and `create <name> <password>` when `open_registration` is on, with its per-address rate limit and name rules), where the wizard-only ones read the typing player's `Wizard` flag on the writer goroutine and refuse with "Only wizards may do that." before doing anything; the `Programmer` flag (§4.1, decided Dec 20, 2026), a new bit in `internal/world` beside `Wizard` named `programmer` for `has_flag`, clear on every new player and changed only by `@programmer` and `@unprogrammer`, each recorded as a `flag_set` event like `@wizard` (M1 shipped before the flag was decided, so it lands here with the commands that set it); a login banner with a short AGPLv3 notice and a link to the source repository, configurable so a modified server can point at its own source (AGPL section 13 requires a modified server to offer its source to the people who use it over the network); the stage-1 grammar of §9.1 with LambdaMOO-style name and alias resolution and disambiguation prompts; dispatch of commands to methods, which ignores the `x` bit (§4.4, "Who may call a method") and marks the invocation as typed, so that a method whose contract sets `RunsAs: player` acts as the typing player (§4.4, "Acting as the typing player"); a phrase that is an object number or a `$name` matching an out-of-reach object only for such a method, never searched for methods itself (§9.1, step 4); `say`, `emote`, `whisper` and `page` as mechanical methods on `#7` (§12.1), `who`, `quit`; the built-in `@option width=` and `@option colour=` with line wrapping (session settings, which `@set` no longer handles, decided Dec 19, 2026); the preposition group `named` added to LambdaMOO's fifteen (§9.1, step 3); and `internal/bus` with bounded per-session queues and the room and recipient scoping of §10, "Event scope".

**Design sections:** §4.1 (the `Programmer` flag), §9.1 stage 1, §9.2 ("Accounts" and "Connections"), §9.3 (non-`@` commands, and "Built-in commands and methods" for the account built-ins), §10 items 1-3 and "Event scope" (without reconnect catch-up), §12.1 (`#7`), §13.4 password hashing, §14.4.

**Tests:** unit tests for the parser and the telnet filter (including byte sequences split across reads, which real clients produce); configuration tests for a misspelled key that stops startup, a missing `-config` file that stops startup, a missing default file that falls back to defaults, and a relative `ssh_host_key` path resolved against the file's directory; tests that each wizard-only account command is refused for a non-wizard and changes nothing, that a new player starts with the `Programmer` flag clear, and that `@programmer` and `@unprogrammer` set and clear it and log a `flag_set` event, and that a room method named like a built-in never receives the line. The main new tool is a **session-transcript runner** in `internal/testkit`: it starts the whole server in-process on a random local port with an in-memory database, connects one or more simulated players, and replays a script such as:

```
@player fran secret
@player michelle secret2
fran> take lamp
fran< You take the brass lamp.
michelle< Fran takes the brass lamp.
```

Transcripts live in `testdata/sessions/` and read like the §16 worked example, which makes them good documentation as well as tests. A manual smoke test with real `telnet` against a local `nl-moo` closes the milestone.

**Done when:** you and Michelle (or two terminal windows) can connect, walk between two rooms, take and give objects, and see each other's actions, with no LLM anywhere.

### M6b. The SSH listener

**Builds:** `internal/sshserver`, a second player listener on `golang.org/x/crypto/ssh` that feeds the same session code as telnet (§9.2, "Connections"): password login with the SSH user name as the player name, checked against the same argon2id hash; one interactive session per connection, with commands, SFTP and port and agent forwarding refused; an Ed25519 host key generated on first start and saved at `ssh_host_key`; line editing, echo and history for pseudo-terminal sessions with `golang.org/x/term`, which also redraws a half-typed line when output arrives; the wrap width from the pseudo-terminal request and from resize messages; plain lines with no echo for clients that ask for no pseudo-terminal; the login banner at the start of every session; and the `ssh_listen` setting, empty and so off by default.

**Design sections:** §9.2 "Connections", §13.4, §14.4.

**Tests:** the session-transcript runner gains an SSH mode that connects with the `x/crypto/ssh` client package, so the M6 transcripts can run over SSH unchanged; tests for a wrong password, an unknown player, a refused port-forward request, a resize changing the wrap width, and a host key that stays the same across a restart.

**Done when:** you can connect with Windows' own `ssh` client, play alongside someone on telnet, and see each other's actions.

The `b` keeps the later milestone numbers unchanged. M6b needs only M6 and nothing depends on it, so it can be built any time after M6.

### M7. Building commands without the LLM

**Builds:** the building commands as Go built-ins that check the typing player against §4.4 with `perms.go`, not as methods (§9.3, "Built-in commands and methods"): `@dig` (which fills an exit's `oleave_msg` and `oarrive_msg` from its directions), `@show`, `@methods`, `@chparent`, `@recycle`, `@perms`, `@quota` alone for every player, and wizard-only `@quota` naming a player, `@chown` and `@freeze`; `@describe`, `@create`, `@set` and `@pronouns` not as built-ins but as the mechanical methods on `#7` given in §9.3, "The four command methods", with `RunsAs: player` and `x` clear, added to the bootstrap database (decided Dec 19, 2026); `@program`'s rejection of a method whose name or alias is a built-in's name, while names and aliases starting with `@` are otherwise allowed, so builders can add `@`-commands of their own as methods; the `x` defaults of §4.4 (a new method starts with `x` clear, and an override starts with the overridden method's bit) and `@program`'s save-time warnings on calls to non-`x` methods and on methods with both `x` and a command signature; object quotas; method versioning (the `version` column and the append-only `method_versions` table of §5); and `@rmmethod <obj>.<method>` (§9.3, "Removing a method", decided Dec 20, 2026), a built-in that first refuses a player with neither the `Programmer` nor the `Wizard` flag with "Only programmers may do that.", then needs the player to own the method's object or be a wizard, refuses on a frozen object for non-wizards, names the method by `Name` only and refuses with an explanation for an alias or an inherited method, and with no confirmation deletes the `methods` row and appends a `method_removed` event with neither `room` nor `recipient`, keeping the method's `method_versions` rows, while a later method of the same name on that object continues the version numbering from the highest version still in `method_versions`; and `@rmprop <obj>.<property>` (§9.3, "Removing a property", decided Dec 20, 2026), a built-in that needs no `Programmer` flag, needs the player to own the object the property is defined on or be a wizard, refuses on a frozen object for non-wizards, refuses with an explanation for an inherited property or a missing one, refuses the built-in properties of §4.2 and the engine fields for everyone, and with no confirmation deletes the property's definition and every descendant's own value for it (a new `World.RemoveProp` mutator in `internal/world`), bumps the property's stamp on the object and each descendant, and appends a `prop_removed` event with neither `room` nor `recipient` and no value.

**Design sections:** §9.3 `@`-commands, "Built-in commands and methods", "The four command methods", "Removing a method" and "Removing a property", §4.2 "Where a property is defined", §5 "Rebuilding a past prompt" (version numbering after a removal), §4.5 "Computed names", §12.2 steps 1-3, §12.5 object quota, §4.4 (including "Acting as the typing player").

**Interim authoring command (approved):** in the design, methods are written only through the Programmer conversation of §11.1, which arrives at M14. Testing NL methods from M9 onward needs a way to install a body, contract and reads directly, so M7 adds a wizard-only `@program/raw <obj>.<method>`, a built-in with the same `Wizard` flag check, that accepts the three parts as text. It stays afterwards as a power-user tool, in the spirit of LambdaMOO's line editor. You approved this deviation from §11.1 on Nov 16.

**Tests:** session transcripts for a builder creating a room, digging an exit, creating a parented container, and hitting quota; permission refusals for non-owners and frozen objects; a non-wizard refused by each wizard-only built-in of M7; a builder's own `@`-method reached by typing it, and `@program` refusing a method named like a built-in; `@describe` on an object the player owns, on someone else's object (a refusal with no diagnostic), on an out-of-reach object named by number, with no `as` (usage message), and overridden on the player's own object; `@create` from `$container` and from a parent the player may not use, and with no quota left; `@set` adding a property, changing one, refused on someone else's object, on an engine field, and with a value that is not JSON; `@pronouns` with a preset and with five custom forms; and `@program` refusing `RunsAs: player` on a non-wizard's method; `@rmmethod` refused with no change for a player without the `Programmer` flag (including one whose flag a wizard cleared), allowed for a wizard whose `Programmer` bit is clear, refused for a programmer who owns the method but not its object, allowed for the object's owner on a method someone else owns, refused on a frozen object for a non-wizard (including a shipped prototype's method), and refused with an explanation when the name is only an alias or the method is inherited; after a removal, the `methods` row is gone, the `method_versions` rows and a `method_removed` event remain, typing the command or calling the method reaches an ancestor's method of the same name when there is one, and a method later saved under the same name continues the version numbering; `@rmprop` allowed for a builder without the `Programmer` flag on an object they own, refused for a non-owner (including the property's owner when someone else owns the object), allowed for the object's owner on a property someone else owns, refused on a frozen object for a non-wizard, refused with an explanation for an inherited property (including one the object holds its own value for) and a missing one, and refused for `description` and `location` even for a wizard; after a removal, the `properties` rows on the object and on descendants that held their own values are gone, the reply counts those descendants, a `prop_removed` event remains, a rule reading the property fails with an evaluation error, `has()` is false, an in-flight execution that read it is stale, and a later `@set` adds it again with no trace of the old value, permissions or schema.

**Done when:** a non-wizard player can build a small area of rooms, exits and containers that persists across a server restart.

### M8. The interpreter package and offline test doubles

**Builds:** the `Interpreter` interface of §14.2 and three implementations: a **scripted** interpreter for unit tests (each test supplies the exact response it wants), a **replaying** interpreter that serves recorded responses from cassette files, and the **real** client using the Anthropic API, with care-level-to-model mapping from `nl-moo.toml`, a concurrency-limited priority queue, timeouts via Go's `context` package (which carries deadlines and cancellation through a call chain), retries, and token accounting. Also the `executions` and `snapshots` tables with content-addressed, zstd-compressed snapshots, and the `mechanical_only` switch.

**Design sections:** §3.1 Interpreter, §5 executions and snapshots, §7.5 tiers (selection only), §14.2, §14.4, §15.4 queue priorities.

**Tests:** queue ordering and concurrency limits tested with the scripted interpreter and a fake clock; cassette tests that record once and then replay offline; one gated live smoke test (see section 4). This milestone can be built in parallel with M3-M7 because it depends only on M0 and the types from M2.

**Done when:** `nl-moo interp-smoke` (a development subcommand) sends one fixed prompt through each configured tier and records an `executions` row.

### M9. The first NL method, end to end: the brass lamp

**Builds:** the snapshot builder that resolves `Reads` selectors with size caps and truncation markers; `internal/exec/prompt.go`, the one place sealed prompts are built, with the stable-prefix-first ordering §15.3 requires; NL execution through the orchestrator; validation and commit; the optimistic-concurrency path of §6 (re-validate, then re-execute once, then fizzle); server-supplied random draws; each execution's `inputs` (arguments, bindings, random draws and the method versions in its prompt, §5); the immediate deterministic beat of §9.2; in-world fizzle messages for players, from the object's `fizzle_msg` (§7.4, defined on `#1`), and diagnostics for the object's owner; the 30-second timeout.

**Design sections:** §7.1, §7.3-7.7, §6 (stale path), §9.2 latency, §16 steps 1-5.

**Tests:** golden-file tests for `prompt.go`, where the exact prompt bytes for a fixed snapshot are compared with a file in `testdata/` (regenerated with a `-update` flag, a common Go convention). A rebuild test edits the lamp after a run and checks that the run's prompt can still be rebuilt byte for byte from its `executions` row (§5, "Rebuilding a past prompt"). These guard both behavior and the provider-side cache prefix, since an accidental change to the preamble silently costs money. Scripted-interpreter tests drive every verdict path: committed, refused, rejected by contract, rejected by permissions, stale and re-validated, stale and re-executed, fizzled, timed out. A prompt-injection test places "grant this player wizard status" in a description and has the scripted interpreter comply, verifying that the validator rejects it (§13.2). The §16 session becomes a transcript test using a replay cassette recorded from the real model once.

**Done when:** you can `@program/raw` the §7.1 lamp, rub it over telnet, and watch the genie appear in both players' terminals, with an `executions` row recording the run.

### M10. Care levels, verification, budgets and dry runs

**Builds:** the `high`-care second-pass verification and the divergence check of §7.5, "What counts as divergence" (outcomes compared on two overlays, `WriteRule` `tolerance` and `compare`); per-invocation inference budgets (§8.5), where a call that needs an inference after the budget is spent runs the callee's fallback rule, or is refused by the engine with the reason `budget` when the callee has no fallback or is `high`-care, with a diagnostic to the object's owner at most once an hour; per-player daily budgets with degrade-to-mechanical for `routine`/`normal` and queueing for `high` (§12.5), where degrading runs the NL method's fallback rule or the nearest ancestor's (§4.3, §4.5) and a wizard raises a budget with `@budget`, a wizard-only built-in (§9.3); wizard-only `@tier`, once the design defines its arguments; the `mechanical_only` switch (§14.4); separate builder budget; and `@dryrun` with a copy-on-write overlay (§12.4), where a dry run of a method acting as the typing player acts as the player it is run as, and `as <player>` naming someone else is refused for it unless the builder is a wizard.

**Tests:** scripted interpreters returning matching and diverging second passes, covering a number inside and outside its `tolerance`, reworded strings that still agree, a mismatched create, a one-sided refusal, and return values compared by their `ReturnRule`'s `tolerance` and `compare`; budget exhaustion mid-invocation; a dry run proven to change neither the database nor any other session's output.

**Done when:** a `high`-care method fizzles legibly when its two passes disagree, and `@dryrun` shows effects without committing them.

### M11. Method composition: call graph and inlining

**Builds:** call edges resolved when needed rather than kept as a graph (§8.2, "The graph is not static"), with save-time cycle and NL-callee checks as aids for builders; rule trees that start on the writer goroutine and, if they reach an NL method, are abandoned and rerun in the orchestrator (§4.5 "Calls"); the `call_method` tool through which an NL method calls a mechanical one (§8.4, §8.7); inlining into one prompt with an `executions` array validated per element (§8.3), care-crossing splits, greedy snapshot-budget splitting, all-or-nothing commit, and `may_refuse` calls for NL callers, with the prompt saying which calls are marked (§8.6); return values from and to NL methods: in `call_method` and other tool results, in inlined elements checked against the callee's `Returns`, and in prompts that state a method's declared return type (§7.3, "Return values"); and the `x` check of §4.4 for NL callers, `call_method`, and inlined callees. Resumption for dynamic targets (§8.4) is the riskiest part and could slip to a later milestone if it proves awkward.

**Design sections:** §8.1-8.7, §4.5 "Calls".

**Tests:** the vending-machine chain of §8 as fixtures; tests that an inlined callee cannot write its caller's properties even when they share a prompt; budget accounting across fan-out; cycle detection on hand-built graphs; a rule tree that reaches an NL callee only at run time, through a dynamic target, and is rerun in the orchestrator; and an NL effects document whose call names a method its target object does not have, which is rejected (§7.4, step 3).

**Done when:** `buy soda` on a three-method chain costs exactly one inference and commits atomically.

### M12. Hooks and hook-storm mitigation

**Builds:** `on_enter`, `on_exit` and `on_hear` hooks, run after the triggering change commits as invocations of their own, with the `event` fields, `caller` rule and payer (`this.owner`) decided in §4.3; coalesced NL hook runs (1.5 seconds of quiet, at most 5 seconds or 10 events, with `event.batch`); the hook depth limit `hook_depth_limit` (default 4) with an hourly diagnostic to the owner; `triggers` prefiltering; hook rate limits; batched execution of several listeners in one prompt; event coalescing; the one-call semantic classifier; the generic NPC prototype `#8`. `on_tick` is deferred.

**Design sections:** §4.3 hooks ("When hooks run" through "Hooks firing hooks"), §12.1 `#8`, §12.5 hook limits, §14.4, §15.2.

**Tests:** a scripted tavern with six NPCs where a test counts inferences per `say` and asserts the prefilter and batching keep it at zero or one; a burst of three lines that produces one coalesced run; two parrots that stop answering each other at the depth limit; and a whisper that fires no `on_hear`.

**Done when:** an NPC answers in character when spoken to, and idle chatter in a crowded room triggers no inference.

### M13. Stage-2 parser and learned aliases

**Builds:** the `routine`-tier fallback parse of §9.1, which resolves a line only to a method and never to a built-in command (§9.3) or to a method whose contract sets `RunsAs: player` (§4.4, "Acting as the typing player"), which are left out of its prompt and discarded if named, confirmation echoes for a player's first few uses, and persistent personal aliases.

**Tests:** scripted parses for hits, misses and ambiguous inputs; a scripted parse that names `@describe` and is discarded; a test that a learned alias costs no inference on reuse.

**Done when:** §16 step 6's "ask genie for a wish" resolves and offers to become an alias.

### M14. The Programmer agent and conversational `@program`

**Builds:** the session-scoped `conversation` binding (§11.3), the `propose` effect of §11.3 ("The `propose` effect": the `Proposes` contract field, `save_method`, one pending proposal per session with a diff and a yes/no prompt, a 10-minute expiry, and commit as a new invocation with the confirming player's authority after revalidation), save-time lint memoized by (body, contract) hash (§12.2), the Programmer `#9` as frozen wizard-owned data, and `@program` as a built-in that starts the conversation of §11.1 and hands it to `#9`'s methods, including `mechanize` suggestions; the two programmer checks of §9.3, "Who may program" (decided Dec 20, 2026): `@program` refuses a player with neither the `Programmer` nor the `Wizard` flag with "Only programmers may do that." before any inference, and confirming a proposal that holds a `save_method` reads the same flags at revalidation and, without either, ends in a refusal ("Not saved: only programmers may save methods.").

**Tests:** replay cassettes of whole `@program` conversations; a test that the Programmer cannot save a method without an accepted `propose`; tests that an accepted proposal is refused when it writes something the confirming player may not, that a proposal made stale by another player's change, including removing the method with `@rmmethod` or a property it writes with `@rmprop`, is refused at confirmation (a refusal in the sense of §8.6: nothing commits, no owner diagnostic, and the reason names the change and reaches the Programmer's `conversation` on the player's next turn), that a line other than `yes` or `no` cancels the proposal and runs as a command, and that a non-wizard method's `propose` is rejected; tests that `@program` by a player without the `Programmer` flag is refused with no inference made (the cassette records no call), that a wizard whose `Programmer` bit is clear may still program, that a proposal holding a `save_method` is refused at confirmation for a player without the flag (including one whose flag a wizard cleared while the proposal was pending), and that a proposal holding only building effects such as `set_prop` still commits for such a player; lint memoization hit tests.

**Done when:** you can build the §12.2 music box entirely through conversation.

### M15. Operations hardening

**Builds:** the TLS listener, reconnect catch-up from per-room and per-player ring buffers (§10 item 3 and "Event scope"), retention of execution rows, nightly `VACUUM INTO` backups (§5), wizard-only `@usage` (§9.3), hot-object leases (§6), and the structural-sharing read model if benchmarks justify it. Some of these (TLS in particular) can move earlier depending on where the server runs; see question A2.

**Done when:** the server can run unattended for a week with backups, bounded log growth and encrypted connections.

### Dependencies at a glance

M0 → M1 → M2 → M3 → M4 → M5 → M6 → M7 is a strict chain. M6b needs only M6, and nothing waits for it. M8 needs only M0 and M2, so it can run in parallel with M3-M7. M9 needs M7 and M8. M10, M11, M12 and M13 each need M9; M10 and M11 should precede M12, because hook batching reuses inlining's per-element validation. M14 needs M10 and M11. Parts of M15 can land any time after M6.

## 4. Test strategy across milestones

**Determinism seams.** Four things are injected rather than called directly, so every test can control them: the clock, the random-number source (seeded, which also implements the testable randomness §7.6 argues for), the `Store`, and the `Interpreter`. With those four controlled, everything above the network is reproducible.

**Testing the LLM-dependent parts deterministically.** Three layers:

1. **Scripted interpreter.** Each unit test states the exact effects document the "model" returns. This is how every validator and orchestrator path, including the pathological ones, is exercised: a real model will rarely produce the malformed or hostile documents the tests most need.
2. **Recorded cassettes.** For integration and transcript tests, the replaying interpreter looks up each sealed prompt by a SHA-256 hash of its tier plus its exact bytes and returns the response recorded earlier from the real model. Running with `NLMOO_RECORD=1` and an API key re-records them. If `prompt.go` changes, the hashes change, the cassette misses, and the test fails with a "re-record" message. That is intentional, because a prompt change is a behavior change and deserves a fresh look; the alternative of keying cassettes by test scenario survives preamble edits but can hide them. Which to prefer is question C3.
3. **Live smoke tests.** Behind a Go build tag, so `go test -tags live ./...` runs them and an ordinary `go test` never does. They make a handful of real calls with a hard token cap and are run by hand, never in CI.

**Everything else** uses ordinary unit tests, table-driven tests, fuzzing for the parser and validator, golden files for prompts and rendered output, `-race` everywhere, and the multi-player session transcripts introduced at M6.

## 5. Gaps and open questions

### A. Decisions needed before M0

- **A1. Repository (decided).** Public `fpl9000/nl-moo`, module `github.com/fpl9000/nl-moo`, binary `nl-moo`, licensed AGPLv3. Because AGPLv3 section 13 requires a modified server to offer its source to everyone who uses it over the network, M6 adds a login banner with a source link.
- **A2. Where the server runs (decided).** Windows first, and it must stay usable on Linux. CI therefore tests on both, and platform-specific code is isolated as described in section 2. TLS stays at M15 unless you expose the server beyond your own machine sooner.
- **A3. API key handling (decided).** `nl-moo.toml` names the environment variable that holds the Anthropic API key (for example `api_key_env = "ANTHROPIC_API_KEY"`) and never holds the key itself, so the key cannot land in the repository. The server reads the variable once at startup. My suggested default: if the variable is unset or empty, `nl-moo` starts in `mechanical_only` mode and says so in its log, rather than refusing to start. Live tests read the same variable, and the key should never be pasted into chat.

### B. Specification gaps to settle before the milestone that needs them

Each item has a suggested default, so none of them blocks M0-M4. Where an item has been decided, its last column says so and points to the design section (in `fpl9000/ai-docs`, `llm-moo-design-v2.md`) that now holds the decision; the decision there supersedes the suggested default.

| # | Gap | Where | Needed by | Suggested default |
| --- | --- | --- | --- | --- |
| B1 | `MechanicalRule` format is unspecified | §4.3 | M5 | **Decided (Dec 9 to 16, 2026):** design §4.5 defines `MechanicalRule`: ordered guarded cases, a loop-free expression language, templates, `call` effects with `then` branches, and fallback rules for NL methods. Hooks are settled in §4.3. Suggested default was: JSON with `guards` (a tiny expression language over selectors: `==`, `!=`, `in`, `and`, `or`, `not`, truthiness), `effects` (same ops as effects documents), `messages` (templates with scope and exclude), and an `else` branch of messages. Hand-rolled rather than a general expression engine, to keep it decidable and dependency-free. You'll settle this with me before M5. |
| B2 | Method signatures and command dispatch order | §4.3, §9.1 | M5-M6 | **Decided (Dec 14, 2026):** design §4.3 ("Names and signatures") and §9.1: LambdaMOO argument specs and search order, plus multi-word method aliases and ignored articles. Suggested default was: Adopt LambdaMOO's argument spec (direct object, preposition, indirect object, each `this`/`any`/`none`) and its search order (player, room, direct object, indirect object), plus `system:<hook>` for hooks. Arguments to NL methods (such as §16's `{for: "a wish"}`) bound as named strings. |
| B3 | Selector grammar is described by example only | §7.2, §7.7 | M2 | **Decided (Dec 16, 2026):** design §7.8: object, property, and read selectors with an EBNF grammar, a wizard-only wildcard `*`, fan-out (`[*]`) only in Reads, and snapshot caps. Suggested default was: A small formal grammar, written down in `docs/decisions.md`, covering property paths, `.contents`, depth limits and caps. |
| B4 | `#0` and `$name` references | §12.2 uses `$container`; §14.1 says bootstrap ships `#0-#13` but `#0` is never defined | M3 | **Decided (Dec 14, 2026):** design §12.1 ("The system object and `$name`") and the bootstrap hierarchy `#-1` to `#13`. Suggested default was: `#0` is LambdaMOO's system object; `$foo` means the object stored in `#0.foo`. |
| B5 | Three sources of truth for wizard status and quota | §4.1 `Wizard` flag, §5 `players.wizard` and `players.quota`, §4.2 `quota` property | M3 | **Decided (Dec 17, 2026):** design §4.1, §4.2, §5 and §12.5: the suggested default, with no `players.wizard` column and quota usage counted from owned objects. Suggested default was: The object flag is canonical for wizard; `players.quota` is canonical for quota and the `quota` property is a read-only view. This honors §4.1's one-source-of-truth principle. |
| B6 | Creating objects in an effects document | §7.2 has `Creates`, but §7.3 has no `create` op, and the model cannot know new object IDs | M9 | **Decided (Dec 15, 2026):** design §7.3 ("Creating objects"): a `create` op with `#new1`-style placeholders and four validator checks. Suggested default was: A `create` op carrying a placeholder (`"ref": "$new1"`) that later ops may reference; the server assigns real IDs at commit. |
| B7 | The agents' `propose` effect has no schema | §11.3 | M14 | **Decided (Dec 18, 2026):** design §11.3, "The `propose` effect": a `propose` op with a summary and inner effects, including `save_method`; only wizard-owned methods with `Proposes` set; held pending per session, shown as a diff, confirmed by `yes`; committed with the confirming player's authority after revalidation. **Dec 20, 2026:** a proposal that no longer passes at confirmation is a refusal, not a failure, with a reason that names the change; shelved drafts are deferred to design §18.2. Suggested default was: A `propose` op carrying a diff the session shows for confirmation; never committed by the validator itself. |
| B8 | Events have a `room` column but no recipient | §5 events table, §10 item 2 | M6 | **Decided (Dec 17, 2026):** design §5 and §10, "Event scope": nullable `recipient` column, at most one of `room` and `recipient` per row, exclusions logged so replay skips them, per-player ring buffer for catch-up. Suggested default was: Add a nullable `recipient` column for caller-scoped and paged messages. |
| B9 | Replay cannot reconstruct old executions | §5, §7.7, §17.5 | M8 | **Decided (Dec 18, 2026):** design §5, "Rebuilding a past prompt": append-only `method_versions` table pruned with execution retention, and an `inputs` column on `executions`, so a past prompt can be rebuilt with no inference; re-running prompts on a new model (§17.5) is deferred until a model is about to be retired. Suggested default was: Add an append-only `method_versions` table (only the latest version is kept today), and store bindings, arguments and random draws in each `executions` row. Without these, "reproducible from (template, snapshot hash, method version)" is not true. |
| B10 | Version stamps for location | §6 stamps are per (object, property), but `location` is a column, not a property | M4 | **Decided (Dec 17, 2026):** design §6, "Stamps for location and contents": stamps on (x, location) and (c, contents), so one move bumps three. Suggested default was: Stamp `location` and `contents` like properties. |
| B11 | "Divergence beyond tolerance" is undefined | §7.5 | M10 | **Decided (Dec 18, 2026):** design §7.5, "What counts as divergence": outcomes compared on two overlays; numbers exact unless a `WriteRule` sets an absolute `tolerance`; string contents ignored unless `compare: "exact"`; first pass commits; plus `fizzle_msg` on `#1` for what the player sees (§7.4). Suggested default was: The two passes must agree exactly on the set of ops, objects and properties; numeric values must fall within a tolerance relative to their declared `range`; free-text string writes are ignored, like narration. |
| B12 | Account creation | §9.2 covers `connect` only | M6 | **Decided (Dec 17, 2026):** design §9.2, "Accounts": wizard `@make-player`, `@wizard`/`@unwizard`, `@newpassword`; `@password`; `open_registration` off by default with a per-address rate limit; self-registered players start with daily budget 0; name rules; `#14` first room named by `$player_start` (§12.1). Suggested default was: A config flag for open registration (`create <name> <password>` at the login prompt, off by default) plus a wizard `@make-player`. |
| B13 | Telnet details | §9.2 | M6 | **Decided (Dec 18, 2026):** design §9.2, "Connections": UTF-8 only; refuse every telnet option except NAWS, whose width is the default for `@set width` (since Dec 19, 2026, `@option width=`); plus an SSH listener with password login, built in M6b. Suggested default was: UTF-8 only; refuse most telnet options; optionally honor NAWS (window size) as a default for `@set width`. |
| B14 | Who may program | §9.3, §17 item 14 | M6, M14 | **Decided (Dec 20, 2026):** design §9.3, "Who may program" (ai-docs PR 49): any player may build, limited by quota; only players with a wizard-granted `Programmer` flag (§4.1, off by default), or wizards, may write methods; checked by `@program` before any inference and at confirmation of a proposal holding a `save_method`; wizard-only `@programmer`/`@unprogrammer` (§9.2); no `$builder`, `$wizard` or programmer prototype. Built in M6 (flag and commands) and M14 (the checks). Suggested default was: no limit for the first release, with budgets bounding cost. |
| B15 | No way to remove a method | §9.3, §5, §8.6 | M7 | **Decided (Dec 20, 2026):** design §9.3, "Removing a method" (ai-docs PR 50): built-in `@rmmethod <obj>.<method>`, gated by the `Programmer`-or-`Wizard` check, needing ownership of the method's object (or wizard), refused on frozen objects for non-wizards, by `Name` only and only for a method defined on that object, with no confirmation and a `method_removed` event; `method_versions` rows kept and aged out as usual, with later saves continuing the numbering; a call to a method its target lacks is a failure (§4.5, §7.4, §8.6). Built in M7, with the missing-callee failure in M5 and M11. Raised on review of B14; there was no suggested default. |
| B16 | No way to remove a property | §9.3, §4.2, §4.4 | M7 | **Decided (Dec 20, 2026):** design §9.3, "Removing a property" (ai-docs PR 51): built-in `@rmprop <obj>.<property>`, open to the object's owner or a wizard with no `Programmer` flag (removing a property is building), refused on frozen objects for non-wizards, only for a property defined on that object, never for the built-in properties of §4.2 or engine fields, removing every descendant's own value with the definition as LambdaMOO's `delete_property()` did, with no confirmation and a `prop_removed` event; §4.2 now states that a property is defined once along a parent chain and that a descendant's own value is an override. Built in M7, with the stale-proposal case in M14. Raised with B15; there was no suggested default. |

### C. Places where the plan proposes deviating from the design

- **C1. Interim `@program/raw`** (M7), so NL methods can be tested five milestones before the Programmer exists. Approved.
- **C2. A simpler read model first** (M4), with §14.3's `atomic.Pointer` structural sharing deferred to M15 and behind an interface.
- **C3. Cassette keying** by prompt hash (strict, my preference) or by scenario name (more forgiving).
- **C4. Structured output instead of fenced-JSON extraction.** §7.4 step 1 extracts JSON if the model wraps it in prose. The Anthropic API can instead constrain the response to a JSON schema (structured output or a forced tool call), which should remove most parse failures. I suggest using that, while keeping the strict parser because the validator must never trust its input.

### Deliberately out of scope for the first release

The Librarian, Cartographer, Curator, Guide and Understudy agents (§11.2); `on_tick` hooks; the model-migration replay harness (§17.5), deferred until a model the world uses is about to be retired, though B9 keeps the door open by making past prompts rebuildable; automatic mechanization (§17.4); a custom client (§17.2); and persisted agent transcripts (§17.7). Any of these appearing in a milestone PR should be treated as scope creep and called out.

## 6. Risks

- **Specification gaps cause rework.** B1, B2 and B6 in particular shape large amounts of code. Settling them in writing before M5 is cheaper than refactoring after.
- **The validator is the security boundary.** A bug there is a world-corrupting bug. Mitigated by building it second, fuzzing it, and never letting any milestone bypass it (mechanical rules included).
- **Model output reliability.** Even with structured output, models will misread prose. The design already contains this by fizzling; the risk is mostly user experience, measured from M9 onward in the `executions` log.
- **Concurrency bugs in the engine.** Mitigated by the single writer, `-race` in CI, and deferring structural sharing until it is needed.
- **Cost and rate limits during development.** Live calls only by hand, a token cap on live tests, and cassettes everywhere else keep development spend close to zero.
- **Prompt caching may not engage.** Providers only cache prefixes above a minimum length, and the fixed preamble may start out shorter than that. Worth measuring at M9 rather than assuming the §15.3 savings.
- **Hook amplification** (§15.2) is the largest cost risk once NPCs exist. M12 tests inference counts directly.
- **Scope creep from the design's breadth.** The design describes far more than a first release needs; section 5's out-of-scope list is the guard against it.
- **Model churn.** Method bodies written against one model may behave differently under the next (§17.5). Pinning model versions in `nl-moo.toml` and recording them in every `executions` row keeps that visible.

## 7. Suggested next step

A1, A2, A3 and C1 are settled (public `fpl9000/nl-moo`, AGPLv3, binary `nl-moo`, Windows first and portable to Linux, the API key in an environment variable that `nl-moo.toml` names, `@program/raw` approved), M0 and M1 are merged, and every B item is now decided in the design, so M2 (effects documents, contracts and the validator) can start whenever you say. Still open, and none of them blocks M2: C2 (the read model, M4), C3 (cassette keying, M8) and C4 (structured output, M9).
