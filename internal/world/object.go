// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package world

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// ObjFlags is the bit set of object flags from §4.1. Each flag is one bit,
// so a set of flags is the bitwise OR of its members.
//
// The numeric bit positions are part of the on-disk format from M3 onward
// (the objects.flags column of §5 stores this integer), so existing values
// must never be renumbered; new flags take the next unused bit.
type ObjFlags uint32

const (
	// FlagPlayer marks a player object: something a person connects as, and
	// the only kind of object that can own things.
	FlagPlayer ObjFlags = 1 << iota
	// FlagRoom marks a room. The game map is the set of rooms plus the exits
	// that connect them (§4.1).
	FlagRoom
	// FlagExit marks an exit. An exit lives inside its source room and has a
	// "destination" property naming the room it leads to.
	FlagExit
	// FlagWizard marks a wizard, who bypasses every permission check (§4.4).
	// Only player objects may carry it (an invariant; see SetFlags).
	FlagWizard
	// FlagFertile ("f") lets anyone create children of this object (§4.1).
	FlagFertile
	// FlagFrozen means no method on this object may be edited, except by a
	// wizard (§4.1).
	FlagFrozen
	// FlagVehicle marks an object that players may be inside even though it
	// is not a room. §6's player-placement invariant refers to destinations
	// "flagged as a vehicle", but §4.1's flag list omits such a flag, so M1
	// adds it here (recorded in docs/decisions.md).
	FlagVehicle
	// FlagProgrammer marks a player whom a wizard trusts to write methods,
	// as LambdaMOO's programmer bit did (§4.1, decided Dec 20, 2026). It is
	// clear on every new player, and only wizards set or clear it, with
	// @programmer and @unprogrammer (§9.2). Only players may carry it. It
	// takes bit 7, after Vehicle, as docs/decisions.md planned at M3.
	FlagProgrammer
)

// flagNames gives each flag a lower-case name for String. The order is the
// bit order, so String's output is stable.
var flagNames = []struct {
	flag ObjFlags
	name string
}{
	{FlagPlayer, "player"},
	{FlagRoom, "room"},
	{FlagExit, "exit"},
	{FlagWizard, "wizard"},
	{FlagFertile, "fertile"},
	{FlagFrozen, "frozen"},
	{FlagVehicle, "vehicle"},
	{FlagProgrammer, "programmer"},
}

// allFlags is every defined flag ORed together, used to reject unknown bits.
const allFlags = FlagPlayer | FlagRoom | FlagExit | FlagWizard | FlagFertile | FlagFrozen | FlagVehicle | FlagProgrammer

// Has reports whether every flag in want is set in f. With a single flag as
// the argument, that is simply "is this flag set".
func (f ObjFlags) Has(want ObjFlags) bool { return f&want == want }

// String renders the set as names joined with "|", for example
// "player|wizard", or "none" for the empty set. Unknown bits are shown in hex
// so they are never silently hidden.
func (f ObjFlags) String() string {
	if f == 0 {
		return "none"
	}
	var parts []string
	for _, fn := range flagNames {
		if f&fn.flag != 0 {
			parts = append(parts, fn.name)
		}
	}
	if rest := f &^ allFlags; rest != 0 { // &^ is Go's "AND NOT" (bit clear)
		parts = append(parts, fmt.Sprintf("0x%x", uint32(rest)))
	}
	return strings.Join(parts, "|")
}

// PropPerms is the permission bit set of a property (§4.2, §4.4). The bits
// grant access to everyone other than the property's owner; the owner and
// wizards have full access regardless. As with ObjFlags, the bit values are
// persisted from M3 onward and must not be renumbered.
type PropPerms uint8

const (
	// PropRead ("r"): any principal may read the value.
	PropRead PropPerms = 1 << iota
	// PropWrite ("w"): any principal may write the value. The design notes
	// this is rare and usually a bug.
	PropWrite
	// PropCopy ("c"): when a child of the defining object is created, the
	// value is copied into the child, and the copy is owned by the child's
	// owner. Without c, a child inherits the value live from its ancestor and
	// the inherited slot keeps the defining property's owner. See Create and
	// docs/decisions.md for why ownership follows the copy.
	PropCopy
)

// String renders the bits in LambdaMOO's style, for example "rc", or "" when
// no bit is set.
func (p PropPerms) String() string {
	var b strings.Builder
	if p&PropRead != 0 {
		b.WriteByte('r')
	}
	if p&PropWrite != 0 {
		b.WriteByte('w')
	}
	if p&PropCopy != 0 {
		b.WriteByte('c')
	}
	return b.String()
}

// MethodPerms is the permission bit set of a method: x and, since M5, r (§4.3,
// §4.4).
type MethodPerms uint8

const (
	// MethodExec ("x"): anyone's code may call the method. Without it, only
	// code whose method's owner owns this one or is a wizard may (§4.4,
	// "Who may call a method"). Typed commands ignore it.
	MethodExec MethodPerms = 1 << iota
	// MethodRead ("r"): anyone may read the method's body, rule and Reads.
	// Without it, only the method's owner and wizards may (§4.4, "Who may
	// read a method"; plan B27). It is bit 1 of methods.perms, added in M5
	// before any database held a method, and it is set on every new method
	// (World.SetMethod) and on every shipped method. Nothing honors it until
	// M7's @show; the engine never reads it.
	MethodRead
)

// String renders the bits in LambdaMOO's order, for example "rx", or ""
// when none is set.
func (p MethodPerms) String() string {
	var b strings.Builder
	if p&MethodRead != 0 {
		b.WriteByte('r')
	}
	if p&MethodExec != 0 {
		b.WriteByte('x')
	}
	return b.String()
}

// CareLevel says how much a method's outcome matters, which selects the model
// tier and verification at execution time (§7.5). It is stored as the same
// lower-case word the §5 schema uses.
type CareLevel string

const (
	CareRoutine CareLevel = "routine"
	CareNormal  CareLevel = "normal" // the default (§5 methods.care)
	CareHigh    CareLevel = "high"
)

// Valid reports whether c is one of the three defined levels.
func (c CareLevel) Valid() bool {
	return c == CareRoutine || c == CareNormal || c == CareHigh
}

// DefaultBudget is the inference budget a method gets when none is given
// (§4.3, §5 methods.budget).
const DefaultBudget = 4

// JSONValue holds a property value as raw JSON text: a string, number,
// boolean, null, list or map, where an object reference is written as a
// string in MOO notation such as "#1023" (see refsInValue). It is an alias for
// json.RawMessage, the standard library's type for "JSON we keep as bytes and
// do not decode yet".
type JSONValue = json.RawMessage

// Property is a named, typed, permission-bearing slot on an object (§4.2).
//
// Schema is a JSON Schema kept as JSON text. Since M2, DefineProp and SetProp
// refuse a value that does not satisfy it, which is §6's schema invariant
// (see schema.go).
//
// Type is the property's JSON type (§4.2, "A property's type"): "string",
// "number", "boolean", "list" or "map". It belongs to the definition, so
// only the definition's slot holds it; an own value's slot keeps it empty,
// and so does a definition that has held only null. It is fixed by the
// definition's first value other than null and never changes, so writing
// null clears a value without clearing its type.
type Property struct {
	Value  JSONValue // the current value, as JSON text
	Owner  PlayerID  // usually the object's owner; may differ after @chown
	Perms  PropPerms // r, w, c
	Schema JSONValue // optional JSON Schema; nil or null if none
	Type   string    // the definition's JSON type; "" on own values and until set
}

// MethodKind distinguishes the two kinds of method (§4.3).
type MethodKind int

const (
	// Mechanical methods carry a MechanicalRule and no prose body; the
	// engine evaluates them directly with no inference.
	Mechanical MethodKind = iota + 1
	// NaturalLanguage methods carry a prose body, and optionally a rule
	// that is their fallback (see Method.HasFallback); the orchestrator
	// sends the body to the interpreter.
	NaturalLanguage
)

func (k MethodKind) String() string {
	switch k {
	case Mechanical:
		return "mechanical"
	case NaturalLanguage:
		return "natural-language"
	}
	return fmt.Sprintf("MethodKind(%d)", int(k))
}

// Method is the unit of behavior, LambdaMOO's "verb" (§4.3). It is data
// only: nothing in this package runs a method.
//
// Several fields hold formats that other milestones define, so this package
// stores them without interpreting them, rather than inventing formats early:
//
//   - Rule is a MechanicalRule: the whole program of a mechanical method, or
//     the fallback of a natural-language one. Its Go types are M5's, so it is
//     raw JSON here (the §5 schema also stores it as JSON text), checked
//     only for being valid JSON.
//   - Contract is the EffectContract, parsed by internal/contract (M2).
//     Keeping it as raw JSON here avoids an import cycle, since
//     internal/contract imports this package. An empty contract is stored as
//     "{}", a contract that allows nothing.
//   - Signature is the command-binding spec of §4.3, "Names and signatures",
//     which the parser (M6) interprets. It is an uninterpreted string here.
//   - Reads lists StateSelectors (§7.8), as strings that internal/contract
//     parses.
//
// Names and aliases (§4.3, "Names and signatures"; M1 rework item R2). Code
// calls a method by its Name, and only typed commands use its Aliases. A
// name or alias may be several words ("pick up"), and a one-word one may
// carry LambdaMOO's abbreviation mark ("l*ook" answers to "l", "lo", "loo"
// and "look"). All are matched without regard to case, so an object keeps
// its methods in Object.Methods under MethodKey(Name), and SetMethod refuses
// a method one of whose names could match the same typed word as a name or
// alias of another method defined on that object.
type Method struct {
	Name      string      // "rub", "take", "l*ook", "on_enter", ...
	Aliases   []string    // other names typed commands may use: "get", "pick up"
	Signature string      // how typed commands bind (§4.3); parsed at M6
	Owner     PlayerID    // the method runs with this player's authority
	Perms     MethodPerms // x
	Rule      JSONValue   // MechanicalRule as raw JSON; nil if none
	RuleFrom  int         // version whose body Rule was compiled from; 0 if hand-written
	Body      string      // the prose program; "" for mechanical methods
	Contract  JSONValue   // EffectContract as raw JSON
	Care      CareLevel   // routine | normal | high
	Reads     []string    // StateSelectors as raw strings
	Budget    int         // max inferences for the whole call tree
	Version   int         // 1 for a new method; SetMethod bumps it on each edit (§5)
}

// hasRule reports whether m carries a mechanical rule. An empty value or a
// JSON null both mean "no rule", since §5 stores NULL when there is none.
func (m *Method) hasRule() bool {
	r := bytes.TrimSpace(m.Rule)
	return len(r) > 0 && !bytes.Equal(r, []byte("null"))
}

// Kind classifies m (§4.3; M1 rework item R1). A method with a prose body is
// natural-language, whether or not it also has a rule, because a body and a
// rule together are a natural-language method with a fallback rule (see
// HasFallback). A method with a rule and no body is mechanical. A method with
// neither is malformed.
func (m *Method) Kind() (MethodKind, error) {
	switch {
	case m.Body != "":
		return NaturalLanguage, nil
	case m.hasRule():
		return Mechanical, nil
	default:
		return 0, fmt.Errorf("%w: method %q has neither a mechanical rule nor a prose body", ErrBadMethod, m.Name)
	}
}

// HasFallback reports whether m is a natural-language method that carries a
// fallback rule: the plainer version of its behavior that the engine runs
// instead of the body only when an inference cannot happen at all (§4.3,
// "Fallback rules").
func (m *Method) HasFallback() bool { return m.Body != "" && m.hasRule() }

// MethodKey returns the key under which a method named name is kept in
// Object.Methods and looked up: the name in lower case, with any
// abbreviation mark removed, so "L*ook", "l*ook" and "look" all give
// "look". Code calls a method by its full name, so a call naming "look"
// reaches a method named "l*ook"; the abbreviations it answers to are the
// parser's business (M6).
func MethodKey(name string) string {
	return strings.ToLower(strings.ReplaceAll(name, "*", ""))
}

// Object is the unit of everything in the world (§4.1). This struct is the
// in-memory representation; §5 gives the on-disk schema used from M3.
//
// Contents is derived state: the World maintains it as the inverse of every
// other object's Location, and it is never persisted, so the containment tree
// has exactly one source of truth.
//
// Callers outside this package should treat an *Object obtained from a World
// as read-only and make every change through World's methods, which keep
// Contents consistent and enforce the invariants.
type Object struct {
	ID       ObjID               // immutable; never reused after recycle
	Parent   ObjID               // single-inheritance prototype; Nothing for roots
	Owner    PlayerID            // the player who controls this object
	Name     string              // primary display name, e.g. "brass lamp"
	Aliases  []string            // other names the parser may match, e.g. "lamp"
	Location ObjID               // the one object this object is inside, or Nothing
	Contents []ObjID             // inverse of Location, maintained by World
	Flags    ObjFlags            // player, room, exit, wizard, fertile, frozen, vehicle
	Props    map[string]Property // local property slots (definitions and overrides)
	Methods  map[string]Method   // local methods (definitions and overrides)

	// gen records which World may change this Object in place: the one
	// whose own gen equals it. Any other World that holds the pointer
	// shares it with a fork (see World.Fork) and must copy it before
	// writing. It is unexported because only the World manages it.
	gen uint64
}
