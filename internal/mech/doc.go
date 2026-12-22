// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

// Package mech runs mechanical methods (§4.3, §4.5): the MechanicalRule
// format and its parser (rule.go), the expression language (expr.go,
// eval.go), message templates (template.go), the object-phrase matcher that
// match() and M6's parser share (match.go), the call tree of an invocation
// with calls, accept and RunsAs: player (invoke.go), and the save-time
// checks that @program and the bootstrap loader run (check.go).
//
// The design puts the evaluator in internal/world/mechanical.go (§4.5,
// "Evaluation"; §14.1). It lives here instead for the same reason the M4
// engine has its own package: evaluating a rule produces an effects document
// that the validator in internal/contract must check, and internal/contract
// imports internal/world, so world cannot import contract.
//
// Nothing here commits anything. Invoke is a pure function of the world it
// is given; the engine runs it on its writer goroutine and commits the
// result (internal/engine, Engine.Invoke).
//
// Section numbers such as §4.5 refer to the design document
// llm-moo-design-v2.md in the fpl9000/ai-docs repository.
package mech
