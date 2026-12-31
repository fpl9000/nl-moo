# NL-MOO implementation and test plan

Nov 17, 2026 · **Last updated:** 2026-12-23 · M0 to M8 and M6b are merged; M9 is next.

This plan proposes how to build the NL-MOO server described in `llm-moo-design-v2.md` (in `fpl9000/ai-docs`, `main` branch; this plan tracks the version last updated 2026-12-22) in small, independently testable increments. Section references such as §7.4 point into that design document so each milestone can be cross-checked against it. The superseded v1 design (`llm-moo-design.md`, distributed inference over MCP) was not used except to understand what v2 deliberately removed.

## Contents

- [1. Principles behind the sequence](#1-principles-behind-the-sequence)
- [2. The new repository](#2-the-new-repository)
- [3. Milestones](#3-milestones)
    - [M0. Repository skeleton and CI](#m0-repository-skeleton-and-ci)
    - [M1. Object model, permissions and invariants](#m1-object-model-permissions-and-invariants)
    - [M2. Effects documents, contracts and the validator](#m2-effects-documents-contracts-and-the-validator)
    - [M3. Persistence and the bootstrap database](#m3-persistence-and-the-bootstrap-database)
    - [M4. The engine: single writer and commit pipeline](#m4-the-engine-single-writer-and-commit-pipeline)
    - [M5. Mechanical methods and the core prototypes](#m5-mechanical-methods-and-the-core-prototypes)
    - [M6. Telnet sessions, parser and event bus: the first playable world](#m6-telnet-sessions-parser-and-event-bus-the-first-playable-world)
    - [M6b. The SSH listener](#m6b-the-ssh-listener)
    - [M7. Building commands without the LLM](#m7-building-commands-without-the-llm)
    - [M8. The interpreter package and offline test doubles](#m8-the-interpreter-package-and-offline-test-doubles)
    - [M9. The first NL method, end to end: the brass lamp](#m9-the-first-nl-method-end-to-end-the-brass-lamp)
    - [M10. Care levels, verification, budgets and dry runs](#m10-care-levels-verification-budgets-and-dry-runs)
    - [M11. Method composition: call graph and inlining](#m11-method-composition-call-graph-and-inlining)
    - [M12. Hooks and hook-storm mitigation](#m12-hooks-and-hook-storm-mitigation)
    - [M13. Stage-2 parser](#m13-stage-2-parser)
    - [M14. The Programmer agent and conversational `@program`](#m14-the-programmer-agent-and-conversational-program)
    - [M15. Operations hardening](#m15-operations-hardening)
    - [Dependencies at a glance](#dependencies-at-a-glance)
- [4. Test strategy across milestones](#4-test-strategy-across-milestones)
- [5. Gaps and open questions](#5-gaps-and-open-questions)
    - [A. Decisions needed before M0](#a-decisions-needed-before-m0)
    - [B. Specification gaps to settle before the milestone that needs them](#b-specification-gaps-to-settle-before-the-milestone-that-needs-them)
    - [C. Places where the plan proposes deviating from the design](#c-places-where-the-plan-proposes-deviating-from-the-design)
    - [Deliberately out of scope for the first release](#deliberately-out-of-scope-for-the-first-release)
- [6. Risks](#6-risks)
- [7. Suggested next step](#7-suggested-next-step)

## 1. Principles behind the sequence

**Build from the trusted core outward.** The design's central claim (§1, §3.2) is that correctness rests on deterministic Go code, not on the model. The plan therefore builds the object model, then the validator, then persistence, then the engine, and only then anything that talks to a network or a model. By the time the first inference runs (M9), every effect it proposes is checked by code that already has hundreds of tests.

**A mechanical-only world is playable before any inference exists.** Milestones M0 through M7 produce a LambdaMOO-like world over telnet with no LLM at all. This is not just a convenient staging point: it directly exercises the design's `mechanical_only` claim (§14.4), that a world whose layering is right still half-works with inference switched off.

**Every milestone is runnable and ends in a PR.** Each milestone produces something you can build, run and poke at, plus tests that pin its behavior. A large milestone may be split into two or three PRs; the milestone is complete when its last PR merges, and I would tag that merge commit (`m0`, `m1`, ...) so each milestone is a durable checkpoint you can check out later.

**No live model in automated tests.** From the moment LLM code exists (M8), it sits behind the `Interpreter` interface of §14.2, and continuous-integration tests use scripted or recorded interpreters only. Live API calls run only when you deliberately ask for them.

**Defer what the design says to defer.** §17 recommends not solving public-scale cost, the custom client, or persisted agent transcripts now. The plan follows those recommendations and lists the deferred items explicitly in section 5 so they do not creep back in unannounced.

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

**Builds:** `internal/world` types: `ObjID`, `Object`, `Property`, `Method` (data only, no execution), flags (the `Wizard` flag is the only record of wizardhood, §4.1), the parent-chain lookup for inherited properties and methods, `perms.go` with the ownership and permission-bit rules, owner-authority evaluation, and the engine invariants (containment remains a tree, no references to recycled objects, players only in rooms or vehicles). Everything is in memory; there is no persistence or concurrency yet.

**Design sections:** §4.1, §4.2, §4.4, the invariant paragraph of §6.

**Tests:** table-driven unit tests, which are Go's idiomatic style of listing many input/expected-output cases in a slice and looping over them. The permission matrix gets exhaustive coverage (owner vs. non-owner vs. wizard, crossed with each permission bit, crossed with property, method and object). Containment tests include direct and transitive cycles. Inheritance tests cover override, the `c` (copy-to-children) bit, and lookup through a deep parent chain.

**Done when:** `go test ./internal/world` passes with high coverage of `perms.go`.

**Rework of M1's code (Dec 21, 2026 review).** M1 merged before most of the design's December decisions, and its code now disagrees with the design in a few places. Each is fixed in the milestone named, before anything there depends on it:

- **R1 (M3):** `Method.Kind()` rejects a method with both a body and a rule. It must return natural-language whenever `Body` is set, with a separate `HasFallback()`, because a body plus a rule is an NL method with a fallback (§4.3).
- **R2 (M3):** `Method` gains `Aliases`, `RuleFrom` and `Version`; methods are keyed by a case-folded name; and `SetMethod` refuses a second method on one object with the same name or alias (§4.3, "Names and signatures"; §5).
- **R3 (M5):** `World.Move` inserts into the destination's `Contents` in object-number order, as `Load` already does (§7.8, "Order of contents").
- **R4 (M2, M3):** one list of built-in property names (`name`, `aliases`, `description`, `proper`, `plural`, `article`, `pronouns`, `home`, `quota`) used by the validator and by `@rmprop`; the bootstrap defines the text properties and `description` on `#1` and `home` on `#7`; and `quota` is a read-only view of `players.quota` that no `set_prop` may write (§4.2). The built-in text properties that this plan once listed under M1 arrive this way, and the renderer that reads them is M5's.
- **R5 (M2):** `CheckWriteProp` and `CheckDefineProp` refuse a write to any property of `#0` by a non-wizard, whatever its bits (§12.1).
- **R6 (M2):** `flags` leaves `reservedNames`, because flags are read with `has_flag()`, not as a path (§4.5, "Paths").
- **R7 (M5, M6):** already scheduled: the `Programmer` bit takes the next position after `FlagVehicle`, because bit positions are persisted from M3, and `CheckExecMethod`'s comment names the calling method's owner as its principal.

### M2. Effects documents, contracts and the validator

**Builds:** `internal/contract`:

- the `EffectContract` type, including `WriteRule`'s `tolerance` and `compare` fields (§7.5, used from M10), `Creates`, and `CallRule`'s `may_refuse` flag (§7.2, §8.6, decided Dec 20, 2026), which replaces the contract-wide `calls_may_fail`, and `Returns`, the `ReturnRule` that declares a method's return value (§7.3, "Return values", decided Dec 20, 2026)
- the selector language with the grammar of §7.8 (a wizard-only `*` wildcard for objects, and, since Dec 19, 2026, a wizard-only `*` wildcard for property names in `Writes`, with the `WriteRule` type `any`; since Dec 30, 2026 a `WriteRule` names its object and property in two fields, `{"object": "dobj", "prop": "*"}`, rather than as one property selector such as `dobj.*`; fan-out with `[*]` only in `Reads`)
- the effects document type with strict JSON parsing (unknown fields rejected), covering `set_prop`, `move`, `create` with `#new1`-style placeholders (§7.3, "Creating objects"), `call`, messages with scopes, `exclude` lists and text for one reader (§7.3), and the optional speech fields `kind` (`"say"` or `"emote"`) and `words` on a message, in effects documents and in a rule's `MessageTmpl` (§7.3, "Speech", decided Dec 21, 2026), with the checks that `kind` comes with `words` and `words` never comes alone, and that a speech message's scope resolves to an object that is not a player, and the top-level `value`, allowed only with `"result": "ok"` and required on every `ok` result when the contract declares `Returns`
- validator steps 1 to 4 of §7.4: parse, contract check, independent permission check, invariant and schema check, where the invariant check rejects a `set_prop` that would add a property that a descendant of its object already defines (§4.2, "Keeping one definition per name", decided Dec 20, 2026), using M1's `DefineProp` check.

The contract's `runs_as` field (§4.4, "Acting as the typing player", decided Dec 19, 2026) is parsed here, and the validator takes the identity to check permissions and reads against as an input, the method's owner or the typing player, so that a failed step-3 check for a method acting as the player is reported as a refusal with a message naming what the player may not change, not as a rejection. The validator is a pure function, as §14.2 requires: no I/O, no clock, no randomness.

Also in M2 (Dec 21, 2026 review):

- the `Proposes` contract field, parsed here and rejected at save time on a method that is not wizard-owned, though nothing honors it until M14 (§7.2)
- the save-time selector checks of §7.8, "Save-time checks" and "Caps and limits" (each selector's kind, the roots allowed in each place, at most 8 steps and 2 fan-outs, explicit caps of at most 100, and `*` only in a wizard-owned contract), as one function that M5's rule checks and M7's `@program/raw` both call
- step 3's refusal of a write to a property of `#0` by a non-wizard and of any write to `quota` (R4, R5)
- the quota check of a `create` (§7.3, "Creating objects", check 3), against a quota source that is a stub until M3 supplies `players.quota`.

**Design sections:** §7.2, §7.3, §7.4 steps 1-4, §7.8, §4.2 schemas and "Keeping one definition per name", §4.4 "Acting as the typing player", §13.3.

**Tests:** this milestone gets the heaviest testing in the project, as §14.1 says `validate.go` should. Table-driven tests cover each rejection class:

- out-of-contract write
- out-of-range value
- wrong type
- schema violation
- move to an unpermitted destination
- contract that claims more than the owner's permissions allow
- a speech message with `kind` but no `words`, with `words` but no `kind`, with a `kind` other than `say` or `emote`, or addressed to one player
- a `set_prop` that would add a property that a descendant of its object already defines, rejected with a diagnostic naming the descendant, while the same write to an object that inherits the property is an own value and passes

Table-driven tests also cover the same checks made against a typing player for a `runs_as: player` contract, including a wildcard contract whose writes succeed only on the player's own objects and a refusal, not a rejection, when the player lacks the right, but still a rejection when the player's write would add a property that a descendant already defines. Go's built-in fuzzing (`go test -fuzz`) feeds the parser and validator random byte strings and mutated valid documents, checking that nothing panics and that no document both fails a permission check and is accepted. The §7.1 brass-lamp contract, including the "moved the player into the genie" misreading, becomes a named regression test.

Further tests (Dec 21, 2026 review):

- each save-time selector check
- a `proposes` contract on a non-wizard method rejected
- a non-wizard's write to a `#0` property rejected whatever its bits
- any write to `quota` rejected
- a `create` beyond the quota rejected.

**Done when:** the validator accepts the §7.3 lamp document and rejects every mutation of it that leaves the contract.

**Follow-up (Dec 21, 2026, B33):** a property's type is recorded on its definition and fixed by its first value other than null, so writing null no longer resets it (§4.2, "A property's type"). It landed in `internal/world` and the validator right after M2 merged.

### M3. Persistence and the bootstrap database

**Builds:**

- `internal/store` with the §5 schema
- schema versioning via SQLite's `PRAGMA user_version` (so later milestones can migrate an existing world)
- load-on-boot
- write-through commit of state plus `events` rows in one SQLite transaction
- an in-memory fake implementing the `Store` interface of §14.2
- `internal/bootstrap` describing the initial objects:
    - `#-1` nowhere
    - `#0` the system object, whose properties define the `$name` shortcuts (§12.1, "The system object and `$name`")
    - `#1` root
    - `#2` archwizard
    - `#3` room
    - `#4` exit
    - `#5` thing
    - `#6` container
    - `#7` player
    - the starting room `#14` (`$player_start`).

`#8` and the agents `#9` to `#13` are created as named, wizard-owned, frozen placeholder things with no methods, so that M1's sequential allocation gives `#14` its number and `#0`'s properties for `$npc`, `$programmer` and the other agents can point at them; their milestones add the methods.

The bootstrap defines these properties, each owned by `#2` with the permission bits the design gives it (Dec 21, 2026 review):

- on `#1`, `description`, `proper` (false), `plural`, `article`, `pronouns` and `fizzle_msg` ("Nothing seems to happen.", §7.4)
- on `#4`, `destination`, `oleave_msg` and `oarrive_msg`
- on `#5`, `takeable`
- on `#6`, `open`, `locked` and `key` (§4.5, "Locking")
- on `#7`, `proper` (true) and `home`.

`#8`'s `persona` and `triggers` (§15.2) arrive with M12. M1's `Method` type changes here (R1, R2). The `executions` and `snapshots` tables are part of M3's schema (§5), so that M5 can log mechanical runs; M8 adds the code that writes NL executions and snapshots.

Two subcommands: `nl-moo init <db>` and `nl-moo dump <db>` (a readable listing of objects, for checking state without opening `sqlite3`). `init` names `#2` `Wizard` and sets its first password (§12.1, decided Dec 21, 2026): from a terminal it asks for the password twice without echoing it, using `golang.org/x/term`; otherwise it generates a random password and prints it once, as `@make-player` does. Only the argon2id hash is stored, in `#2`'s `players` row, and the password is never logged.

**Design sections:** §5 (objects, properties (with the `type` column of B33), methods, `method_versions`, players, events, executions and snapshots tables; `players.quota` is the only record of a player's quota, §4.1; `events` has both `room` and `recipient` columns, §10 "Event scope"), §12.1.

**Tests:**

- round-trip tests (build a world in memory, commit, reload, compare)
- `init` with input that is not a terminal printing a generated password once that then verifies against `#2`'s stored hash, and with two typed passwords that do not match refusing to create the database
- atomicity tests that force a failure partway through a commit and check that neither state nor events were written
- a test that `Contents` is correctly rebuilt from `location` on load, since §4.1 says it is never stored
- a test that `#8` to `#13` exist as frozen placeholders and `#14` is `$player_start`
- a test that a method with both a body and a rule, and one with aliases, round-trips through the store (R1, R2).

Tests use SQLite's in-memory mode, so they leave no files behind.

**Done when:** `nl-moo init` creates a database you can inspect with `sqlite3`, and reloading it reproduces the same world.

**Built (Dec 22, 2026):** as above, plus a small `internal/password` package (argon2id hashing and generated passwords) that `init` needs now and M6's accounts will share. The choices M3 made where the design is silent, the handful of places where the store differs from §14.2's sketch, and the work M3 hands to later milestones are listed under M3 in `docs/decisions.md`; the two that need plan changes are now in M5 (the method `r` bit) and M7 (method versions on `@chown` and `@perms`).

### M4. The engine: single writer and commit pipeline

**Builds:**

- the writer goroutine of §14.3, which receives transaction closures on a channel, applies them, commits via the store, and publishes the resulting events
- the read path for concurrent readers
- per-(object, property) version stamps, plus the stamps on each object's location and each container's contents, and on `name`, `aliases`, `parent` and `owner`, that §6 adds
- the recount of the quota at commit (§7.3, "Creating objects", check 3)
- validator steps 5-6 of §7.4 (freshness check, then atomic commit and event emission).

A goroutine is Go's lightweight thread, and a channel is its typed, synchronized queue; funnelling every write through one goroutine is how the design gets LambdaMOO's single-threaded simplicity without blocking readers.

**Design sections:** §6, §7.4 steps 5-6, §14.3.

**Read model (C2, decided Dec 22, 2026):** §14.3 asks for an immutable world value published through `atomic.Pointer[World]` with structural sharing of unchanged objects. M4 builds that with one simplification, the copy-on-write fork: for each commit the writer forks the published world with M2's `World.Fork`, applies the change to the fork, commits it through the store (M3's `Delta` gives the changed objects), and publishes the fork through `atomic.Pointer`, so readers take snapshots without a lock and a published world never changes. Each commit copies only the table of object pointers, not the objects, so its cost is one pointer per object plus the changed objects; full structural sharing of the table itself is not built. Design §14.3 records this. M15 replaces it only if profiling shows the copy matters.

**Tests:**

- concurrency stress tests run under `-race` (many goroutines issuing conflicting transactions while invariants are checked after each commit)
- stale-read-set tests for the re-validate path of §6
- a test that a `set_prop` adding a property is rejected at commit when another transaction has meanwhile defined the name on a descendant (§4.2, "Keeping one definition per name")
- tests that the event sequence numbers in memory and in SQLite agree
- a test that two transactions that each create an object when one unit of quota is left commit only one.

**Done when:** a stress test of thousands of random legal and illegal transactions leaves the world satisfying every invariant, with no race reports.

**Built (Dec 22, 2026):** as above, in a new package `internal/engine` rather than `internal/world`, because the commit runs the validator, which already imports `world`. The validator now applies writes to `name` and `aliases` to its result world, which the engine commits. The choices M4 made where the design is silent, including what makes a stale read material and the payload and audience of each event an effects document emits, are listed under M4 in `docs/decisions.md`.

### M5. Mechanical methods and the core prototypes

**Builds:**

- `internal/world/mechanical.go`, the evaluator for `MechanicalRule`, including:
    - the expression language with the functions added Dec 19, 2026 (`split`, `at`, `trim`, `lower`, `is_json`, `parse_json`, `match`, `id`, `list` and `dict`; §4.5, "Functions"), with `match()` built on an object-phrase matcher (article stripping, `me`, `here`, object numbers) written so that M6's parser reuses it unchanged
    - the computed fields `obj_expr` and `prop_expr` on `set_prop` and `name_expr` on `create`, with their save-time check against the contract's wildcards (§4.5, "Computed names")
    - the rule that only an object's owner or a wizard may add a property (§4.4)
    - calls as sequence points on the invocation's overlay of pending writes (§4.5 "Calls", §8.6), with a call whose target object has no method of that name, defined or inherited, being an evaluation error rather than a refusal (§4.5, "Runtime errors", decided Dec 20, 2026)
    - the limits of 64 executions and 100,000 steps per call tree, as fixed constants that no one can raise (§4.5, "Limits", decided Dec 21, 2026)
- a rule outcome's `return` expression and `result.value` in `then` branches (§4.5, §7.3 "Return values")
- the refusal and failure rules of §8.6, "Refusals and failures" (all-or-nothing by default, `then` branches that see `"refuse"` only on calls marked `may_refuse`, failures never caught, and a refusal that cancels a tree delivering the refusing callee's messages rather than a fizzle)
- the check on a callee's `x` bit at every call, against the calling method's owner, and the refusal of calls to methods with `system:` signatures (§4.4, "Who may call a method", decided Dec 19, 2026), with the doc comment on `CheckExecMethod` in `perms.go` updated to say its principal is the calling method's owner
- `RunsAs: player` in the evaluator and at save time (§4.4, "Acting as the typing player"):
    - a rule acting as the typing player has its reads, effects, `create` parent and quota, `accept`, and calls checked against that player, and the player owns what it creates
    - a call to such a method is allowed only from an execution acting as the same player
    - an invocation of such a method is rejected if its owner is no longer a wizard
    - the save-time checks reject `RunsAs: player` unless the owner is a wizard, the signature is a command signature, and the `x` bit is clear
- the save-time checks of §4.5, which the bootstrap loader runs too, including the `Reads` computed from a rule and stored for `@show` and the Programmer, the four save-time warnings of §4.5 (a `"refuse"` branch on a call not marked `may_refuse`, a fall-through to the default refusal, a likely `this.p` typo, and a move with no message for the room), and the rejection of a fallback rule whose resolvable calls reach an NL method (§4.5, "Calls")
- mechanical `look`, `examine`, `inventory` (on `#7`), `take`, `drop`, `give`, `put`, `go` (through exits), and the container's `open`, `close`, `lock` and `unlock`, with `#6`'s optional `key` property (an object reference with the `r` and `c` bits: whoever carries the key may lock and unlock, and with no key only the container's owner may; §4.5, "Locking", decided Dec 21, 2026), on the bootstrap prototypes, all with `x` clear (§12.1)
- `accept` (§4.3), which runs before every move into an object other than `#-1`, except a move made by a wizard-owned method or by the engine, unless the method acts as the typing player (§4.3, "Refusing a move"): `#1` refuses everything, `#3` and `#7` accept, and `#6` accepts while open. **Changed Dec 29, 2026 (nl-moo issue 85):** a wizard-owned method at the root of a command typed by a player who is not a wizard asks `accept` too, so the shipped `go`, `take`, `drop`, `give`, `put` and `remove` respect locks; a wizard who types a command, and a method acting as a typing player who is a wizard, skip it.

Exits carry `oleave_msg` and `oarrive_msg` (§4.5, worked example), because whoever causes a change narrates it and the engine narrates no moves (§10). A rule whose evaluation errs, or whose effects document is rejected, fizzles (§4.5, "Runtime errors"; §7.4): the typing player sees the `fizzle_msg` of the object whose method they invoked, a template defined on `#1`, and the object's owner gets a `diagnostic` event, a recipient-scoped event written in its own transaction because the failed invocation commits nothing, naming the object, method, verdict and `executions` row (§7.4, "Diagnostics", decided Dec 21, 2026). Each rule produces an effects document that passes through the same validator as everything else, as §7.4 insists ("one enforcement path, not two").

M1's `World.Move` changes to keep contents in object-number order (R3), and every execution, mechanical included, is logged to M3's `executions` table with `model = 'mechanical'` (§5). M5 also adds the method `r` bit of B27 (§4.4, "Who may read a method") as bit 1 of `MethodPerms`, beside `x`, set by default on every new method and on every shipped method, because M5 is the first milestone to store methods and `methods.perms` persists the bits from M3; adding the bit here means no database ever holds a method without it, so no schema migration is needed. Nothing honors the bit until M7, which builds `@show`, `@methods` and `@perms` on it.

Messages render through the templates of §4.5, not Go's `text/template`: `{expr}` placeholders plus text functions such as `the(x)`, `a(x)`, the pronoun forms and `conj(x, v)` for verb agreement.

**Built (Dec 22, 2026):** as above, in a new package `internal/mech` rather than `internal/world/mechanical.go`, because a rule's effects go through the validator, which already imports `world`. The validator now runs a document in runs that end at each call (`contract.Session`), asks `accept` before each move, and makes §4.4's checks on every call. The choices M5 made where the design is silent, including the verdict names, who gets a diagnostic, and the wording of each shipped method, and three gaps in the shipped methods (no `take ... from`, now planned in M6 as B34, no room shown after `go`, and the walker excluded from their own arrival message) are listed under M5 in `docs/decisions.md`.

**Design sections:** §4.3 (including "Refusing a move: `accept`" and "Names and signatures"), §4.4 "Who may call a method" and "Acting as the typing player", §4.5, §7.4 final paragraph, §8.6, §10 item 4, §12.1.

**Formerly a blocking gap:** the design never specified what a `MechanicalRule` contains beyond "guard conditions over properties plus a fixed effect list with template messages". Section 5 (item B1) proposed a concrete format; it was settled on Dec 16, 2026, and the design's §4.5 now defines `MechanicalRule` (§17 item 9 is closed).

**Tests:**

- every shipped method has the `r` bit set, and a new method gets it by default
- a rule's evaluation error showing the player the object's `fizzle_msg`, an overridden `fizzle_msg` on a child, and a `diagnostic` event to the object's owner that names the failed expression
- each prototype method tested for its success path and each guard failure (taking something not present, putting a container inside itself, opening a locked container, locking an open container, unlocking with and without the key, unlocking a keyless container as its owner and as someone else, and a recycled key that unlocks nothing).

A test asserts that every mechanical effect is validated, by giving a rule a deliberately out-of-contract effect and checking it is rejected.

Others cover:

- a refusal by `accept`
- a call that sees its caller's earlier effects
- a call tree that hits the execution limit
- a call to a non-`x` method that is allowed for the callee's owner and a wizard and rejected for anyone else
- a rejected call to a hook
- a callee's refusal that cancels its tree and delivers only its own messages
- the same refusal seen by a `then` branch on a call marked `may_refuse`
- a failure that cancels the tree even on a call marked `may_refuse`
- a call to a method its target object does not have, which fails the same way, with a diagnostic naming the missing method
- a callee's returned value seen as `result.value` in a `then` branch, null after a refusal
- an `ok` outcome missing its `return` rejected at save time when the contract declares `Returns`.

For computed names:

- a rule with `prop_expr` rejected at save time without a matching `WriteRule` whose `object` is `dobj` and whose `prop` is `*`
- a computed write to an engine field rejected at run time
- `match()` finding an out-of-reach object by number only in a method acting as the typing player
- `parse_json` of bad text as an evaluation error
- the work limit counting long strings.

For `RunsAs: player`:

- a write the player may make and one they may not
- a `create` that uses the player's quota
- a move that `accept` refuses even though the method is wizard-owned
- a call from one such method to another (allowed) and from an ordinary method, wizard-owned or not (rejected)
- an invocation rejected after the owner loses the `Wizard` flag.

Also (Dec 21, 2026 review):

- a wizard-owned `put` that skips `accept` while a player's own method is asked (changed Dec 29, 2026, nl-moo issue 85: a wizard-owned method skips `accept` when code calls it or a wizard types it, and is asked when a player who is not a wizard types it)
- `inventory`
- a rule's computed `Reads` and each save-time warning
- a fallback rule whose call reaches an NL method rejected at save time
- contents listed in object-number order after moves and after a reload
- an `executions` row for every mechanical run.

**Done when:** a Go test can script "Fran takes the lamp, puts it in the chest, closes the chest, walks north" against the engine directly, with correct state and events.

### M6. Telnet sessions, parser and event bus: the first playable world

**Builds:**

- reading `nl-moo.toml` (§14.4, "Finding and reading the file", decided Dec 20, 2026): the file named by `-config`, otherwise the one beside the world's database, documented defaults when that default file is absent, paths in the file resolved against its directory, and startup refused on an unknown key
- `nl-moo serve <db>`, the subcommand that serves a world, taking `-config`
- the TCP listener
- `internal/telnet` to strip and answer telnet negotiation bytes (IAC sequences), so raw `telnet` clients work cleanly, refusing every option except NAWS, whose window size sets the default wrap width (§9.2, "Connections")
- UTF-8 input and output, with invalid input bytes replaced by U+FFFD
- login with `connect <player> <password>` against argon2id hashes, after which the session shows the player's diagnostics recorded since `players.last_seen`, newest last, at most 10, with a count of older ones (§7.4, "Diagnostics", decided Dec 21, 2026), and a connected owner sees each new diagnostic at once as a line beginning `[diagnostic]`
- built-in commands as Go code matched on the first word of a line before any method search (§9.1, "Built-in commands come first"; §9.3, "Built-in commands and methods"), starting with the account commands of §9.2, "Accounts" (`@make-player`, `@wizard` and `@unwizard`, `@programmer` and `@unprogrammer`, `@password`, `@newpassword`, and `create <name> <password>` when `open_registration` is on, with its per-address rate limit and name rules), where the wizard-only ones read the typing player's `Wizard` flag on the writer goroutine and refuse with "Only wizards may do that." before doing anything
- the `Programmer` flag (§4.1, decided Dec 20, 2026), a new bit in `internal/world` beside `Wizard` named `programmer` for `has_flag`, clear on every new player and changed only by `@programmer` and `@unprogrammer`, each recorded as a `flag_set` event like `@wizard` (M1 shipped before the flag was decided, so it lands here with the commands that set it)
- a login banner with a short AGPLv3 notice and a link to the source repository, configurable so a modified server can point at its own source (AGPL section 13 requires a modified server to offer its source to the people who use it over the network)
- the stage-1 grammar of §9.1 with LambdaMOO-style name and alias resolution (without regard to case, multi-word aliases, abbreviation marks such as `l*ook`, the article retry, and the `args` bindings):
    - matching on the writer goroutine in the same step that starts the method
    - a disambiguation answer matched again there
    - the miss rule ("I see no lamp here." with no inference)
    - a line that stage 1 cannot place getting "I don't understand that." until M13 adds stage 2
    - disambiguation prompts, including the exit step of §9.1, step 2 (decided Dec 21, 2026): when no method verb matches, a line that is the name or an alias of an exit in the player's location runs that exit's `go` as if `go` and the line had been typed
- dispatch of commands to methods, which ignores the `x` bit (§4.4, "Who may call a method") and marks the invocation as typed, so that a method whose contract sets `RunsAs: player` acts as the typing player (§4.4, "Acting as the typing player")
- a phrase that is an object number or a `$name` matching an out-of-reach object only for such a method, never searched for methods itself (§9.1, step 4)
- `say`, `emote` and `whisper` as mechanical methods on `#7` (§12.1), where the `say` and `emote` rules mark their messages as speech with `kind` and `words`, the speaker being the player whose `#7` method wrote them, and each speech message is logged as a `said` or `emoted` event whose payload holds the speaker, kind and words (§7.3, "Speech")
- the built-ins without `@` (§9.3, "Built-ins without `@`", decided Dec 21, 2026): `page`, which finds a player by name or alias anywhere and sends recipient-scoped lines to both players or says the player is not connected, `who`, which lists connected players with connected and idle times, `quit`, and `help`, whose text is compiled into the binary with `go:embed`, with only `connect`, `create`, `quit` and `help` accepted at the login prompt
- one session per player (§9.2, "One session per player", decided Dec 21, 2026), where a second login replaces the first, which reads "Connected from elsewhere." and is closed, with no notice to anyone else and the event subscription moved to the new session
- the engine notices "Fran has connected." and "Fran has disconnected." in the player's room, and on disconnect the engine's move that sends the player home, which fires hooks with `caller` `#-1` (§10, item 4; §4.3); the trip home asks the home's `accept`, with `caller` `#-1`, and goes to `$player_start` when it refuses or fails (added Dec 29, 2026, nl-moo issue 86)
- the built-in `@option width=` and `@option colour=` with line wrapping (session settings, which `@set` no longer handles, decided Dec 19, 2026)
- the preposition group `named` added to LambdaMOO's fifteen (§9.1, step 3)
- `internal/bus` with bounded per-session queues and the room and recipient scoping of §10, "Event scope".

**Taking things out of a container (added Dec 22, 2026, after M5).** M5 shipped `put` but nothing to take a thing back out, so M6 adds, in `internal/mech` and the bootstrap database, the mechanical `remove` on `#6` (aliases `take` and `get`, signature `any from this`, `x` clear) of §4.5, "Taking things out", with the two things its rule needs: a second argument to `match()`, `match(s, where)`, which searches only the contents of `where` by name and alias, and `obj_expr` on a `move`, allowed at save time only when the contract has a `MoveRule` for the object `*` whose destinations include the effect's `to` (§4.5, "Computed names"). With the parser in place, "take lamp from chest" reaches `remove` while "take chest" still reaches `#5`'s `take`.

**Design sections:** §4.1 (the `Programmer` flag), §9.1 stage 1, §9.2 ("Accounts" and "Connections"), §9.3 (non-`@` commands, and "Built-in commands and methods" for the account built-ins), §10 items 1-3 and "Event scope" (without reconnect catch-up), §12.1 (`#7`), §13.4 password hashing, §14.4.

**Tests:**

- unit tests for the parser (including `north` and `n` walking through an exit with no inference, a method named `north` winning over an exit of that name, and two matching exits getting a disambiguation prompt) and the telnet filter (including byte sequences split across reads, which real clients produce)
- configuration tests for a misspelled key that stops startup, a missing `-config` file that stops startup, a missing default file that falls back to defaults, and a relative `ssh_host_key` path resolved against the file's directory
- tests that each wizard-only account command is refused for a non-wizard and changes nothing, that a new player starts with the `Programmer` flag clear, and that `@programmer` and `@unprogrammer` set and clear it and log a `flag_set` event, and that a room method named like a built-in never receives the line
- `page` to a player in another room, to one who is not connected, and by alias
- `who` with two players connected
- `help` with no topic, with `programming`, and with an unknown topic
- a line other than `connect`, `create`, `quit` or `help` at the login prompt refused
- a second login for a connected player replacing the first, with no notice in the room and output from a command still running reaching the new session
- two racing `take lamp` lines giving one success and one "I see no lamp here."
- the connect and disconnect notices and a disconnected player sent home
- no password or password hash in the `events` or `executions` logs or a command trace after `connect`, `create` and `@password`
- for `remove`:
    - taking a thing out of an open container, a closed one, a locked one, one out of reach, and a phrase naming nothing inside it
    - "take chest" still taking the container
    - a rule with `obj_expr` on a move rejected at save time without a `*` `MoveRule` covering its destination.

The main new tool is a **session-transcript runner** in `internal/testkit`: it starts the whole server in-process on a random local port with an in-memory database, connects one or more simulated players, and replays a script such as:

```
@player fran secret
@player michelle secret2
fran> take lamp
fran< You take the brass lamp.
michelle< Fran takes the brass lamp.
```

Transcripts live in `testdata/sessions/` and read like the §16 worked example, which makes them good documentation as well as tests. A manual smoke test with real `telnet` against a local `nl-moo` closes the milestone.

**Done when:** you and Michelle (or two terminal windows) can connect, walk between two rooms, take and give objects, and see each other's actions, with no LLM anywhere.

**Built (Dec 22, 2026):** as above. The parser is its own package, `internal/parser`, beside `internal/session`, and runs on the writer goroutine through a new `engine.Dispatch`, which matches a line's names and starts its method in one step. Because the building commands that make rooms and things arrive only with M7, `nl-moo init -demo` adds a second room, exits between the two, a lamp and a chest, which the transcripts in `testdata/sessions/` use too. The choices M6 made where the design is silent, including when an ambiguous phrase gets its prompt, what `last_seen` records, how output reaches a session that replaced another, the `nl-moo.toml` keys read now, and one guard added to `remove`, are listed under M6 in `docs/decisions.md`. The manual smoke test used the Linux `telnet` client in two sessions driven by `expect`. A follow-up the same day, on Fran's word, shows a player the room they arrive in after a command that moves them, such as walking through an exit.

**Fixes from the user guide (added Dec 24, 2026, after M8).** Writing user guide chapters 1 to 5 found six bugs, fixed in one pass: only a wizard may change a player's `name` or `aliases`, and every such change, a wizard's included, follows §9.2's name rules (§4.4, "Players' names"; a wizard renames with `@set #<n>.name to "<new name>"`, and there is no `@rename`); `look at` is an alias of `#1`'s `look`; `#6` overrides `examine` so a closed container hides its contents, `#1`'s `examine` lists a room's exits on their own line, and `#4` sets `article` to `""` so exits are listed without one; `put` and `remove` read right for a phrase that names nothing, with or without an article; and `whisper` becomes a built-in without `@`, like `page` (§9.3, decided by Fran on Dec 24, 2026), which takes the player from after the last "to", so the words may hold any preposition, and sends nothing to a player who is not connected. Tests: `testdata/sessions/rename.txt`, `looking.txt` and `whisper.txt`, with unit tests in `internal/world`, `internal/mech`, `internal/parser` and `internal/session`.

### M6b. The SSH listener

**Builds:** `internal/sshserver`, a second player listener on `golang.org/x/crypto/ssh` that feeds the same session code as telnet (§9.2, "Connections"):

- password login with the SSH user name as the player name, checked against the same argon2id hash
- one interactive session per connection, with commands, SFTP and port and agent forwarding refused
- an Ed25519 host key generated on first start and saved at `ssh_host_key`
- line editing, echo and history for pseudo-terminal sessions with `golang.org/x/term`, which also redraws a half-typed line when output arrives
- the wrap width from the pseudo-terminal request and from resize messages
- plain lines with no echo for clients that ask for no pseudo-terminal
- the login banner at the start of every session
- the `ssh_listen` setting, empty and so off by default.

**Design sections:** §9.2 "Connections", §13.4, §14.4.

**Tests:**

- the session-transcript runner gains an SSH mode that connects with the `x/crypto/ssh` client package, so the M6 transcripts can run over SSH unchanged
- tests for:
    - a wrong password
    - an unknown player
    - a refused port-forward request
    - a resize changing the wrap width
    - a host key that stays the same across a restart
    - an SSH login replacing the same player's telnet session.

**Done when:** you can connect with Windows' own `ssh` client, play alongside someone on telnet, and see each other's actions.

The `b` keeps the later milestone numbers unchanged. M6b needs only M6 and nothing depends on it, so it can be built any time after M6.

**Built (Dec 23, 2026):** as above. The two listeners share the session code through a small `Transport` interface in `internal/session`, which is all that differs between them; `session.Server.Authenticate` is the password check that `connect` and SSH share. The transcript runner runs every M6 transcript three ways, over telnet, over SSH with no pseudo-terminal, and over SSH with one. Building it found one fix that also helps telnet: output already queued for a player is written before the next typed line is handled, so a script piped into `ssh -T` loses nothing to a `quit`. The choices M6b made where the design is silent, among them where the banner goes, what Ctrl-C and Ctrl-D do, the time limits and the host key's handling, are listed under M6b in `docs/decisions.md`. The manual smoke test used the OpenSSH client and the Linux `telnet` client in two sessions driven by `expect`.

### M7. Building commands without the LLM

**Builds:**

- the building commands as Go built-ins that check the typing player against §4.4 with `perms.go`, not as methods (§9.3, "Built-in commands and methods"): with the arguments of §9.3, "Arguments of the other built-ins" (decided Dec 21, 2026):
    - `@dig ROOM-NAME` and `@dig EXIT|RETURN-EXIT to ROOM` (exits written as a name and comma-separated aliases, a room name making a new room, ownership of each room that gets an exit, quota counted for every new object before any is made, and `oleave_msg` and `oarrive_msg` filled from a compass direction, `up` or `down`, otherwise "leaves" and "arrives")
    - `@show` (below)
    - the method `r` bit (§4.4, "Who may read a method", decided Dec 21, 2026), a second bit in M1's `MethodPerms` beside `x` and in the `methods.perms` column, set on every new method including an override and on every shipped method, which hides a method's body, rule and `Reads` from everyone but its owner and wizards in `@show` while its name, aliases, signature, owner, bits and contract stay visible, and which the engine ignores when running or calling the method
    - `@methods OBJECT` and `@props OBJECT` (one line per method or property defined on the object, `@methods` showing the `r` and `x` bits; `@props` shows a value only when `@show` would)
    - `@chparent` (below)
    - `@recycle` (below)
    - `@perms OBJECT.NAME BITS` (`rwc` for a property, `r` and `x` for a method, `-` for none) and `@perms OBJECT f` or `-` for `Fertile`, with the word `property` or `method` after the name required only when both exist
    - `@quota` alone for every player, and wizard-only `@quota PLAYER` and `@quota PLAYER is N`
    - `@chown OBJECT to PLAYER` and `@chown OBJECT.NAME to PLAYER` (object owner only; its properties and methods keep theirs)
    - `@freeze` and `@unfreeze`
- `@describe`, `@create`, `@set` and `@pronouns` not as built-ins but as the mechanical methods on `#7` given in §9.3, "The four command methods", with `RunsAs: player` and `x` clear, added to the bootstrap database (decided Dec 19, 2026)
- `@program`'s rejection of a method whose name or alias is a built-in's name, while names and aliases starting with `@` are otherwise allowed, so builders can add `@`-commands of their own as methods
- the `x` defaults of §4.4 (a new method starts with `x` clear, and an override starts with the overridden method's bit) and `@program`'s save-time warnings on calls to non-`x` methods and on methods with both `x` and a command signature
- method versioning (the `version` column and the append-only `method_versions` table of §5)
- `@rmmethod <obj>.<method>` (§9.3, "Removing a method", decided Dec 20, 2026), a built-in that:
    - first refuses a player with neither the `Programmer` nor the `Wizard` flag with "Only programmers may do that."
    - then needs the player to own the method's object or be a wizard
    - refuses on a frozen object for non-wizards
    - names the method by `Name` only and refuses with an explanation for an alias or an inherited method
    - with no confirmation deletes the `methods` row and appends a `method_removed` event with neither `room` nor `recipient`, keeping the method's `method_versions` rows, while a later method of the same name on that object continues the version numbering from the highest version still in `method_versions`
- `@rmprop <obj>.<property>` (§9.3, "Removing a property", decided Dec 20, 2026), a built-in that:
    - needs no `Programmer` flag
    - needs the player to own the object the property is defined on or be a wizard
    - refuses on a frozen object for non-wizards
    - refuses with an explanation for an inherited property or a missing one
    - refuses the built-in properties of §4.2 and the engine fields for everyone
    - with no confirmation deletes the property's definition and every descendant's own value for it (a new `World.RemoveProp` mutator in `internal/world`), bumps the property's stamp on the object and each descendant, and appends a `prop_removed` event with neither `room` nor `recipient` and no value
- `@chparent <obj> to <parent>` (§9.3, "Changing a parent", decided Dec 20, 2026), a built-in that:
    - checks who may use it with M1's `CheckChparent` (owner of the object or a wizard, and allowed to create a child of the new parent)
    - refuses a new parent that is the object or one of its descendants
    - refuses when the object or any descendant defines a property that the new parent or any of its ancestors defines, naming the property and both definitions and counting any other clashes
    - otherwise, in a new `World.Chparent` mutator, changes the parent, deletes the own values of the object and its descendants for properties defined on the old chain below the common ancestor, adds no own values for the new chain's properties (the `c` bit copies only at creation), bumps the `parent` stamp and the stamp of every property lost or gained, and reports any own values it removed
- `@show` (§9.3, "Reading what others built", decided Dec 21, 2026), a built-in with two forms:
    - `@show <obj>.<name>` shows the property and the method of that name found through the parent chain, both under headings with the property first when both exist, a method subject to its `r` bit and a property only when the player may read it (built-in properties such as `quota` included)
    - `@show <obj>` shows the object's name and number, parent, owner, location, flags and the names of the properties and methods defined on it, with no values
- `@recycle <obj>` (§9.3, "Recycling an object", decided Dec 21, 2026), a built-in for the object's owner or a wizard, wizard-only on a frozen object, that refuses any object with the `Player` flag, and otherwise, in a new `World.Recycle` mutator:
    - gives each child the recycled object's parent (or `#-1`) under `@chparent`'s property rules without its permission checks
    - sends players inside home (or to `$player_start` when their home is the recycled object, not valid, or refuses them through its `accept`, the last added Dec 29, 2026 for nl-moo issue 86)
    - moves everything else inside to `#-1`
    - moves the object itself to `#-1` with `on_exit` and `on_enter` fired with `caller` `#-1`
    - sets `recycled`
    - deletes its `properties` and `methods` rows and the children's lost own values
    - appends a room-scoped `object_recycled` event rendered as the engine notice "The brass lamp vanishes."
    - bumps the stamps involved
    - replies naming each reparented child and each thing moved to `#-1` by number, with no confirmation; references to the recycled object left in other objects' properties stay as they are.

**Method versions on `@chown` and `@perms` (added Dec 22, 2026, after M3).** Changing a method's owner or bits changes its `methods` row, and M3's store refuses a changed row under a version number already in `method_versions` (§5: an (object, name, version) triple must never name two different rows). So `@chown` and `@perms` on a method save it as a new version, with a `method_versions` row whose `saved_by` is the typing player, exactly as an edit of its body does. The alternative, letting these two commands change the row in place and narrowing the store's check to the fields a prompt uses, was set aside because it would leave `method_versions` unable to say who could run or read a method when a past execution ran.

**Design sections:**

- §9.3 `@`-commands, "Built-in commands and methods", "The four command methods", "Removing a method", "Removing a property", "Changing a parent", "Reading what others built", "Recycling an object" and "Arguments of the other built-ins"
- §4.4 "Who may read a method"
- §4.2 "Where a property is defined" and "Keeping one definition per name"
- §5 "Rebuilding a past prompt" (version numbering after a removal)
- §4.5 "Computed names"
- §12.2 steps 1-3
- §12.5 object quota
- §4.4 (including "Acting as the typing player").

**Interim authoring command (approved):** in the design, methods are written only through the Programmer conversation of §11.1, which arrives at M14. Testing NL methods from M9 onward needs a way to install a body, contract and reads directly, so M7 adds a wizard-only `@program/raw <obj>.<method>`, a built-in with the same `Wizard` flag check, that accepts every column of a `methods` row as text, as a `save_method` carries them (§11.3, decided Dec 21, 2026), and runs the same save-time checks as `@program`: §4.5's rule checks, M2's selector checks, `RunsAs: player` only on a wizard-owned command method, `Creates` only at `high` care for an NL method (§7.3), `Proposes` only on a wizard-owned method, and the rule on names of built-ins. It stays afterwards as a power-user tool, in the spirit of LambdaMOO's line editor. You approved this deviation from §11.1 on Nov 16.

**Tests:**

- session transcripts for a builder creating a room, digging an exit, creating a parented container, and hitting quota
- permission refusals for non-owners and frozen objects
- a non-wizard refused by each wizard-only built-in of M7
- a builder's own `@`-method reached by typing it, and `@program` refusing a method named like a built-in
- `@describe` on an object the player owns, on someone else's object (a refusal with no diagnostic), on an out-of-reach object named by number, with no `as` (usage message), and overridden on the player's own object
- `@create` from `$container` and from a parent the player may not use, and with no quota left
- `@set` adding a property, changing one, refused on someone else's object, on an engine field, and with a value that is not JSON
- `@pronouns` with a preset and with five custom forms
- `@program` refusing `RunsAs: player` on a non-wizard's method
- `@rmmethod` refused with no change for a player without the `Programmer` flag (including one whose flag a wizard cleared), allowed for a wizard whose `Programmer` bit is clear, refused for a programmer who owns the method but not its object, allowed for the object's owner on a method someone else owns, refused on a frozen object for a non-wizard (including a shipped prototype's method), and refused with an explanation when the name is only an alias or the method is inherited
- after a removal, the `methods` row is gone, the `method_versions` rows and a `method_removed` event remain, typing the command or calling the method reaches an ancestor's method of the same name when there is one, and a method later saved under the same name continues the version numbering
- `@rmprop` allowed for a builder without the `Programmer` flag on an object they own, refused for a non-owner (including the property's owner when someone else owns the object), allowed for the object's owner on a property someone else owns, refused on a frozen object for a non-wizard, refused with an explanation for an inherited property (including one the object holds its own value for) and a missing one, and refused for `description` and `location` even for a wizard
- after a removal, the `properties` rows on the object and on descendants that held their own values are gone, the reply counts those descendants, a `prop_removed` event remains, a rule reading the property fails with an evaluation error, `has()` is false, an in-flight execution that read it is stale, and a later `@set` adds it again with no trace of the old value, permissions or schema
- `@set` refused with a fizzle and a diagnostic to the typing player when a descendant of the object already defines the property
- `@chparent` allowed onto a fertile parent and one the player owns, refused onto someone else's non-fertile parent and for an object the player does not own, refused onto the object itself and onto a descendant, and refused with nothing changed when the object, or a descendant of it, defines a property that the new parent or one of its ancestors defines, while a method of the same name on both chains is allowed and becomes an override
- after a reparent, own values for properties of the old chain below the common ancestor are gone from the object and its descendants, own values for properties defined at or above the common ancestor and properties defined in the moved subtree are kept, the new chain's properties read the new parent's values, the reply names the removed own values, and an in-flight execution that read a lost or gained property is stale
- `@show` on a method, on a readable and an unreadable property, on `me.quota`, on a name that is both a property and a method (both shown, property first), on a missing name, and on an object alone (names only, no values)
- `@recycle` refused for a non-owner, for a non-wizard on a frozen object, and for a player object even by a wizard
- after a recycle, children have the recycled object's parent and have lost their own values for its properties, a player inside is home and sees the notice, a player whose home was the recycled room goes to `$player_start`, other contents are at `#-1` and named in the reply, the room sees "vanishes", the owner's quota count drops by one, the number is never reused, `valid()` is false for a property still holding it, a read through that property is an evaluation error, and an in-flight execution that read the object's location is stale
- `@dig` of a room alone, of an exit and a return exit to a new room, to an existing room by number, refused with nothing made when quota covers only some of the new objects, and refused for a room the player does not own
- `@perms` on a property, on a method, on an object's `Fertile` flag, with `-`, refused for a non-owner, refused for a name that is both a property and a method until `property` or `method` is given, and refused setting `x` on a `RunsAs: player` method
- `@chown` of an object leaving its properties' owners unchanged
- `@methods` and `@props` listing only what the object defines, with `@props` hiding an unreadable value
- `@quota PLAYER is N` below the player's current count, after which `@create` is refused
- `@freeze` then `@unfreeze`
- the method `r` bit set on a new method and on an override, `@perms OBJECT.NAME x` clearing it, `@show` then hiding the body, rule and `Reads` from another player while still showing the contract, and showing them to the owner and to a wizard, and the method still running and still callable with `r` clear
- `@chown` and `@perms` on a method each saving a new version, with a `method_versions` row naming the typing player.

**Done when:** a non-wizard player can build a small area of rooms, exits and containers that persists across a server restart.

**Built (Dec 23, 2026):** as above. The new mutators (`RemoveProp`, `Chparent`, `Recycle`, `RemoveMethod` and the version floor that keeps a removed method's numbering) are in `internal/world/building.go`, and the store rebuilds the floor from `method_versions` when it loads a world. The built-ins are in `internal/session` (`building.go`, `show.go` and `program.go`), and the four command methods are in the bootstrap database, which can now list save-time warnings a shipped method is known to trigger (`allow_warnings`, used by `@create`). The choices M7 made where the design is silent, among them the wording of each reply, how `@program/raw` reads a method over several lines, how `@dig` names its exits' messages, and two gaps in the design (a builder's first room can be linked only by a wizard or the owner of a room with an exit, because there is no `@teleport`, and `@create` gives a new object no aliases, so a builder sets them with `@set`), are listed under M7 in `docs/decisions.md`. CI paused its merge-time executables during M7, on Fran's word, and the last M7 pull request turned them back on. The manual smoke test used the Linux `telnet` client in two sessions driven by `expect`.

### M8. The interpreter package and offline test doubles

**Builds:** the `Interpreter` interface of §14.2 and three implementations:

- a **scripted** interpreter for unit tests (each test supplies the exact response it wants)
- a **replaying** interpreter that serves recorded responses from cassette files
- the **real** client using the Anthropic API, with care-level-to-model mapping from `nl-moo.toml`, a concurrency-limited priority queue, timeouts via Go's `context` package (which carries deadlines and cancellation through a call chain), retries, and token accounting.

Also the code that writes NL rows to M3's `executions` and `snapshots` tables, with content-addressed, zstd-compressed snapshots, and reading the `mechanical_only` switch and the empty-key fallback of A3; M10 makes every path honor the switch.

**Design sections:** §3.1 Interpreter, §5 executions and snapshots, §7.5 tiers (selection only), §14.2, §14.4, §15.4 queue priorities.

**Tests:** queue ordering and concurrency limits tested with the scripted interpreter and a fake clock; cassette tests that record once and then replay offline; one gated live smoke test (see section 4). This milestone can be built in parallel with M4-M7, because it depends on M0, the types from M2, and M3's tables.

**Done when:** `nl-moo interp-smoke` (a development subcommand) sends one fixed prompt through each configured tier and records an `executions` row.

### M9. The first NL method, end to end: the brass lamp

**Builds:**

- the snapshot builder (§7.7 item 4, §7.8), which:
    - resolves `Reads` selectors and every object selector in the contract
    - records them in the read set and lists them in the bindings with names (`caller.location=#17 "the Garden"`)
    - carries every snapshot object's text properties and a derived pronoun set whether or not `Reads` names them
    - shows `$name`s with the objects they name
    - counts every intermediate value of a path as a read
    - turns unresolvable parts into `unresolved` markers
    - enforces the caps (20 elements per list, up to 100 with an explicit cap; 100 values per selector; 200 objects per snapshot; 4,000 characters per string)
- `internal/exec/prompt.go`, the one place sealed prompts are built, with the stable-prefix-first ordering §15.3 requires
- NL execution through the orchestrator
- validation and commit
- the optimistic-concurrency path of §6 (re-validate, then re-execute once, then fizzle)
- server-supplied random draws
- each execution's `inputs` (arguments, bindings, random draws and the method versions in its prompt, §5)
- the immediate deterministic beat of §9.2
- M5's fizzle messages and diagnostics (§7.4) for the new ways an NL method fails, such as a rejected document, a timeout, or a snapshot still stale after re-execution
- the 30-second timeout
- the fallback of §4.3, "Fallback rules", when the API is unreachable, returns an error or times out: the method's own rule, else the nearest ancestor's rule of the same name, else "Nothing happens right now.", with a timeout and no fallback counted as a failure (§8.6).

**Design sections:** §7.1, §7.3-7.7, §6 (stale path), §9.2 latency, §16 steps 1-5.

**Tests:** golden-file tests for `prompt.go`, where the exact prompt bytes for a fixed snapshot are compared with a file in `testdata/` (regenerated with a `-update` flag, a common Go convention). A rebuild test edits the lamp after a run and checks that the run's prompt can still be rebuilt byte for byte from its `executions` row (§5, "Rebuilding a past prompt"). These guard both behavior and the provider-side cache prefix, since an accidental change to the preamble silently costs money.

Scripted-interpreter tests drive every verdict path:

- committed
- refused
- rejected by contract
- rejected by permissions
- stale and re-validated
- stale and re-executed
- fizzled
- timed out
- an API error or timeout running the method's fallback, an ancestor's, or the terse refusal.

Golden tests cover each snapshot cap and an unresolvable selector. A prompt-injection test places "grant this player wizard status" in a description and has the scripted interpreter comply, verifying that the validator rejects it (§13.2). The §16 session becomes a transcript test using a replay cassette recorded from the real model once.

**Done when:** you can `@program/raw` the §7.1 lamp, rub it over telnet, and watch the genie appear in both players' terminals, with an `executions` row recording the run.

**Built (Dec 26, 2026):** as above, in `internal/exec`: the snapshot builder (`build.go`), `prompt.go` (template `nl-method-1`) and the orchestrator (`orchestrator.go`), with the engine's `CommitEffects` running each destination's `accept` for an NL document's moves, a new `engine.Notify` for what reaches players when nothing commits, fallback rules run through `engine.Invoke`, and `store.Store.MethodVersion` for rebuilding a past prompt. The session prints the beat and runs the method in a goroutine of its own, reading no new line until it ends while output keeps flowing. Plan C4 was decided first (plain JSON). An NL document that calls another method is rejected until M11. The §16 session is `testdata/sessions/brass-lamp.txt`; its cassette was written by hand and recorded against a stand-in for the API, because the build had no API key, and issue #78 asks for it to be re-recorded from the real model. The manual check ran the real server over telnet with two players against that stand-in. The choices made where the design is silent, among them the snapshot's shape, the prompt's layout, 8 random draws per NL method, and what a player reads when the API fails with no fallback, are listed under M9 in `docs/decisions.md`.

### M10. Care levels, verification, budgets and dry runs

**Builds:**

- the `high`-care second-pass verification and the divergence check of §7.5, "What counts as divergence" (outcomes compared on two overlays, `WriteRule` `tolerance` and `compare`)
- per-invocation inference budgets (§8.5), where a call that needs an inference after the budget is spent runs the callee's fallback rule, or is refused by the engine with the reason `budget` when the callee has no fallback or is `high`-care, with a diagnostic to the object's owner at most once an hour
- per-player daily budgets counted in inferences (§12.5, decided Dec 21, 2026), read from `default_daily_budget` (200), `builder_daily_budget` (100) and `world_daily_budget` (1,000) in `nl-moo.toml`, with `default_quota` (20) replacing any hard-coded quota default, and with degrade-to-mechanical for `routine`/`normal` and queueing for `high` (§12.5), where degrading runs the NL method's fallback rule or the nearest ancestor's (§4.3, §4.5) and a wizard reads and raises a budget with `@budget PLAYER` and `@budget PLAYER is N`, a wizard-only built-in (§9.3, "Arguments of the other built-ins"; there is no `@tier`, decided Dec 21, 2026)
- every path honoring the `mechanical_only` switch that M8 reads (§14.4)
- `self_registered_daily_budget` (0 by default) as a self-registered player's starting budget (§9.2, "Budget for strangers")
- separate builder budget for `@program` conversations and lint
- `@dryrun` with a copy-on-write overlay (§12.4), where a dry run of a method acting as the typing player acts as the player it is run as, and `as <player>` naming someone else is refused for it unless the builder is a wizard.

**Tests:**

- scripted interpreters returning matching and diverging second passes, covering a number inside and outside its `tolerance`, reworded strings that still agree, a mismatched create, a one-sided refusal, and return values compared by their `ReturnRule`'s `tolerance` and `compare`
- budget exhaustion mid-invocation
- budgets counted as inferences whatever the model tier
- a self-registered player's NL command running its fallback
- a dry run proven to change neither the database nor any other session's output.

**Done when:** a `high`-care method fizzles legibly when its two passes disagree, and `@dryrun` shows effects without committing them.

### M11. Method composition: call graph and inlining

**Builds:**

- call edges resolved when needed rather than kept as a graph (§8.2, "The graph is not static"), with save-time cycle and NL-callee checks as aids for builders
- rule trees that start on the writer goroutine and, if they reach an NL method, are abandoned and rerun in the orchestrator (§4.5 "Calls")
- the `call_method` tool through which an NL method calls a mechanical one (§8.4, §8.7)
- inlining into one prompt with an `executions` array validated per element (§8.3), care-crossing splits, greedy snapshot-budget splitting, all-or-nothing commit, and `may_refuse` calls for NL callers, with the prompt saying which calls are marked (§8.6)
- return values from and to NL methods: in `call_method` and other tool results, in inlined elements checked against the callee's `Returns`, and in prompts that state a method's declared return type (§7.3, "Return values")
- the `x` check of §4.4 for NL callers, `call_method`, and inlined callees.

Also:

- the cap of 16 tool round trips per invocation (§8.5)
- a `high`-care verification pass that replays the first pass's tool results and diverges on a different tool call (§8.4, §7.5)
- at run time, a fallback rule whose call reaches an NL callee running that callee's fallback in its place, or erring when it has none (§4.5, "Calls").

The optional case of §8.7, in which a calling NL conversation writes its NL callee's execution instead of starting a new inference, is deferred. Resumption for dynamic targets (§8.4) is the riskiest part and could slip to a later milestone if it proves awkward.

**Design sections:** §8.1-8.7, §4.5 "Calls".

**Tests:**

- the vending-machine chain of §8 as fixtures
- tests that an inlined callee cannot write its caller's properties even when they share a prompt
- budget accounting across fan-out
- cycle detection on hand-built graphs
- a rule tree that reaches an NL callee only at run time, through a dynamic target, and is rerun in the orchestrator
- an NL effects document whose call names a method its target object does not have, which is rejected (§7.4, step 3)
- a seventeenth tool round trip refused
- a verification pass that replays tool results, and one whose tool call differs and diverges
- a fallback whose call reaches an NL callee with and without a fallback of its own.

**Done when:** `buy soda` on a three-method chain costs exactly one inference and commits atomically.

### M12. Hooks and hook-storm mitigation

**Builds:**

- `on_enter`, `on_exit` and `on_hear` hooks, with `on_hear` fired only by speech messages and its `event` built from the `said` or `emoted` event's speaker, kind and words (§7.3, "Speech"), run after the triggering change commits as invocations of their own, with the `event` fields, `caller` rule and payer decided in §4.3 (`this.owner`, or the world budget `world_daily_budget` when the owner is a wizard, degrading the same way when it runs out)
- coalesced NL hook runs (1.5 seconds of quiet, at most 5 seconds or 10 events, with `event.batch`)
- the hook depth limit `hook_depth_limit` (default 4) with an hourly diagnostic to the owner
- `triggers` prefiltering
- hook rate limits (§12.5, decided Dec 21, 2026): `hook_rate_per_object` 6 a minute with `hook_burst` 3, and `hook_rate_per_room` 20 a minute with a burst of 6 over the room and everything directly in it, counting only NL hook runs, with a run over either limit skipped (no fallback, no diagnostic, events not kept)
- batched execution of several listeners in one prompt
- event coalescing
- the one-call semantic classifier
- a `routine` hook's fallback rule when the interpreter is saturated (§4.3, §15.4)
- the generic NPC prototype `#8`.

`on_tick` is deferred.

**Design sections:** §4.3 hooks ("When hooks run" through "Hooks firing hooks"), §12.1 `#8`, §12.5 hook limits and budgets, §14.4, §15.2.

**Tests:**

- a scripted tavern with six NPCs where a test counts inferences per `say` and asserts the prefilter and batching keep it at zero or one
- a burst of three lines that produces one coalesced run
- two parrots that stop answering each other at the depth limit
- a whisper that fires no `on_hear`
- an NL NPC whose answer, marked as speech, fires another NPC's `on_hear` until the depth limit
- an `on_hear` whose `event.text` is the speaker's words, not the narrated line
- a seventh run in a minute on one object skipped with nothing run or sent
- a room whose objects together exceed the per-room limit, with mechanical hooks still running
- a wizard-owned NPC's hook charged to the world budget and degraded when it is spent
- a hook that fizzles showing nothing to anyone while its owner gets the diagnostic (§7.4)
- a saturated interpreter running a `routine` hook's fallback.

**Done when:** an NPC answers in character when spoken to, and idle chatter in a crowded room triggers no inference.

### M13. Stage-2 parser

**Builds:** the `routine`-tier fallback parse of §9.1, which resolves a line only to a method and never to a built-in command (§9.3) or to a method whose contract sets `RunsAs: player` (§4.4, "Acting as the typing player"), which are left out of its prompt and discarded if named, a one-line echo of every stage-2 parse such as "(You meant: rub the brass lamp.)", and the `parser_stage2` setting in `nl-moo.toml` (on by default; off makes a stage-1 miss print "I don't understand that." and spend nothing). Learned aliases are deferred to design §18.4 (decided Dec 21, 2026).

**Tests:** scripted parses for hits, misses and ambiguous inputs; a scripted parse that names `@describe` and is discarded; the echo on every stage-2 parse, not only the first; and a miss with `parser_stage2` off that spends no inference.

**Done when:** §16 step 6's "ask genie for a wish" resolves and is echoed to the player.

### M14. The Programmer agent and conversational `@program`

**Builds:**

- the session-scoped `conversation` binding (§11.3)
- the `propose` effect of §11.3, "The `propose` effect":
    - the `Proposes` contract field
    - `save_method` carrying every `methods` column but `owner` and `version` (decided Dec 21, 2026)
    - one pending proposal per session with a diff and a prompt that takes `yes`, `no` or `try <command>`, where `try` (decided Dec 21, 2026) applies the whole proposal to M10's copy-on-write overlay and runs the command there as the player in their location, shows the effects and messages, commits nothing, charges the builder budget, and leaves the proposal pending with its expiry unchanged
    - a 10-minute expiry
    - commit as a new invocation with the confirming player's authority after revalidation
- save-time lint memoized by (body, contract) hash (§12.2)
- the Programmer `#9` as frozen wizard-owned data, whose prompt covers `accept` (§4.3, "Refusing a move"), including the worked example of a locked room, so that a lock it writes tests `event.object` rather than `caller` and admits things that someone inside puts down (added Dec 29, 2026, at Fran's ask)
- `@program` as a built-in that starts the conversation of §11.1 and hands it to `#9`'s methods, including `mechanize` suggestions and compiling a body into a rule (§4.3, "Compiling a body into a rule"): one inference charged to the builder budget that yields a faithful replacement or an approximate fallback, shown in `@show` form, comparable with the body through `try` (§11.3), saved with `RuleFrom` (R2), and, when a body with a compiled fallback is later edited, an offer to recompile, keep or drop it, or a reminder for a hand-written fallback
- the two programmer checks of §9.3, "Who may program" (decided Dec 20, 2026): `@program` refuses a player with neither the `Programmer` nor the `Wizard` flag with "Only programmers may do that." before any inference, and confirming a proposal that holds a `save_method` reads the same flags at revalidation and, without either, ends in a refusal ("Not saved: only programmers may save methods.").

**Tests:**

- replay cassettes of whole `@program` conversations
- a test that the Programmer cannot save a method without an accepted `propose`
- tests that:
    - an accepted proposal is refused when it writes something the confirming player may not
    - a proposal made stale by another player's change, including removing the method with `@rmmethod` or a property it writes with `@rmprop`, is refused at confirmation (a refusal in the sense of §8.6: nothing commits, no owner diagnostic, and the reason names the change and reaches the Programmer's `conversation` on the player's next turn)
    - a line other than `yes`, `no` or `try` cancels the proposal and runs as a command
    - `try` runs a draft method on the overlay, commits nothing, reaches no other session, keeps the proposal pending, and can be repeated before `yes`
    - a `save_method` for a new method carries its signature, aliases, `r` and `x` bits and budget, and that a changed bit shows in the diff
    - a non-wizard method's `propose` is rejected
- tests that:
    - `@program` by a player without the `Programmer` flag is refused with no inference made (the cassette records no call)
    - a wizard whose `Programmer` bit is clear may still program
    - a proposal holding a `save_method` is refused at confirmation for a player without the flag (including one whose flag a wizard cleared while the proposal was pending)
    - a proposal holding only building effects such as `set_prop` still commits for such a player
- a compiled rule saved with its `RuleFrom`, and the recompile offer after an edit of its body
- lint memoization hit tests.

**Done when:** you can build the §12.2 music box entirely through conversation.

### M15. Operations hardening

**Builds:**

- reconnect catch-up from per-room and per-player ring buffers (§10 item 3 and "Event scope")
- retention of execution rows, with `method_versions` rows other than the live one deleted once no kept `executions` row names them (§5)
- nightly `VACUUM INTO` backups (§5)
- wizard-only `@usage`, `@usage PLAYER` and `@usage OBJECT`, printing the day's and the last seven days' spend, highest first (§9.3, "Arguments of the other built-ins")
- hot-object leases (§6)
- only if profiling asks for it, a read model that shares the table of object pointers between commits instead of copying it (C2).
- three commands that the Dec 28, 2026 comparison with LambdaCore's command set found missing, which Fran chose to have before the server runs unattended; none needs an inference, so each can land any time:
    - `@move OBJECT to PLACE`, a fifth mechanical method on `#7` with `RunsAs: player`, whose contract and rule are in design §9.3, "Moving things": owners move what they own and themselves, wizards move anything and skip `accept`, a player goes only into a room or a vehicle unless a wizard moves them, only wizards move rooms, and an exit goes only into a room its mover owns
    - `@audit` and `@audit PLAYER`, a built-in for every player that lists a player's objects in number order with where each is, then the count and quota (§9.3, "Listing what a player owns")
    - wizard-only `@newt PLAYER` and `@unnewt PLAYER` (§9.3, "Barring a player"), with a `newted` column on `players` (§5) added by a schema migration under `PRAGMA user_version`: `connect` and SSH logins refuse a barred player only after the password checks out, a connected player is disconnected as by `quit`, a wizard cannot newt themselves, and each use appends a `login_barred` event with neither `room` nor `recipient`

There is no TLS listener (design §13.4, decided Dec 21, 2026): the SSH listener of M6b is the encrypted way in.

**Tests for the three commands:** session transcripts in `testdata/sessions/` for `@move` (an owner recovering an object from `#-1`, moving yourself into a room and the `look` that follows, a refusal from `accept`, each refusal case of the rule, and a wizard moving another player, who is told), `@audit` (exits, things in `#-1`, a player who owns nothing, and the count agreeing with `@quota`), and `@newt` (a barred login with the right and the wrong password, over telnet and SSH, disconnection of a connected player, the self-newt refusal, and `@unnewt`); a store test that the migration adds `newted` to an existing database; and help topics for all four commands.

**Done when:** the server can run unattended for a week with backups and bounded log growth, with players connecting over SSH.

### Dependencies at a glance

M0 → M1 → M2 → M3 → M4 → M5 → M6 → M7 is a strict chain. M6b needs only M6, and nothing waits for it. M8 needs M0, M2 and M3's schema, so it can run in parallel with M4-M7. M9 needs M7 and M8. M10, M11, M12 and M13 each need M9; M10 and M11 should precede M12, because hook batching reuses inlining's per-element validation. M14 needs M10 and M11. Parts of M15 can land any time after M6.

## 4. Test strategy across milestones

**Determinism seams.** Four things are injected rather than called directly, so every test can control them: the clock, the random-number source (seeded, which also implements the testable randomness §7.6 argues for), the `Store`, and the `Interpreter`. With those four controlled, everything above the network is reproducible.

**Testing the LLM-dependent parts deterministically.** Three layers:

1. **Scripted interpreter.** Each unit test states the exact effects document the "model" returns. This is how every validator and orchestrator path, including the pathological ones, is exercised: a real model will rarely produce the malformed or hostile documents the tests most need.
2. **Recorded cassettes.** For integration and transcript tests, the replaying interpreter looks up each sealed prompt by a SHA-256 hash of its tier plus its exact bytes and returns the response recorded earlier from the real model. Running with `NLMOO_RECORD=1` and an API key re-records them. If `prompt.go` changes, the hashes change, the cassette misses, and the test fails with a "re-record" message. That is intentional, because a prompt change is a behavior change and deserves a fresh look; the alternative of keying cassettes by test scenario survives preamble edits but can hide them. Which to prefer was question C3, decided Dec 23, 2026 for the prompt hash.
3. **Live smoke tests.** Behind a Go build tag, so `go test -tags live ./...` runs them and an ordinary `go test` never does. They make a handful of real calls with a hard token cap and are run by hand, never in CI.

**Manual provider (test tooling, added Dec 26, 2026, outside the milestones):** `inference_provider = "manual"` writes each prompt to a file and waits for an answer written by a test driver, so inference paths and cassettes can be exercised in a sandbox with no API key (design §14.5; how to use it is in `CONTRIBUTING.md`).

**Everything else** uses ordinary unit tests, table-driven tests, fuzzing for the parser and validator, golden files for prompts and rendered output, `-race` everywhere, and the multi-player session transcripts introduced at M6.

## 5. Gaps and open questions

### A. Decisions needed before M0

- **A1. Repository (decided).** Public `fpl9000/nl-moo`, module `github.com/fpl9000/nl-moo`, binary `nl-moo`, licensed AGPLv3. Because AGPLv3 section 13 requires a modified server to offer its source to everyone who uses it over the network, M6 adds a login banner with a source link.
- **A2. Where the server runs (decided).** Windows first, and it must stay usable on Linux. CI therefore tests on both, and platform-specific code is isolated as described in section 2. Players who reach the server from beyond your own machine connect over SSH (M6b); there is no TLS listener (decided Dec 21, 2026).
- **A3. API key handling (decided).** `nl-moo.toml` names the environment variable that holds the Anthropic API key (for example `api_key_env = "ANTHROPIC_API_KEY"`) and never holds the key itself, so the key cannot land in the repository. The server reads the variable once at startup. My suggested default: if the variable is unset or empty, `nl-moo` starts in `mechanical_only` mode and says so in its log, rather than refusing to start. Live tests read the same variable, and the key should never be pasted into chat.

### B. Specification gaps to settle before the milestone that needs them

Each item has a suggested default, so none of them blocks M0-M4. Where an item has been decided, its last column says so and points to the design section (in `fpl9000/ai-docs`, `llm-moo-design-v2.md`) that now holds the decision; the decision there supersedes the suggested default.

| # | Gap | Where | Needed by | Suggested default |
| --- | --- | --- | --- | --- |
| B1 | `MechanicalRule` format is unspecified | §4.3 | M5 | **Decided (Dec 9 to 16, 2026):** design §4.5 defines `MechanicalRule`: ordered guarded cases, a loop-free expression language, templates, `call` effects with `then` branches, and fallback rules for NL methods. Hooks are settled in §4.3. Suggested default was: JSON with `guards` (a tiny expression language over selectors: `==`, `!=`, `in`, `and`, `or`, `not`, truthiness), `effects` (same ops as effects documents), `messages` (templates with scope and exclude), and an `else` branch of messages. Hand-rolled rather than a general expression engine, to keep it decidable and dependency-free. You'll settle this with me before M5. |
| B2 | Method signatures and command dispatch order | §4.3, §9.1 | M5-M6 | **Decided (Dec 14, 2026):** design §4.3 ("Names and signatures") and §9.1: LambdaMOO argument specs and search order, plus multi-word method aliases and ignored articles. Suggested default was: Adopt LambdaMOO's argument spec (direct object, preposition, indirect object, each `this`/`any`/`none`) and its search order (player, room, direct object, indirect object), plus `system:<hook>` for hooks. Arguments to NL methods (such as §16's `{for: "a wish"}`) bound as named strings. |
| B3 | Selector grammar is described by example only | §7.2, §7.7 | M2 | **Decided (Dec 16, 2026):** design §7.8: object, property, and read selectors with an EBNF grammar, a wizard-only wildcard `*`, fan-out (`[*]`) only in Reads, and snapshot caps. Suggested default was: A small formal grammar, written down in `docs/decisions.md`, covering property paths, `.contents`, depth limits and caps. |
| B4 | `#0` and `$name` references | §12.2 uses `$container`; §14.1 says bootstrap ships `#0-#13` but `#0` is never defined | M3 | **Decided (Dec 14, 2026):** design §12.1 ("The system object and `$name`") and the bootstrap hierarchy `#-1` to `#14`. Suggested default was: `#0` is LambdaMOO's system object; `$foo` means the object stored in `#0.foo`. **Revised (Dec 23, 2026):** a property of `#0` may hold any type of value (design §12.1, "Any type of value"); only one that holds an object reference works as a `$name`, and `$foo` on anything else is an error. |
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
| B17 | A property name could be defined twice on one parent chain | §4.2, §9.3, §6, §7.4 | M2, M7 | **Decided (Dec 20, 2026):** design §4.2, "Keeping one definition per name", and §9.3, "Changing a parent" (ai-docs PR 52): the store cannot tell a second definition from an own value, so both ways of making one are checked, as LambdaMOO did. `@chparent` refuses a reparent when the object or a descendant defines a property that the new parent's chain also defines, and refuses parent loops; a successful reparent deletes own values for properties no longer inherited and copies no `c` values. A `set_prop` (including `@set`) that would add a property a descendant already defines is a validator rejection (step 4, checked again at commit), not a refusal. Methods are not checked: a same-named method lower on a chain is an override, and methods and properties are separate namespaces. M1's `DefineProp` already refuses a name defined on an ancestor or a descendant, finding descendants by scanning the world, and the bootstrap loader (M3) is to add its properties through it. The `set_prop` check is built in M2 (commit re-check tested in M4), `@chparent` in M7. Raised while writing B16; Fran asked for it. |
| B18 | A message could not be marked as speech, so `say` could not fire `on_hear` | §4.3, §7.3, §10 | M2, M6, M12 | **Decided (Dec 21, 2026):** design §7.3, "Speech": optional message fields `kind` (`say` or `emote`) and `words`, for rules and NL methods; the speaker is always the object whose method wrote the message; the scope must not be a player, so whispers and pages fire no hook; no contract change; logged as `said` or `emoted` events that `on_hear`'s `event` is built from. Built in M2 (format and checks), M6 (`say` and `emote`) and M12 (`on_hear`). Raised by the Dec 21 review of this plan against the design; there was no suggested default. |
| B19 | Nothing said how the operator first logs in as `#2` | §12.1 | M3 | **Decided (Dec 21, 2026):** design §12.1: `#2` is named `Wizard`; `nl-moo init` asks for its password twice without echo on a terminal, or else generates one and prints it once, as `@make-player` does; only the hash is stored and the password is never logged; no new flag or command. Built in M3. Raised by the Dec 21 review of this plan against the design; there was no suggested default. |
| B20 | Typing a bare direction such as `north` missed stage 1 and cost an inference | §9.1, §15.1 | M6 | **Decided (Dec 21, 2026):** design §9.1, step 2, "Exits": when no method verb matches, a line that is the name or an alias of an exit directly in the player's location runs that exit's `go` as if `go` and the line had been typed; a matching method still wins; two matching exits get a disambiguation prompt. Built in M6. Raised by the Dec 21 review of this plan against the design; there was no suggested default. |
| B21 | Nothing said how a diagnostic reaches an object's owner | §7.4, §5, §10 | M5, M6 | **Decided (Dec 21, 2026):** design §7.4, "Diagnostics": a recipient-scoped `diagnostic` event to the owner, written in its own transaction, naming object, method, verdict and `executions` row; shown at once to a connected owner and replayed at the next login since `players.last_seen`, at most 10 with a count of older ones; no new table or command. Fizzles and diagnostics move from M9 to M5, where rule errors first need them, and M6 adds the login replay. In-world mail, which could carry diagnostics later, is design §18.3 and out of scope. Raised by the Dec 21 review of this plan against the design; there was no suggested default. |
| B22 | The generic container had `lock` but no `unlock`, and nothing said who may lock | §4.5, §12.1 | M5 | **Decided (Dec 21, 2026):** design §4.5, "Locking": mechanical `lock` and `unlock` on `#6`; optional `key` property (object reference, `r` and `c` bits); whoever carries the key may lock and unlock, and with no key only the container's owner; a container must be closed to lock. Built in M5. Raised by the Dec 21 review of this plan against the design; there was no suggested default. |
| B23 | `page` and `who` could not be written as rules, and the built-ins without `@` were not listed | §9.3, §12.1 | M6 | **Decided (Dec 21, 2026):** design §9.3, "Built-ins without `@`": `page`, `who`, `quit` and `help` are built-ins; `page` reaches a player by name anywhere; help text is compiled into the server; `say`, `emote` and `whisper` stay methods on `#7`. Built in M6. Raised by the Dec 21 review of this plan against the design; there was no suggested default. Related open question, not in any milestone: design §17 item 24, whether restarting the server to change a built-in is a problem. |
| B24 | Nothing said what happens when a connected player connects again | §9.2 | M6, M6b | **Decided (Dec 21, 2026):** design §9.2, "One session per player": the new connection replaces the old one, which reads "Connected from elsewhere." and is closed; no notices to others; the player is not sent home; pending proposal, half-typed input and session settings are lost; in-flight executions are unaffected. Built in M6, tested across listeners in M6b. Raised by the Dec 21 review of this plan against the design; there was no suggested default. |
| B25 | `@show` defined only for methods, and nothing said what `@recycle` does with an object's children and contents | §9.3, §4.2, §10 | M7 | **Decided (Dec 21, 2026):** design §9.3, "Reading what others built": `@show <obj>.<name>` shows the property and the method of that name, both under headings when both exist, a property only if readable; `@show <obj>` shows parent, owner, location, flags and the names defined on the object; no new separator. Design §9.3, "Recycling an object": owner or wizard, frozen means wizard only, players refused; children get the recycled object's parent under `@chparent` rules; players inside go home, other contents to `#-1`; engine notice and `object_recycled` event; quota unit returns; dangling references tolerated. Closes design §17 items 16 and 17. Raised Dec 20 and settled by the Dec 21 review of this plan against the design. |
| B26 | Most built-ins had no argument syntax, and `@tier` and `@freeze` were called undefined | §9.3 | M7, M10, M15 | **Decided (Dec 21, 2026):** design §9.3, "Arguments of the other built-ins": LambdaCore's syntax for `@dig` (room, and exits with `|` for the return exit and comma-separated aliases), `@perms` (exact bits, optional `property`/`method` word only when both exist), `@chown`, `@methods`, `@quota PLAYER is N`, `@freeze`/`@unfreeze`, `@budget PLAYER is N`, and `@usage`; new `@props` mirrors `@methods` (your ask); `@tier` dropped, since `nl-moo.toml` and each contract's care level already set models. Raised by the Dec 21 review of this plan against the design. |
| B27 | `@show` and `@methods` were "subject to the `r` bit", but methods had no `r` bit | §4.4, §9.3 | M5, M7 | **Decided (Dec 21, 2026):** design §4.4, "Who may read a method": methods get an `r` bit beside `x`, set by default (overrides and shipped methods included); clearing it hides the body, rule and `Reads` from all but the owner and wizards; name, aliases, signature, owner, bits and contract stay visible; the engine ignores it; the Librarian indexes only readable methods. Raised by the Dec 21 review of this plan against the design. |
| B28 | The world budget had no setting, the per-room hook cap no number, and budgets no unit | §4.3, §12.5, §14.4 | M10, M12 | **Decided (Dec 21, 2026):** design §12.5: budgets count inferences; `nl-moo.toml` keys `default_quota` (20), `default_daily_budget` (200), `builder_daily_budget` (100), `world_daily_budget` (1,000), `hook_rate_per_object` (6/min), `hook_burst` (3), `hook_rate_per_room` (20/min, burst 6, room plus direct contents); only NL hook runs count; a run over a limit is skipped. Raised by the Dec 21 review of this plan against the design. |
| B29 | The design said wizards may raise the step and execution limits, but nothing let them | §4.5 | M5 | **Decided (Dec 21, 2026):** design §4.5, "Limits": both limits are fixed constants in this version, raised by no one; a world-wide `nl-moo.toml` setting can be added later if a real world reaches one. Raised by the Dec 21 review of this plan against the design. |
| B30 | Learned aliases had no storage, the stage-2 echo no count, and the stage-2 switch no setting name | §9.1, §14.4, §18.4 | M13 | **Decided (Dec 21, 2026):** learned aliases deferred to design §18.4; every stage-2 parse echoed in one line; setting `parser_stage2`, on by default, with a stage-1 miss printing "I don't understand that." when off. Raised by the Dec 21 review of this plan against the design. |
| B31 | The Programmer's dry run had no way to happen, and `save_method` left out a new method's signature, aliases, bits and budget | §11.1, §11.3 | M14 | **Decided (Dec 21, 2026):** design §11.3, "The `propose` effect": the proposal prompt takes `try <command>`, which runs the command on an overlay holding the whole proposal, as the player, commits nothing, charges the builder budget and leaves the proposal pending; `save_method` carries every `methods` column but `owner` and `version`, with default bits for a new method and current bits for an existing one, all shown in the diff. Raised by the Dec 21 review of this plan against the design. |
| B32 | M15 built a TLS listener whose settings the design never named | §13.4, §14.4, §18.1 | M15 | **Decided (Dec 21, 2026):** design §13.4: no TLS listener; the SSH listener (M6b) is the encrypted way in, and an operator who wants TLS can put `stunnel` or a reverse proxy in front of the telnet port. Whether a custom client's port uses TLS stays open in §18.1. Raised by the Dec 21 review of this plan against the design. |
| B33 | Clearing a property to null and then writing it changed its type | §4.2, §5, §6 | M2, M3 | **Decided (Dec 21, 2026):** design §4.2, "A property's type", and §17 item 33: the type belongs to the definition, is fixed by its first value other than null, is stored in the definition's `properties` row, and never changes, so null clears a value and keeps the type. Raised by Fran after M2. Done in M2's follow-up; M3 adds the `type` column. |
| B34 | Nothing could take a thing out of a container | §4.5, §12.1 | M6 | **Decided (Dec 22, 2026):** design §4.5, "Taking things out", and §17 item 34 (ai-docs PR 73): a mechanical `remove` on `#6` with the aliases `take` and `get` and the signature `any from this`; `match(s, where)`, which searches one object's contents; and `obj_expr` on a `move`, covered only by the wizard wildcard. Built in M6. Raised by M5, which shipped `put`; Fran chose to add it to M6. |

### C. Places where the plan proposes deviating from the design

- **C1. Interim `@program/raw`** (M7), so NL methods can be tested five milestones before the Programmer exists. Approved.
- **C2. The read model** (M4). **Decided (Dec 22, 2026):** the copy-on-write fork. For each commit the writer forks the published world, applies the change to the fork, commits it through the store, and publishes the fork through `atomic.Pointer`, so readers take snapshots without a lock. Each commit copies the table of object pointers, not the objects; full structural sharing as in §14.3 is not built, and M15 replaces this only if profiling asks. Design §14.3 notes the simplification. The plan first proposed a read lock or copies from the writer, with §14.3's model deferred to M15.
- **C3. Cassette keying.** **Decided (Dec 23, 2026):** by prompt hash (strict), Fran's choice, so any change to a prompt fails its tests until they are re-recorded. The alternative was keying by scenario name, which survives preamble edits but can hide them. Built in M8 (`internal/testkit/cassette.go`).
- **C4. Structured output instead of fenced-JSON extraction.** **Decided (Dec 26, 2026):** plain JSON with the strict parser, as design §7.4 step 1 says, Fran's choice; the parser accepts the document alone or one fenced block in prose. The plan first suggested constraining the response to a JSON schema (structured output or a forced tool call). The API's schema subset requires every object to list its keys and allows no recursion, so it cannot express §7.3 as written (`call` args, `personal`, and values of any type) without a reshaped document that the server converts back, and the current Sonnet and Opus refuse a forced tool call. Every parse failure is logged as `rejected:parse`, so the rate can be measured before revisiting this. Built in M9.

### Deliberately out of scope for the first release

- the Librarian, Cartographer, Curator, Guide and Understudy agents (§11.2)
- shelved proposals (§18.2)
- in-world mail (§18.3)
- learned aliases (§18.4)
- banners and standard messages as properties of `#0` (§18.5, added Dec 23, 2026, which keeps the AGPL notice, the `source_url` link and the refusals of the wizard-only built-ins in the server)
- a user guide and a wizard guide (§18.6, added Dec 23, 2026)
- looking up a computed key in a map in the rule expression language (§18.7, added Dec 23, 2026; until then a rule keeps a per-player record in a property on the player, tested with `has()`)
- Android and iPhone apps that connect to a world through the SSH listener (§18.8, added Dec 23, 2026, which needs no server change; a home screen widget made from a Claude artifact is noted there as something to check)
- keeping each world in a repository of its own as "world source", text files that a loader applies on top of the bootstrap database and that state the core version they expect (§18.9, added Dec 23, 2026; Fran leans toward this over committing database checkpoints, and the format, building-command scripts or a declarative format, is undecided; `nl-moo init -demo` stays Go code until then)
- ways to review and verify the code without reading all of it, namely review of only the concurrency hot spots, prose walkthroughs of a package mapped to the design, tests written from the design alone by a thread that has not seen the code, and play on a live server (§18.10, added Dec 23, 2026, which are working practices and change no code, tests or CI)
- `on_tick` hooks
- the model-migration replay harness (§17.5), deferred until a model the world uses is about to be retired, though B9 keeps the door open by making past prompts rebuildable
- automatic mechanization (§17.4)
- a custom client (§17.2)
- persisted agent transcripts (§17.7).

Any of these appearing in a milestone PR should be treated as scope creep and called out.

## 6. Risks

- **Specification gaps cause rework.** B1, B2 and B6 in particular shape large amounts of code. Settling them in writing before M5 is cheaper than refactoring after.
- **The validator is the security boundary.** A bug there is a world-corrupting bug. Mitigated by building it second, fuzzing it, and never letting any milestone bypass it (mechanical rules included).
- **Model output reliability.** Even with structured output, models will misread prose. The design already contains this by fizzling; the risk is mostly user experience, measured from M9 onward in the `executions` log.
- **Concurrency bugs in the engine.** Mitigated by the single writer, `-race` in CI, and a copy-on-write read model in which a published world never changes (C2).
- **Cost and rate limits during development.** Live calls only by hand, a token cap on live tests, and cassettes everywhere else keep development spend close to zero.
- **Prompt caching may not engage.** Providers only cache prefixes above a minimum length, and the fixed preamble may start out shorter than that. Worth measuring at M9 rather than assuming the §15.3 savings.
- **Hook amplification** (§15.2) is the largest cost risk once NPCs exist. M12 tests inference counts directly.
- **Scope creep from the design's breadth.** The design describes far more than a first release needs; section 5's out-of-scope list is the guard against it.
- **Model churn.** Method bodies written against one model may behave differently under the next (§17.5). Pinning model versions in `nl-moo.toml` and recording them in every `executions` row keeps that visible.

## 7. Suggested next step

A1, A2, A3, C1, C2 and C3 are settled (public `fpl9000/nl-moo`, AGPLv3, binary `nl-moo`, Windows first and portable to Linux, the API key in an environment variable that `nl-moo.toml` names, `@program/raw` approved, cassettes keyed by prompt hash), M0 to M8 and M6b are merged, and every B item is decided in the design. M4 built the engine on the copy-on-write read model that Fran chose for C2 on Dec 22, 2026, M5 added mechanical methods and the core prototypes, M6 the first playable world over telnet, M6b the SSH listener, M7 the building commands, and M8 the interpreter package and its offline test doubles. M9 (the first NL method, end to end) is next. Still open: C4 (structured output, M9). The choices each milestone made where the design left room, and what each hands to later milestones, are listed under that milestone in `docs/decisions.md`.
