// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package contract

// This file is the selector language of §7.8: parsing the three kinds of
// selector, and the save-time checks that every selector in a method's
// contract, rule and Reads must pass. The grammar, in the EBNF of §4.5:
//
//	object_sel = root { step } | "*" ;
//	prop_sel   = ( root { step } | "*" ) "." ( name | "*" ) ;
//	read_sel   = root { step | fanout } ;
//	root       = "this" | "caller" | "dobj" | "iobj" | "args" | "event"
//	           | "created" | objid | placeholder | "$" name ;
//	step       = "." name ;
//	fanout     = "[*" [ ":" digit { digit } ] "]" ;
//
// A selector's canonical form is its own text (after trimming spaces and
// tabs from the ends), so two selectors are the same exactly when their
// texts are equal, which is what lets a rule be checked against a contract
// by comparing text (§4.5, requirement 3).

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/fpl9000/nl-moo/internal/world"
)

// Kind is one of the three kinds of selector (§7.8).
type Kind int

const (
	// ObjectSel names exactly one object: an effect's obj or to, a message
	// scope, a MoveRule's object, a CallRule's object, ...
	ObjectSel Kind = iota + 1
	// PropertySel names one property of one object. It is used only in a
	// contract's Writes.
	PropertySel
	// ReadSel names data for an NL method's snapshot, and alone may fan out
	// over a list.
	ReadSel
)

func (k Kind) String() string {
	switch k {
	case ObjectSel:
		return "object selector"
	case PropertySel:
		return "property selector"
	case ReadSel:
		return "read selector"
	}
	return fmt.Sprintf("Kind(%d)", int(k))
}

// Root is what a selector starts from.
type Root int

const (
	RootThis        Root = iota + 1 // this
	RootCaller                      // caller
	RootDobj                        // dobj
	RootIobj                        // iobj
	RootArgs                        // args
	RootEvent                       // event
	RootCreated                     // created: any object this execution created
	RootObjID                       // a literal object number such as #412
	RootPlaceholder                 // #new1, #new2, ...
	RootSystem                      // $name: the object stored in #0.name
	RootWildcard                    // *: any object (wizard-owned contracts only)
)

// keywordRoots maps the root keywords to their Root.
var keywordRoots = map[string]Root{
	"this": RootThis, "caller": RootCaller, "dobj": RootDobj, "iobj": RootIobj,
	"args": RootArgs, "event": RootEvent, "created": RootCreated,
}

// Step is one step after a selector's root: a name (".location") or a
// fan-out ("[*]" or "[*:50]").
type Step struct {
	Name   string // the name read by a name step; "" for a fan-out
	Fanout bool   // true for a fan-out step
	Cap    int    // a fan-out's explicit cap, or 0 for the default
}

// Selector is a parsed selector.
type Selector struct {
	Text  string      // the canonical text
	Kind  Kind        // which of the three kinds it was parsed as
	Root  Root        // what it starts from
	ID    world.ObjID // the object, for RootObjID
	Ref   string      // the placeholder ("#new1") or the $name's name
	Steps []Step      // the steps after the root; for a property selector,
	// the steps before the property name
	Prop string // a property selector's property name, or "*"
}

// ObjectPart returns the object selector that a property selector's object
// part forms, such as "this.location" for "this.location.gold". It is used
// to match a write against a WriteRule.
func (s *Selector) ObjectPart() *Selector {
	text := s.Text[:len(s.Text)-len(s.Prop)-1]
	return &Selector{Text: text, Kind: ObjectSel, Root: s.Root, ID: s.ID, Ref: s.Ref, Steps: s.Steps}
}

// nameSteps counts the name steps of a selector, including a property
// selector's property name: the "steps, not counting its root" of §7.8's
// length cap.
func (s *Selector) nameSteps() int {
	n := 0
	for _, st := range s.Steps {
		if !st.Fanout {
			n++
		}
	}
	if s.Kind == PropertySel {
		n++
	}
	return n
}

func (s *Selector) fanouts() int {
	n := 0
	for _, st := range s.Steps {
		if st.Fanout {
			n++
		}
	}
	return n
}

// Limits from §7.8, "Caps and limits".
const (
	MaxSteps   = 8   // name steps after the root
	MaxFanouts = 2   // fan-outs in one read selector
	MaxCap     = 100 // largest explicit cap on a fan-out
)

// isNameStart and isNameChar define §4.5's name: a letter or underscore
// followed by letters, digits or underscores. Letters are ASCII letters,
// because names are compared as text and identifiers in other scripts would
// invite look-alike names that compare unequal.
func isNameStart(c byte) bool {
	return c == '_' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

func isNameChar(c byte) bool { return isNameStart(c) || ('0' <= c && c <= '9') }

// IsName reports whether s is a valid name in §4.5's grammar: a property
// name, a $name, or a step of a path.
func IsName(s string) bool {
	if s == "" || !isNameStart(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !isNameChar(s[i]) {
			return false
		}
	}
	return true
}

// scanName returns the name at the start of s and the rest of s.
func scanName(s string) (string, string) {
	if s == "" || !isNameStart(s[0]) {
		return "", s
	}
	i := 1
	for i < len(s) && isNameChar(s[i]) {
		i++
	}
	return s[:i], s[i:]
}

// scanDigits returns the run of ASCII digits at the start of s and the rest.
func scanDigits(s string) (string, string) {
	i := 0
	for i < len(s) && '0' <= s[i] && s[i] <= '9' {
		i++
	}
	return s[:i], s[i:]
}

// IsPlaceholder reports whether s is a placeholder for an object created by
// the same document, "#new" and a number (§7.3). Only the canonical
// spelling is accepted, #new1 rather than #new01, so that each placeholder
// has one spelling and documents compare by text; #new0 is not used.
func IsPlaceholder(s string) bool {
	rest, ok := strings.CutPrefix(s, "#new")
	if !ok {
		return false
	}
	d, tail := scanDigits(rest)
	return d != "" && tail == "" && d[0] != '0'
}

// Parse parses text as a selector of the given kind. It checks only the
// grammar and the rules that hold everywhere (a fan-out only in a read
// selector, a cap of 1 to 100, args and event followed by a name); where
// each root may appear is checked by Check.
func Parse(text string, kind Kind) (*Selector, error) {
	t := strings.Trim(text, " \t")
	if t == "" {
		return nil, fmt.Errorf("empty %v", kind)
	}
	sel := &Selector{Text: t, Kind: kind}
	bad := func(format string, args ...any) (*Selector, error) {
		return nil, fmt.Errorf("%v %q: %s", kind, t, fmt.Sprintf(format, args...))
	}

	// The root.
	rest := t
	switch {
	case rest[0] == '*':
		if kind == ReadSel {
			return bad("the wildcard * never appears in a read selector")
		}
		sel.Root = RootWildcard
		rest = rest[1:]
	case strings.HasPrefix(rest, "#new"):
		d, tail := scanDigits(rest[len("#new"):])
		if d == "" || d[0] == '0' {
			return bad("a placeholder is #new followed by a number from 1, such as #new1")
		}
		sel.Root, sel.Ref, rest = RootPlaceholder, "#new"+d, tail
	case rest[0] == '#':
		end := 1
		if end < len(rest) && rest[end] == '-' {
			end++
		}
		d, _ := scanDigits(rest[end:])
		end += len(d)
		id, err := world.ParseObjID(rest[:end])
		if err != nil {
			return bad("%v", err)
		}
		sel.Root, sel.ID, rest = RootObjID, id, rest[end:]
	case rest[0] == '$':
		n, tail := scanName(rest[1:])
		if n == "" {
			return bad("$ must be followed by a name")
		}
		sel.Root, sel.Ref, rest = RootSystem, n, tail
	default:
		n, tail := scanName(rest)
		r, ok := keywordRoots[n]
		switch {
		case n == "prep" || n == "result":
			return bad("%s is an expression root, not a selector root, because it never names an object", n)
		case !ok:
			return bad("unknown root %q; a selector starts with this, caller, dobj, iobj, args, event, created, an object number, #newN or $name", firstWord(rest))
		}
		sel.Root, rest = r, tail
	}

	// The steps.
	for rest != "" {
		switch {
		case rest[0] == '.':
			rest = rest[1:]
			if rest == "*" {
				// A property wildcard: only as a property selector's name.
				if kind != PropertySel {
					return bad("only a property selector may end in .*")
				}
				sel.Steps = append(sel.Steps, Step{Name: "*"})
				rest = ""
				continue
			}
			n, tail := scanName(rest)
			if n == "" {
				return bad("a . must be followed by a name")
			}
			sel.Steps = append(sel.Steps, Step{Name: n})
			rest = tail
		case strings.HasPrefix(rest, "[*"):
			if kind != ReadSel {
				return bad("only a read selector may fan out with [*]")
			}
			rest = rest[2:]
			st := Step{Fanout: true}
			if strings.HasPrefix(rest, ":") {
				d, tail := scanDigits(rest[1:])
				if d == "" {
					return bad("[*: must be followed by a number")
				}
				n, err := strconv.Atoi(d)
				if err != nil || n < 1 || n > MaxCap {
					return bad("a fan-out's cap must be from 1 to %d", MaxCap)
				}
				st.Cap, rest = n, tail
			}
			if !strings.HasPrefix(rest, "]") {
				return bad("a fan-out must end with ]")
			}
			rest = rest[1:]
			sel.Steps = append(sel.Steps, st)
		default:
			return bad("unexpected %q", rest)
		}
	}

	// Rules that follow from the kind.
	if sel.Root == RootWildcard && kind == ObjectSel && len(sel.Steps) > 0 {
		return bad("the wildcard * is a whole object selector and takes no steps")
	}
	if kind == PropertySel {
		if len(sel.Steps) == 0 {
			return bad("a property selector ends in .name or .*")
		}
		last := sel.Steps[len(sel.Steps)-1]
		sel.Prop = last.Name
		sel.Steps = sel.Steps[:len(sel.Steps)-1]
		if sel.Root == RootWildcard && len(sel.Steps) > 0 {
			return bad("after the wildcard * comes only the property name")
		}
	}
	for _, st := range sel.Steps {
		if st.Name == "*" {
			return bad("* may only be the last name of a property selector")
		}
	}
	// args and event are maps, never objects, so they must be followed by
	// the name of one of their fields (args.target). For a property
	// selector this applies to its object part: args.target.gold.
	if (sel.Root == RootArgs || sel.Root == RootEvent) && (len(sel.Steps) == 0 || sel.Steps[0].Fanout) {
		return bad("%s must be followed by a name, as in %s.target", rootWord(sel.Root), rootWord(sel.Root))
	}
	return sel, nil
}

// firstWord returns the leading run of s up to a character that cannot
// continue a root, for error messages.
func firstWord(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '.' || s[i] == '[' {
			return s[:i]
		}
	}
	return s
}

func rootWord(r Root) string {
	for w, rr := range keywordRoots {
		if rr == r {
			return w
		}
	}
	return "?"
}

// Place is where a selector appears, which decides the roots it may use
// (§7.8, "Which roots may appear where").
type Place int

const (
	InContract Place = iota + 1 // a contract's Writes, Moves, Creates, Messages or Calls
	InEffect                    // an effect's obj, to, parent or owner; a message's scope or exclude
	InReads                     // a method's Reads
)

func (p Place) String() string {
	switch p {
	case InContract:
		return "a contract"
	case InEffect:
		return "an effect"
	case InReads:
		return "Reads"
	}
	return fmt.Sprintf("Place(%d)", int(p))
}

// SaveContext says what kind of method a selector belongs to, for the
// save-time checks.
type SaveContext struct {
	// WizardOwned is true when the method's owner is a wizard. Only such a
	// method's contract may use the wildcard * (§7.8) or set Proposes
	// (§7.2).
	WizardOwned bool
	// Hook is true for a method whose signature begins with "system:" (the
	// hooks and accept, §4.3). Only such a method may use the root event,
	// and it may not use dobj or iobj, which are always #-1 there.
	Hook bool
}

// Check parses text as a selector of the given kind and applies every
// save-time check of §7.8 for its place: the root is allowed there and for
// that kind of method, the length is at most MaxSteps names and MaxFanouts
// fan-outs, each explicit cap is at most MaxCap, and * appears only in a
// wizard-owned method's contract. A failure names the selector and the rule
// it broke. M5's rule checks and M7's @program/raw call this, as does
// EffectContract.Check, so there is one implementation of the rules.
func Check(text string, kind Kind, place Place, ctx SaveContext) (*Selector, error) {
	sel, err := Parse(text, kind)
	if err != nil {
		return nil, err
	}
	if err := sel.checkPlace(place, ctx); err != nil {
		return nil, err
	}
	return sel, nil
}

// checkPlace applies the place- and method-dependent rules to a parsed
// selector.
func (s *Selector) checkPlace(place Place, ctx SaveContext) error {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%v %q in %v: %s", s.Kind, s.Text, place, fmt.Sprintf(format, args...))
	}
	if place == InReads && s.Kind != ReadSel || place != InReads && s.Kind == ReadSel {
		return bad("a read selector belongs only in Reads")
	}
	if place != InContract && s.Kind == PropertySel {
		return bad("a property selector belongs only in a contract's Writes")
	}
	switch s.Root {
	case RootWildcard:
		if place != InContract {
			return bad("the wildcard * appears only in a contract")
		}
		if !ctx.WizardOwned {
			return bad("only a wizard-owned method's contract may use the wildcard *")
		}
	case RootCreated:
		if place != InContract {
			return bad("created appears only in a contract; an effect names a new object by its placeholder, such as #new1")
		}
		// created stands for a set of objects, so a path from it names
		// nothing in particular, and no contract check could match it.
		if len(s.Steps) > 0 {
			return bad("created takes no steps; use created alone as an object, or created.name as a property")
		}
	case RootPlaceholder:
		if place != InEffect {
			return bad("a placeholder such as %s appears only in an effect; a contract names new objects with created", s.Ref)
		}
	case RootDobj, RootIobj:
		if ctx.Hook {
			return bad("dobj and iobj are always #-1 in a hook method")
		}
	case RootEvent:
		if !ctx.Hook {
			return bad("event is bound only in hook methods")
		}
	}
	if s.Kind == PropertySel && s.Prop == "*" && !ctx.WizardOwned {
		return bad("only a wizard-owned method's contract may use the property wildcard *")
	}
	if n := s.nameSteps(); n > MaxSteps {
		return bad("%d steps; a selector has at most %d", n, MaxSteps)
	}
	if n := s.fanouts(); n > MaxFanouts {
		return bad("%d fan-outs; a read selector has at most %d", n, MaxFanouts)
	}
	return nil
}
