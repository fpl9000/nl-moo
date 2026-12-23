// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package parser

import (
	"fmt"
	"strings"

	"github.com/fpl9000/nl-moo/internal/contract"
)

// Object specs and preposition specs of a signature (§4.3, "Names and
// signatures").
const (
	SpecThis = "this" // the phrase must name the object the method was found through
	SpecAny  = "any"  // any phrase, or none
	SpecNone = "none" // no phrase
)

// Signature is a command method's parsed signature: LambdaMOO's argument
// specification of a direct-object spec, a preposition spec and an
// indirect-object spec (§4.3). Prep is "none", "any" or a group name.
type Signature struct {
	Dobj, Prep, Iobj string
}

// String gives the signature in its stored form, such as "this to any".
func (s Signature) String() string { return s.Dobj + " " + s.Prep + " " + s.Iobj }

// IsHook reports whether a stored signature is a hook's, system: followed
// by the hook's name, which no typed command reaches (§4.3).
func IsHook(sig string) bool { return strings.HasPrefix(sig, contract.SystemSignaturePrefix) }

// ParseSignature parses a command signature. The preposition may be written
// as any word or phrase of its group, or as the group's name, and is
// returned as the group's name (§4.3).
func ParseSignature(s string) (Signature, error) {
	words := strings.Fields(s)
	if len(words) < 3 {
		return Signature{}, fmt.Errorf("signature %q needs a direct-object spec, a preposition spec and an indirect-object spec", s)
	}
	spec := func(w string) (string, error) {
		switch strings.ToLower(w) {
		case SpecThis, SpecAny, SpecNone:
			return strings.ToLower(w), nil
		}
		return "", fmt.Errorf("signature %q: %q is not an object spec (this, any or none)", s, w)
	}
	var sig Signature
	var err error
	if sig.Dobj, err = spec(words[0]); err != nil {
		return Signature{}, err
	}
	if sig.Iobj, err = spec(words[len(words)-1]); err != nil {
		return Signature{}, err
	}
	prep := strings.Join(words[1:len(words)-1], " ")
	switch strings.ToLower(prep) {
	case SpecNone, SpecAny:
		sig.Prep = strings.ToLower(prep)
	default:
		g, ok := PrepGroup(prep)
		if !ok {
			return Signature{}, fmt.Errorf("signature %q: %q is not a preposition (§9.1, step 3)", s, prep)
		}
		sig.Prep = g
	}
	return sig, nil
}
