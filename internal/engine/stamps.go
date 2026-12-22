// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package engine

import (
	"bytes"
	"cmp"
	"maps"
	"slices"

	"github.com/fpl9000/nl-moo/internal/world"
)

// This file holds the version stamps of §6 and the read sets that record
// them. A stamp is a commit number: the Version of the snapshot whose
// commit last changed the thing the stamp covers, or 0 if nothing has
// changed it since the engine started. Stamps are not persisted (§6): an
// execution still in flight when the server stops is abandoned, so no stamp
// needs to survive a restart, and every stamp starts at 0 again.

// Field names of the engine-maintained fields that have stamps (§6, "Stamps
// for location and contents"). They share one namespace with property
// names, which is safe because none of them can be a property name
// (world.IsReservedName).
const (
	FieldName     = "name"
	FieldAliases  = "aliases"
	FieldLocation = "location"
	FieldContents = "contents"
	FieldParent   = "parent"
	FieldOwner    = "owner"
)

// StampKey names one stamped thing: a property of an object, or one of the
// fields above.
type StampKey struct {
	Obj  world.ObjID
	Name string // a property name, or one of the Field constants
}

// compareKeys orders keys by object, then name, so lists of keys are
// deterministic.
func compareKeys(a, b StampKey) int {
	if c := cmp.Compare(a.Obj, b.Obj); c != 0 {
		return c
	}
	return cmp.Compare(a.Name, b.Name)
}

// stamps is the stamp table of one snapshot. Like the published world, it
// is never changed once published: each commit makes a new table that
// copies the outer map and shares the record of every object the commit did
// not touch.
type stamps struct {
	objs map[world.ObjID]*objStamps
}

// objStamps holds the stamps of one object. born is the commit that created
// or recycled the object; it acts as a floor under every stamp of the
// object, so that creating or recycling an object makes every read of it
// stale without listing its properties.
type objStamps struct {
	born uint64
	keys map[string]uint64
}

// get returns the stamp of k.
func (s *stamps) get(k StampKey) uint64 {
	o := s.objs[k.Obj]
	if o == nil {
		return 0
	}
	return max(o.born, o.keys[k.Name])
}

// advance returns the stamp table after a commit numbered v that turned
// base into next, writing tx (which must be next.Delta(base) or a superset
// of it). It compares each changed object with its previous version and
// bumps the stamp of every property and field that differs (§6):
//
//   - a move of x from a to b bumps (x, location), (a, contents) and
//     (b, contents), except that #-1 has no contents to stamp;
//   - a change to a property's value, owner, permission bits, schema or
//     type, or the property's appearance or disappearance on x, bumps
//     (x, property), since any of these can change what a read of it sees;
//   - a change to name, aliases, parent or owner bumps that field;
//   - creating or recycling x bumps every stamp of x, through born, and
//     bumps the contents of the container x is placed in or leaves.
//
// Methods and flags have no stamps: §6 lists the stamped fields, and a
// method's pinned version, not a stamp, is what an execution relies on.
func (s *stamps) advance(base, next *world.World, tx *world.CommittedTx, v uint64) *stamps {
	ns := &stamps{objs: maps.Clone(s.objs)}
	if ns.objs == nil {
		ns.objs = make(map[world.ObjID]*objStamps)
	}
	touched := map[world.ObjID]bool{} // records already copied in this commit
	rec := func(id world.ObjID) *objStamps {
		if touched[id] {
			return ns.objs[id]
		}
		touched[id] = true
		var c objStamps
		if old := ns.objs[id]; old != nil {
			c.born = old.born
			c.keys = maps.Clone(old.keys)
		}
		if c.keys == nil {
			c.keys = make(map[string]uint64)
		}
		ns.objs[id] = &c
		return &c
	}
	bump := func(id world.ObjID, name string) {
		if id != world.Nothing {
			rec(id).keys[name] = v
		}
	}

	for _, o := range tx.Objects {
		old, existed := base.Object(o.ID)
		if !existed {
			rec(o.ID).born = v
			bump(o.Location, FieldContents)
			continue
		}
		if o.Location != old.Location {
			bump(o.ID, FieldLocation)
			bump(old.Location, FieldContents)
			bump(o.Location, FieldContents)
		}
		if o.Name != old.Name {
			bump(o.ID, FieldName)
		}
		if !slices.Equal(o.Aliases, old.Aliases) {
			bump(o.ID, FieldAliases)
		}
		if o.Parent != old.Parent {
			bump(o.ID, FieldParent)
		}
		if o.Owner != old.Owner {
			bump(o.ID, FieldOwner)
		}
		for name, p := range o.Props {
			if q, ok := old.Props[name]; !ok || !sameProp(p, q) {
				bump(o.ID, name)
			}
		}
		for name := range old.Props {
			if _, ok := o.Props[name]; !ok {
				bump(o.ID, name)
			}
		}
	}
	for _, id := range tx.Recycled {
		rec(id).born = v
		if old, ok := base.Object(id); ok {
			bump(old.Location, FieldContents)
		}
	}
	return ns
}

// sameProp reports whether two property slots would read the same to every
// reader.
func sameProp(a, b world.Property) bool {
	return bytes.Equal(a.Value, b.Value) && a.Owner == b.Owner && a.Perms == b.Perms &&
		bytes.Equal(a.Schema, b.Schema) && a.Type == b.Type
}

// ReadSet records the stamps of what an execution read from one snapshot
// (§6, step 1): every property and field that its reads passed through
// (§7.8, "Resolving a selector"). Give it to CommitEffects with the effects
// document, and the writer can tell whether any of it has changed since.
//
// A ReadSet is not safe for concurrent use; each execution has its own.
type ReadSet struct {
	snap   *Snapshot
	stamps map[StampKey]uint64
}

// NewReadSet returns an empty read set for reads of s.
func (s *Snapshot) NewReadSet() *ReadSet {
	return &ReadSet{snap: s, stamps: map[StampKey]uint64{}}
}

// Snapshot returns the snapshot the read set records reads of.
func (r *ReadSet) Snapshot() *Snapshot { return r.snap }

// Field records a read of one of obj's engine-maintained fields, named by
// one of the Field constants: listing obj's contents, for example, is
// Field(obj, FieldContents).
func (r *ReadSet) Field(obj world.ObjID, field string) {
	k := StampKey{obj, field}
	r.stamps[k] = r.snap.stamps.get(k)
}

// Prop records a read of property name as seen from obj. Reading an
// inherited property passes through every object between obj and the one
// whose slot supplies the value (§4.2), so Prop records (o, name) for each
// of them, and (o, parent) for each one the lookup went past, because
// adding an own value lower down, or changing a parent, changes what the
// read sees. If no object on the chain has the property, every object on
// the chain is recorded, so that adding the property anywhere on it makes
// the read stale.
func (r *ReadSet) Prop(obj world.ObjID, name string) {
	w := r.snap.World
	seen := map[world.ObjID]bool{} // guards against a loop, which the invariants forbid anyway
	id := obj
	for !seen[id] {
		seen[id] = true
		r.record(StampKey{id, name})
		o, ok := w.Object(id)
		if !ok {
			return // recycled or never made: its born stamp covers it
		}
		if _, has := o.Props[name]; has || o.Parent == world.Nothing {
			return
		}
		r.record(StampKey{id, FieldParent})
		id = o.Parent
	}
}

func (r *ReadSet) record(k StampKey) { r.stamps[k] = r.snap.stamps.get(k) }

// Keys returns the recorded keys in order.
func (r *ReadSet) Keys() []StampKey {
	keys := slices.Collect(maps.Keys(r.stamps))
	slices.SortFunc(keys, compareKeys)
	return keys
}

// Len returns how many keys are recorded.
func (r *ReadSet) Len() int { return len(r.stamps) }

// Stale returns, in order, the keys of r whose stamps in s differ from the
// ones r recorded: the reads that a commit since r's snapshot has changed.
// An empty result means r is fresh in s. A nil r is always fresh.
func (s *Snapshot) Stale(r *ReadSet) []StampKey {
	if r == nil {
		return nil
	}
	var out []StampKey
	for k, v := range r.stamps {
		if s.stamps.get(k) != v {
			out = append(out, k)
		}
	}
	slices.SortFunc(out, compareKeys)
	return out
}

// Stamp returns the stamp of k in s: the Version of the commit that last
// changed it, or 0 if nothing has since the engine started.
func (s *Snapshot) Stamp(k StampKey) uint64 { return s.stamps.get(k) }
