// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

// Package bootstrap builds the bootstrap database of design §12.1: the world
// that nl-moo init writes into a new database, objects #0 to #14.
//
// The objects and their properties are data, not code: they are described
// in bootstrap.json, which go:embed compiles into the binary, so nl-moo
// stays one self-contained executable. This file reads that description and
// builds a world.World from it, using the same mutators, and so the same
// checks, as everything else that changes a world:
//
//   - The objects are made all at once with world.Load, because they refer
//     to each other in a way that creating them one by one cannot: #2 owns
//     every object, #1 included, yet #2 is a descendant of #7, which is a
//     descendant of #1. Load checks every invariant over the result.
//
//   - The properties are then added with DefineProp, which refuses a name
//     already defined on an ancestor or a descendant, so the bootstrap
//     loader adds its properties under the same check as a set_prop that
//     adds one (§4.2, "Keeping one definition per name").
//
//   - Own values, such as #7's proper (true where #1's is false), are
//     written with SetProp.
//
//   - Last, #2 is set up as a player with world.InitPlayer, the code that
//     M6's @make-player is to share (§9.2, "One creation path"): it is put
//     in $player_start, which becomes its home, and given its account.
//
//   - Then the methods, since M5: the mechanical commands of the prototypes
//     (look, examine, inventory, take, drop, give, put, go, and the
//     container's open, close, lock and unlock) and accept on #1, #3, #6
//     and #7 (§4.3, §4.5, §12.1). Each passes the same save-time checks as
//     @program (mech.CheckMethod), with its Reads computed from its rule,
//     and must save without a warning, because a shipped method should not
//     need one. Every one is owned by #2, has its r bit set and its x bit
//     clear (§12.1, "The shipped commands are not executable").
//
// M12 adds the generic NPC's methods and M14 the agents', and #8 to #13 are
// named, frozen placeholders until then, so that #14 gets its number.
package bootstrap

import (
	"bytes"
	_ "embed" // for the go:embed directive below
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/world"
)

// description is the bootstrap database as bootstrap.json writes it.
//
//go:embed bootstrap.json
var description []byte

// The fixed object numbers that other code relies on (§12.1).
const (
	// FirstPlayer is #2, the first wizard, named Wizard, whose password
	// nl-moo init sets.
	FirstPlayer world.ObjID = 2
	// PlayerStart is #14, the first room, which $player_start names when
	// the world is new.
	PlayerStart world.ObjID = 14
	// LastObject is the highest object number in the bootstrap database.
	LastObject world.ObjID = 14
)

// file is the shape of bootstrap.json. Object numbers are written in MOO
// notation ("#14"), as everywhere else.
type file struct {
	// Comment says what the file is; JSON has no comments of its own.
	Comment string `json:"comment"`
	// Owner owns every object and property in the file (§12.1).
	Owner string `json:"owner"`
	// Objects are the objects, which must be numbered #0, #1, ... in order
	// with no gaps, so that the next object a world creates is the one
	// after the last of them, as sequential allocation would have it.
	Objects []objectDesc `json:"objects"`
	// Properties are the definitions, added in the order given.
	Properties []propDesc `json:"properties"`
	// Methods are the shipped methods, added in the order given after the
	// properties.
	Methods []methodDesc `json:"methods"`
	// Values are own values written over inherited properties.
	Values []valueDesc `json:"values"`
	// FirstPlayer is the player whose account nl-moo init creates: #2.
	FirstPlayer string `json:"first_player"`
}

type objectDesc struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Parent string   `json:"parent"`
	Flags  []string `json:"flags"`
}

type propDesc struct {
	On    string          `json:"on"`
	Name  string          `json:"name"`
	Value json.RawMessage `json:"value"`
	Perms string          `json:"perms"`
}

// methodDesc is a shipped method. Rule and Contract are the JSON stored in
// the methods table (§5), written as JSON here rather than as strings.
type methodDesc struct {
	On        string          `json:"on"`
	Name      string          `json:"name"`
	Aliases   []string        `json:"aliases"`
	Signature string          `json:"signature"`
	Perms     string          `json:"perms"` // "r", "x", "rx" or ""
	Rule      json.RawMessage `json:"rule"`
	Contract  json.RawMessage `json:"contract"`
	// AllowWarnings lists save-time warnings that this shipped method is
	// known to give and that are accepted, each as a piece of the
	// warning's text. Every other warning stops the build, and so does a
	// listed piece that no warning contains, so the list cannot go stale.
	// It exists for @create (M7), whose rule is the design's (§9.3) and
	// moves the new object into the caller's inventory telling only the
	// caller, which the fourth warning of §4.5 flags.
	AllowWarnings []string `json:"allow_warnings"`
}

type valueDesc struct {
	On    string          `json:"on"`
	Name  string          `json:"name"`
	Value json.RawMessage `json:"value"`
}

// flagByName maps the flag names bootstrap.json uses to flags.
var flagByName = map[string]world.ObjFlags{
	"player": world.FlagPlayer, "room": world.FlagRoom, "exit": world.FlagExit,
	"wizard": world.FlagWizard, "fertile": world.FlagFertile, "frozen": world.FlagFrozen,
	"vehicle": world.FlagVehicle, "programmer": world.FlagProgrammer,
}

// Build returns the bootstrap world. pwHash is the argon2id hash of #2's
// password (internal/password), and quota the object quota its account
// gets, the default_quota of §12.5 (though a wizard has no quota in
// practice, §4.4).
func Build(pwHash string, quota int) (*world.World, error) {
	f, err := parse(description)
	if err != nil {
		return nil, err
	}
	return f.build(pwHash, quota)
}

// parse decodes bootstrap.json strictly: an unknown field is an error, so a
// misspelt key cannot silently leave something out.
func parse(data []byte) (*file, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var f file
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("bootstrap: %w", err)
	}
	if dec.More() {
		return nil, fmt.Errorf("bootstrap: data after the description")
	}
	return &f, nil
}

// build turns the description into a world.
func (f *file) build(pwHash string, quota int) (*world.World, error) {
	owner, err := world.ParseObjID(f.Owner)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: owner: %w", err)
	}

	// The objects, all at once (see the package comment). Every object
	// starts nowhere; #2 is moved into $player_start below.
	var objs []*world.Object
	for i, d := range f.Objects {
		id, err := world.ParseObjID(d.ID)
		if err != nil {
			return nil, fmt.Errorf("bootstrap: object %d: %w", i, err)
		}
		if id != world.ObjID(i) {
			return nil, fmt.Errorf("bootstrap: object %d is numbered %v; objects must be numbered from #0 in order", i, id)
		}
		parent, err := world.ParseObjID(d.Parent)
		if err != nil {
			return nil, fmt.Errorf("bootstrap: parent of %v: %w", id, err)
		}
		var flags world.ObjFlags
		for _, name := range d.Flags {
			fl, ok := flagByName[name]
			if !ok {
				return nil, fmt.Errorf("bootstrap: %v has an unknown flag %q", id, name)
			}
			flags |= fl
		}
		objs = append(objs, &world.Object{
			ID: id, Parent: parent, Owner: owner, Name: d.Name,
			Location: world.Nothing, Flags: flags,
		})
	}
	w, err := world.Load(objs, nil, world.ObjID(len(objs)))
	if err != nil {
		return nil, fmt.Errorf("bootstrap: %w", err)
	}

	// The definitions, each under DefineProp's one-definition check.
	for _, d := range f.Properties {
		on, err := world.ParseObjID(d.On)
		if err != nil {
			return nil, fmt.Errorf("bootstrap: property %q: %w", d.Name, err)
		}
		perms, err := parsePerms(d.Perms)
		if err != nil {
			return nil, fmt.Errorf("bootstrap: %v.%s: %w", on, d.Name, err)
		}
		p := world.Property{Value: world.JSONValue(d.Value), Owner: owner, Perms: perms}
		if err := w.DefineProp(on, d.Name, p); err != nil {
			return nil, fmt.Errorf("bootstrap: %w", err)
		}
	}

	// Own values over inherited properties.
	for _, d := range f.Values {
		on, err := world.ParseObjID(d.On)
		if err != nil {
			return nil, fmt.Errorf("bootstrap: value of %q: %w", d.Name, err)
		}
		if _, def, err := w.LookupProp(on, d.Name); err != nil || def == on {
			return nil, fmt.Errorf("bootstrap: %v.%s must be an inherited property (err %v)", on, d.Name, err)
		}
		if err := w.SetProp(on, d.Name, world.JSONValue(d.Value)); err != nil {
			return nil, fmt.Errorf("bootstrap: %w", err)
		}
	}

	// The methods, through the same save-time checks as @program.
	for _, d := range f.Methods {
		if err := addMethod(w, owner, d); err != nil {
			return nil, fmt.Errorf("bootstrap: %w", err)
		}
	}

	// The first player: in $player_start, which is also its home, with an
	// account holding its password hash (§12.1).
	first, err := world.ParseObjID(f.FirstPlayer)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: first_player: %w", err)
	}
	start, err := SystemName(w, "player_start")
	if err != nil {
		return nil, fmt.Errorf("bootstrap: %w", err)
	}
	if err := w.InitPlayer(first, start, world.Account{PwHash: pwHash, Quota: quota}); err != nil {
		return nil, fmt.Errorf("bootstrap: first player: %w", err)
	}

	if err := w.CheckInvariants(); err != nil {
		return nil, fmt.Errorf("bootstrap: %w", err)
	}
	return w, nil
}

// parsePerms reads property permission bits written LambdaMOO style, such as
// "rc", or "" for none.
func parsePerms(s string) (world.PropPerms, error) {
	var p world.PropPerms
	for _, c := range s {
		var bit world.PropPerms
		switch c {
		case 'r':
			bit = world.PropRead
		case 'w':
			bit = world.PropWrite
		case 'c':
			bit = world.PropCopy
		default:
			return 0, fmt.Errorf("unknown permission %q in %q", c, s)
		}
		if p&bit != 0 {
			return 0, fmt.Errorf("permission %q twice in %q", c, s)
		}
		p |= bit
	}
	return p, nil
}

// SystemName returns the object that $name names: the object reference
// held in the property name of the system object #0 (§12.1, "The system
// object and $name"). It is an error if #0 has no such property or the
// property does not hold an object reference, as §12.1's "strict errors"
// asks. The expression language (M5) resolves $name in rules; this is the
// same lookup for Go code.
func SystemName(w *world.World, name string) (world.ObjID, error) {
	p, _, err := w.LookupProp(world.SystemObject, name)
	if err != nil {
		return world.Nothing, fmt.Errorf("$%s: %w", name, err)
	}
	var s string
	if err := json.Unmarshal(p.Value, &s); err != nil || !strings.HasPrefix(s, "#") {
		return world.Nothing, fmt.Errorf("$%s: #0.%s does not hold an object reference", name, name)
	}
	id, err := world.ParseObjID(s)
	if err != nil {
		return world.Nothing, fmt.Errorf("$%s: %w", name, err)
	}
	return id, nil
}

// addMethod checks a shipped method with mech.CheckMethod and saves it, with
// the Reads the check computed. A warning is an error here.
func addMethod(w *world.World, owner world.PlayerID, d methodDesc) error {
	on, err := world.ParseObjID(d.On)
	if err != nil {
		return fmt.Errorf("method %q: %w", d.Name, err)
	}
	var perms world.MethodPerms
	for _, c := range d.Perms {
		switch c {
		case 'r':
			perms |= world.MethodRead
		case 'x':
			perms |= world.MethodExec
		default:
			return fmt.Errorf("%v:%s: unknown method permission %q", on, d.Name, c)
		}
	}
	m := world.Method{
		Name: d.Name, Aliases: d.Aliases, Signature: d.Signature, Owner: owner, Perms: perms,
		Rule: world.JSONValue(d.Rule), Contract: world.JSONValue(d.Contract),
	}
	rep, err := mech.CheckMethod(w, on, m)
	if err != nil {
		return err
	}
	var unexpected []string
	for _, warning := range rep.Warnings {
		allowed := false
		for _, a := range d.AllowWarnings {
			allowed = allowed || strings.Contains(warning, a)
		}
		if !allowed {
			unexpected = append(unexpected, warning)
		}
	}
	if len(unexpected) > 0 {
		return fmt.Errorf("%v:%s saves with a warning: %s", on, d.Name, strings.Join(unexpected, "; "))
	}
	for _, a := range d.AllowWarnings {
		used := false
		for _, warning := range rep.Warnings {
			used = used || strings.Contains(warning, a)
		}
		if !used {
			return fmt.Errorf("%v:%s lists the allowed warning %q, but gives no such warning", on, d.Name, a)
		}
	}
	m.Reads = rep.Reads
	return w.SetMethod(on, m)
}
