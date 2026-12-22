// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

// Package contract is the security core of NL-MOO (§3.2): the envelope of
// what a method may do, the document in which an execution says what it
// does, and the validator that compares the two before anything changes.
//
// It holds:
//
//   - the selector language of §7.8 (selector.go), with the save-time checks
//     that M5's rule checks and M7's @program/raw share;
//   - the EffectContract of §7.2 (contract.go), read strictly from JSON;
//   - the effects document of §7.3 (effects.go), read strictly from JSON,
//     including the speech fields kind and words;
//   - selector resolution against a world (resolve.go);
//   - the validator, steps 1 to 4 of §7.4 (validate.go).
//
// Nothing here runs a method. A mechanical rule (M5) or an inference (M9)
// produces an effects document, and both pass through Validate, so there is
// one enforcement path, not two (§7.4). Validate is a pure function: it
// never changes the world it is given, does no I/O, and reads no clock and
// no random source (§14.2).
//
// Section numbers such as §7.4 refer to the design document
// llm-moo-design-v2.md in the fpl9000/ai-docs repository.
package contract
