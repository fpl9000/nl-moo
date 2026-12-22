// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

// Package engine is NL-MOO's single writer (design §6, §14.3): the one
// goroutine through which every change to the world flows, and the read
// path that lets any number of other goroutines look at the world without
// waiting for it.
//
// # The read model (plan item C2, decided Dec 22, 2026)
//
// The engine publishes the world through an atomic.Pointer as an immutable
// Snapshot. For each commit the writer goroutine forks the published world
// (world.World.Fork, which copies the table of object pointers but shares
// the objects), applies the change to the fork, writes the change to the
// store (world.World.Delta finds exactly the objects the fork changed), and
// then publishes the fork. A published world is never changed again, so a
// reader that loads the pointer has a consistent world for as long as it
// keeps it, takes no lock, and never blocks the writer or another reader.
// Each commit costs one pointer per object for the copied table plus the
// changed objects. Design §14.3 asks for structural sharing of the table
// too; that is left for M15, and is built only if profiling asks for it.
//
// # Version stamps (§6)
//
// Alongside each published world the engine keeps version stamps, one per
// (object, property) pair and per (object, field) pair for the
// engine-maintained fields name, aliases, location, contents, parent and
// owner. A stamp is the number of the commit that last changed what it
// covers, so a reader can record the stamps of everything it reads (a
// ReadSet) and the writer can later tell whether any of it has changed (the
// freshness check of §7.4, step 5). The stamps are copied on write exactly
// as the world is, and like §6 says they are held in memory only.
//
// # What runs on the writer
//
//   - Do runs a transaction closure: a function that changes a fork of the
//     published world and returns the events that describe the change. The
//     built-in commands of M6 and M7 are such closures.
//   - CommitEffects runs steps 5 and 6 of §7.4 for an effects document that
//     was validated against a snapshot: the freshness check, re-validation
//     against the current world, the recount of the quota, and the atomic
//     commit with its events.
//
// The package is split by concern:
//
//   - engine.go: Engine, its writer goroutine, Snapshot, and Do.
//   - stamps.go: version stamps and ReadSet.
//   - effects.go: CommitEffects, the materiality rule of the re-validate
//     path, and the events an effects document emits.
package engine
