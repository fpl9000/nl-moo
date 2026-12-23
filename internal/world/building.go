// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package world

// This file holds the mutators that M7's building commands need (design
// §9.3): removing a method or a property, changing a parent, recycling an
// object, and changing owners and permission bits. Like every mutator in
// this package they enforce the invariants and check no permissions; the
// built-in commands in internal/session check the typing player with
// perms.go first (§9.3, "Built-in commands and methods").
//
// Each mutator that makes several changes makes them on a fork and adopts
// them only if all succeed (World.atomically), so a failure leaves the world
// as it was.

import (
	"errors"
	"fmt"
	"maps"
	"slices"
)

// Errors of the building mutators. Each wraps one of the errors in
// errors.go where one fits, so callers can test either.
var (
	// ErrNotDefinedHere is returned when an operation needs a property or
	// method defined on the object itself, and it is inherited instead.
	ErrNotDefinedHere = errors.New("not defined on this object")
	// ErrParentLoop is returned by Chparent when the new parent is the
	// object itself or one of its descendants (§6: no object is its own
	// ancestor).
	ErrParentLoop = fmt.Errorf("%w: new parent is the object or its descendant", ErrInheritanceCycle)
	// ErrPlayerRecycle is returned by Recycle for a player object, which
	// @recycle refuses because what becomes of its players row is not
	// designed (§9.3, "Recycling an object").
	ErrPlayerRecycle = errors.New("players cannot be recycled")
)

// ---------------------------------------------------------------------------
// Method versions after a removal.

// MethodVersionFloor returns the highest version of a method named name
// (compared by MethodKey) that obj once had and no longer has, as recorded
// by RemoveMethod or by the store when it loads the world from
// method_versions, or 0 when there is none. SetMethod numbers a method new
// on obj above it, so that a method saved after @rmmethod continues the
// numbering of the removed one (§5, "Rebuilding a past prompt"): an
// (object, name, version) triple in a kept executions row never names two
// different bodies.
func (w *World) MethodVersionFloor(obj ObjID, name string) int {
	return w.floors[obj][MethodKey(name)]
}

// SetMethodVersionFloor records that obj once had a method named name at
// version v, so that a new method of that name on obj starts above it. The
// store calls it at load for every (object, name) whose method_versions
// rows outlive its methods row. A lower v than one already recorded is
// ignored. obj need not be live: a recycled object's floors are harmless.
func (w *World) SetMethodVersionFloor(obj ObjID, name string, v int) {
	key := MethodKey(name)
	if v <= w.floors[obj][key] {
		return
	}
	// The floors map is shared with forks (Fork clones only the outer map),
	// so the inner map is copied before it is changed.
	inner := maps.Clone(w.floors[obj])
	if inner == nil {
		inner = make(map[string]int)
	}
	inner[key] = v
	w.floors[obj] = inner
}

// RemoveMethod deletes the method named name that obj itself defines, and
// returns it (§9.3, "Removing a method"). name is compared by MethodKey,
// so without regard to case, and must be the method's Name: an alias is
// not enough, and an inherited method cannot be removed this way
// (ErrNotDefinedHere); the command says which applies. The removed
// method's version is remembered (MethodVersionFloor), so a later method
// of the same name on obj continues its numbering.
func (w *World) RemoveMethod(obj ObjID, name string) (Method, error) {
	o, err := w.live(obj)
	if err != nil {
		return Method{}, err
	}
	key := MethodKey(name)
	m, ok := o.Methods[key]
	if !ok {
		if _, def, err := w.LookupMethod(obj, name); err == nil {
			return Method{}, fmt.Errorf("%w: %v inherits %s from %v", ErrNotDefinedHere, obj, name, def)
		}
		return Method{}, fmt.Errorf("%w: %v:%s", ErrNoSuchMethod, obj, name)
	}
	o = w.own(o)
	delete(o.Methods, key)
	w.SetMethodVersionFloor(obj, m.Name, m.Version)
	return m, nil
}

// MethodByName returns the method defined on obj itself whose Name is name
// (compared by MethodKey). The second result is false if obj defines no
// such method. Aliases are not consulted.
func (w *World) MethodByName(obj ObjID, name string) (Method, bool) {
	o, ok := w.objects[obj]
	if !ok {
		return Method{}, false
	}
	m, ok := o.Methods[MethodKey(name)]
	return m, ok
}

// MethodAliasOf returns the Name of the method defined on obj itself that
// has name as an alias, comparing names without regard to case and with
// any abbreviation mark removed, or "" when no method there has that alias.
// @rmmethod uses it to explain that an alias is not a name.
func (w *World) MethodAliasOf(obj ObjID, name string) string {
	o, ok := w.objects[obj]
	if !ok {
		return ""
	}
	key := MethodKey(name)
	for _, k := range sortedNames(o.Methods) {
		m := o.Methods[k]
		for _, a := range m.Aliases {
			if MethodKey(a) == key {
				return m.Name
			}
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// Removing a property.

// DefiningObject returns the object that defines property name as seen
// from obj: the highest object on obj's parent chain with a slot for it
// (§4.2, "Keeping one definition per name"). It returns ErrNoSuchProperty
// when nothing on the chain has the property, and reserved names (the
// engine fields, name, aliases and quota) are never properties.
func (w *World) DefiningObject(obj ObjID, name string) (ObjID, error) {
	if _, err := w.live(obj); err != nil {
		return Nothing, err
	}
	if reservedNames[name] {
		return Nothing, fmt.Errorf("%w: %v.%s", ErrNoSuchProperty, obj, name)
	}
	if _, _, err := w.LookupProp(obj, name); err != nil {
		return Nothing, err
	}
	def, _ := w.definition(obj, name)
	return def, nil
}

// RemoveProp deletes property name, which obj itself must define, together
// with every descendant's own value for it (§9.3, "Removing a property").
// It returns the descendants that held an own value, in increasing ID
// order. A property obj only inherits, even one obj holds its own value
// for, is ErrNotDefinedHere; one nothing on the chain has is
// ErrNoSuchProperty. The built-in properties of §4.2 and the reserved
// names can never be removed (ErrNotWritable), whoever asks.
func (w *World) RemoveProp(obj ObjID, name string) ([]ObjID, error) {
	if IsBuiltinProp(name) || reservedNames[name] {
		return nil, fmt.Errorf("%w: %s is built in and cannot be removed", ErrNotWritable, name)
	}
	def, err := w.DefiningObject(obj, name)
	if err != nil {
		return nil, err
	}
	if def != obj {
		return nil, fmt.Errorf("%w: %v inherits %s from %v", ErrNotDefinedHere, obj, name, def)
	}
	var cleared []ObjID
	o := w.own(w.objects[obj])
	delete(o.Props, name)
	for _, d := range w.descendants(obj) {
		if _, ok := w.objects[d].Props[name]; ok {
			do := w.own(w.objects[d])
			delete(do.Props, name)
			cleared = append(cleared, d)
		}
	}
	return cleared, nil
}

// ---------------------------------------------------------------------------
// Changing a parent.

// OwnValue names one own value that Chparent or Recycle removed: object
// Obj held its own value for property Prop, which it no longer inherits.
type OwnValue struct {
	Obj  ObjID
	Prop string
}

// ChparentClash describes why Chparent refused: property Prop is defined on
// Lower, which is the object being reparented or one of its descendants,
// and also on Upper, which is the new parent or one of its ancestors
// (§9.3, "Changing a parent"). More counts the other properties that clash.
type ChparentClash struct {
	Prop  string
	Lower ObjID
	Upper ObjID
	More  int
}

func (c *ChparentClash) Error() string {
	more := ""
	if c.More > 0 {
		more = fmt.Sprintf(" (and %d more)", c.More)
	}
	return fmt.Sprintf("%v: %s is defined on %v and on %v%s", ErrPropertyExists, c.Prop, c.Lower, c.Upper, more)
}

// Unwrap lets errors.Is match a clash as ErrPropertyExists.
func (c *ChparentClash) Unwrap() error { return ErrPropertyExists }

// Descendants returns every live object whose parent chain includes obj,
// not counting obj, in increasing ID order.
func (w *World) Descendants(obj ObjID) []ObjID { return w.descendants(obj) }

// CommonAncestor returns the common ancestor that §9.3, "Changing a
// parent", defines for reparenting an object whose parent is oldParent
// onto newParent: the nearest object on oldParent's chain, counting
// oldParent itself, that is also on newParent's chain, counting newParent
// itself, or Nothing when there is none. (When newParent is an ancestor of
// oldParent, that is newParent.)
func (w *World) CommonAncestor(oldParent, newParent ObjID) ObjID {
	if oldParent == Nothing || newParent == Nothing {
		return Nothing
	}
	onNew := map[ObjID]bool{}
	_ = w.walkChain(newParent, func(o *Object) bool { onNew[o.ID] = true; return false })
	found := Nothing
	_ = w.walkChain(oldParent, func(o *Object) bool {
		if onNew[o.ID] {
			found = o.ID
			return true
		}
		return false
	})
	return found
}

// chainBelow returns the objects on start's parent chain, counting start,
// that are below stop (stop itself excluded); all of start's chain when
// stop is Nothing or not on it.
func (w *World) chainBelow(start, stop ObjID) []ObjID {
	var out []ObjID
	if start == Nothing {
		return nil
	}
	_ = w.walkChain(start, func(o *Object) bool {
		if o.ID == stop {
			return true
		}
		out = append(out, o.ID)
		return false
	})
	return out
}

// Chparent makes newParent the parent of obj (§9.3, "Changing a parent"),
// as LambdaMOO's chparent() did. newParent may be Nothing, making obj a
// root. It refuses, changing nothing:
//
//   - a new parent that is obj or one of its descendants (ErrParentLoop);
//   - a new parent that is not live;
//   - when obj or a descendant of it defines a property that the new
//     parent or one of its ancestors also defines (*ChparentClash).
//
// Otherwise it changes the parent and deletes the own values of obj and its
// descendants for the properties defined on the old parent's chain below
// the common ancestor (CommonAncestor), because nothing defines them for
// obj any more and an own value left with nothing above it would become a
// definition nobody made (§4.2). Properties of the new chain below the
// common ancestor become inherited with no own values: the c bit copies
// only at creation. It returns the own values it removed, ordered by object
// and then by name. Methods are not checked: a method of the same name on
// both chains simply becomes an override.
func (w *World) Chparent(obj, newParent ObjID) ([]OwnValue, error) {
	o, err := w.live(obj)
	if err != nil {
		return nil, err
	}
	if newParent != Nothing {
		if _, err := w.live(newParent); err != nil {
			return nil, fmt.Errorf("new parent: %w", err)
		}
		if newParent == obj || w.isAncestor(obj, newParent) {
			return nil, fmt.Errorf("%w: %v cannot be a child of %v", ErrParentLoop, obj, newParent)
		}
	}
	if o.Parent == newParent {
		return nil, nil
	}
	if clash := w.chparentClash(obj, newParent); clash != nil {
		return nil, clash
	}

	// The properties no longer inherited: defined on the old chain below
	// the common ancestor.
	ca := w.CommonAncestor(o.Parent, newParent)
	lost := map[string]bool{}
	for _, id := range w.chainBelow(o.Parent, ca) {
		for name := range w.objects[id].Props {
			// A slot on the old chain is a definition only if nothing above
			// it on that chain has the name; an own value there borrows its
			// definition from higher up, which is either also below the
			// common ancestor (and so collected too) or at or above it (and
			// so still inherited).
			if def, _ := w.definition(id, name); def == id {
				lost[name] = true
			}
		}
	}

	var removed []OwnValue
	subtree := append([]ObjID{obj}, w.descendants(obj)...)
	slices.Sort(subtree)
	for _, id := range subtree {
		so := w.objects[id]
		names := sortedNames(so.Props)
		var drop []string
		for _, n := range names {
			if lost[n] {
				drop = append(drop, n)
			}
		}
		if len(drop) == 0 {
			continue
		}
		so = w.own(so)
		for _, n := range drop {
			delete(so.Props, n)
			removed = append(removed, OwnValue{Obj: id, Prop: n})
		}
	}
	o = w.own(w.objects[obj])
	o.Parent = newParent
	return removed, nil
}

// chparentClash finds the first property that obj or a descendant defines
// and newParent's chain also defines, in the order of the defining object
// and then the name, and counts the rest. It returns nil when there is none.
func (w *World) chparentClash(obj, newParent ObjID) *ChparentClash {
	if newParent == Nothing {
		return nil
	}
	// Where each name is defined on the new chain: its highest slot.
	upper := map[string]ObjID{}
	_ = w.walkChain(newParent, func(o *Object) bool {
		for name := range o.Props {
			upper[name] = o.ID // later (higher) objects overwrite lower ones
		}
		return false
	})
	// Names the old chain defines: a slot in the subtree for one of them is
	// an own value, not a definition.
	oldChain := map[string]bool{}
	if o := w.objects[obj]; o.Parent != Nothing {
		for name := range w.effectiveProps(o.Parent) {
			oldChain[name] = true
		}
	}
	var clash *ChparentClash
	seen := map[string]bool{}
	subtree := append([]ObjID{obj}, w.descendants(obj)...)
	slices.Sort(subtree)
	for _, id := range subtree {
		so := w.objects[id]
		for _, name := range sortedNames(so.Props) {
			if oldChain[name] || seen[name] {
				continue
			}
			// The slot is a definition within the subtree if no object
			// between id and obj has the name.
			if def, _ := w.definition(id, name); def != id {
				continue
			}
			up, ok := upper[name]
			if !ok {
				continue
			}
			seen[name] = true
			if clash == nil {
				clash = &ChparentClash{Prop: name, Lower: id, Upper: up}
			} else {
				clash.More++
			}
		}
	}
	return clash
}

// ---------------------------------------------------------------------------
// Recycling.

// RecycleReport is what Recycle did, for the command's reply and events.
type RecycleReport struct {
	// Location is where the object was before it was recycled.
	Location ObjID
	// Parent is the object's parent, which its children now have.
	Parent ObjID
	// Children are the object's children, reparented to Parent, in
	// increasing ID order.
	Children []ObjID
	// LostValues are the own values the children and their descendants
	// lost, because they were for properties defined on the object.
	LostValues []OwnValue
	// SentHome are the players that were inside, each with where it went.
	SentHome []Moved
	// ToNowhere are the other things that were inside, moved to #-1, in
	// increasing ID order.
	ToNowhere []ObjID
}

// Moved records that Obj moved from From to To.
type Moved struct {
	Obj, From, To ObjID
}

// Recycle destroys obj (§9.3, "Recycling an object"), as LambdaMOO's
// recycle() did, in this order:
//
//  1. each child gets obj's parent (or none, for a root) under Chparent's
//     property rules, which cannot clash because the new parent's chain is
//     part of the old one, and loses its own values for the properties
//     defined on obj;
//  2. each player inside goes to home(player), or nowhere if that is not
//     a live room or vehicle; everything else inside goes to #-1 and keeps
//     its own contents;
//  3. obj leaves its location for #-1;
//  4. obj is marked recycled, so its number is never reused, and its
//     properties and methods go with it.
//
// home is the caller's rule for where a player goes (the session's sends
// a player to its home, or to $player_start when the home is obj or not
// valid). A player object can never be recycled (ErrPlayerRecycle).
// References to obj in other objects' property values stay as they are,
// as in LambdaMOO; the invariants tolerate references to recycled objects
// that were stored before the recycle.
func (w *World) Recycle(obj ObjID, home func(player ObjID) ObjID) (*RecycleReport, error) {
	o, err := w.live(obj)
	if err != nil {
		return nil, err
	}
	if o.Flags.Has(FlagPlayer) {
		return nil, fmt.Errorf("%w: %v", ErrPlayerRecycle, obj)
	}
	rep := &RecycleReport{Location: o.Location, Parent: o.Parent}
	err = w.atomically(func(f *World) error {
		// 1. Children. Only direct children change parent; their own
		// descendants keep theirs and lose their values for obj's
		// properties through Chparent.
		for _, id := range f.sortedIDs() {
			if f.objects[id].Parent != obj {
				continue
			}
			lost, err := f.Chparent(id, o.Parent)
			if err != nil {
				return fmt.Errorf("reparenting child %v: %w", id, err)
			}
			rep.Children = append(rep.Children, id)
			rep.LostValues = append(rep.LostValues, lost...)
		}
		// 2. Contents. Contents is changed by Move, so iterate a copy.
		for _, id := range slices.Clone(f.objects[obj].Contents) {
			c := f.objects[id]
			if c.Flags.Has(FlagPlayer) {
				dest := Nothing
				if home != nil {
					dest = home(id)
				}
				if d, ok := f.objects[dest]; !ok || dest == obj || !canHoldPlayers(d.Flags) || f.inside(dest, obj) {
					dest = Nothing
				}
				if err := f.Move(id, dest); err != nil {
					return fmt.Errorf("sending %v home: %w", id, err)
				}
				rep.SentHome = append(rep.SentHome, Moved{Obj: id, From: obj, To: dest})
				continue
			}
			if err := f.Move(id, Nothing); err != nil {
				return fmt.Errorf("moving %v to nowhere: %w", id, err)
			}
			rep.ToNowhere = append(rep.ToNowhere, id)
		}
		// 3. The object itself.
		if err := f.Move(obj, Nothing); err != nil {
			return err
		}
		// 4. Mark it recycled. Its slots go with the Object.
		delete(f.objects, obj)
		f.recycled[obj] = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	return rep, nil
}

// inside reports whether id is obj or is inside obj, directly or through
// containers.
func (w *World) inside(id, obj ObjID) bool {
	for c, steps := w.objects[id], 0; c != nil && steps <= len(w.objects); c, steps = w.objects[c.Location], steps+1 {
		if c.ID == obj {
			return true
		}
	}
	return false
}

// RoomOf returns the nearest object on id's location chain, starting with
// id's location, that has the Room flag, or Nothing. It is "the room that
// held the object, directly or through containers" whose occupants hear an
// engine notice such as "The brass lamp vanishes." (§9.3).
func (w *World) RoomOf(id ObjID) ObjID {
	o := w.objects[id]
	if o == nil {
		return Nothing
	}
	for c, steps := w.objects[o.Location], 0; c != nil && steps <= len(w.objects); c, steps = w.objects[c.Location], steps+1 {
		if c.Flags.Has(FlagRoom) {
			return c.ID
		}
	}
	return Nothing
}

// ---------------------------------------------------------------------------
// Owners and permission bits.

// SetOwner gives obj a new owner, which must be a live player (§9.3,
// "@chown"). The owners of obj's properties and methods do not change, as in
// LambdaMOO. It checks no permissions and no quota (only wizards may chown).
func (w *World) SetOwner(obj ObjID, owner PlayerID) error {
	o, err := w.live(obj)
	if err != nil {
		return err
	}
	if _, err := w.livePlayer(owner); err != nil {
		return err
	}
	o = w.own(o)
	o.Owner = owner
	return nil
}

// SetPropInfo changes the owner and permission bits of the slot that obj
// itself holds for property name: its definition or its own value. It is
// ErrNotDefinedHere when obj holds no slot for a property it inherits, and
// ErrNoSuchProperty when nothing on the chain has the property. The owner
// must be a live player and the bits known.
func (w *World) SetPropInfo(obj ObjID, name string, owner PlayerID, perms PropPerms) error {
	o, err := w.live(obj)
	if err != nil {
		return err
	}
	p, ok := o.Props[name]
	if !ok {
		def, err := w.DefiningObject(obj, name)
		if err != nil {
			return err
		}
		return fmt.Errorf("%w: %v inherits %s from %v", ErrNotDefinedHere, obj, name, def)
	}
	if _, err := w.livePlayer(owner); err != nil {
		return err
	}
	if perms&^(PropRead|PropWrite|PropCopy) != 0 {
		return fmt.Errorf("%w: unknown permission bits on %q", ErrBadValue, name)
	}
	o = w.own(o)
	p.Owner, p.Perms = owner, perms
	o.Props[name] = p
	return nil
}
