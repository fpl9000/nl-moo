// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package store

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/fpl9000/nl-moo/internal/world"
)

// Memory is the in-memory fake of the Store interface (§14.2), for tests
// that need a store but not a database. It keeps the rows of the §5 tables
// in maps and commits through the same writeTx and buildWorld code as the
// SQLite store, so it accepts and refuses exactly the same transactions and
// gives back exactly the same worlds.
//
// A commit works on a copy of the tables and replaces the originals only if
// every write succeeds, which gives the same all-or-nothing behavior as an
// SQLite transaction. Copying every table per commit costs time in
// proportion to the world, which is fine for a test fake.
type Memory struct {
	mu   sync.Mutex
	t    memTables
	exec map[string]executionRow
	snap map[string][]byte

	// Fail, when set, is called at each named stage of a commit (see
	// writeTx); an error from it aborts the commit.
	Fail func(stage string) error
}

// memTables are the world-state tables and the event log.
type memTables struct {
	objects  map[int64]objectRow
	props    map[int64]map[string]propRow
	methods  map[int64]map[string]methodRow
	versions map[versionKey]versionRow
	players  map[int64]playerRow
	events   []eventRow // events[i] has seq i+1
	fail     func(string) error
}

type versionKey struct {
	obj     int64
	name    string
	version int64
}

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory {
	return &Memory{
		t: memTables{
			objects:  map[int64]objectRow{},
			props:    map[int64]map[string]propRow{},
			methods:  map[int64]map[string]methodRow{},
			versions: map[versionKey]versionRow{},
			players:  map[int64]playerRow{},
		},
		exec: map[string]executionRow{},
		snap: map[string][]byte{},
	}
}

// clone copies the tables deeply enough that writing the copy leaves the
// original unchanged. Rows are plain values, so copying the maps that hold
// them suffices, one level down for the per-object maps.
func (t *memTables) clone() memTables {
	c := memTables{
		objects:  maps.Clone(t.objects),
		props:    make(map[int64]map[string]propRow, len(t.props)),
		methods:  make(map[int64]map[string]methodRow, len(t.methods)),
		versions: maps.Clone(t.versions),
		players:  maps.Clone(t.players),
		events:   slices.Clone(t.events),
	}
	for k, v := range t.props {
		c.props[k] = maps.Clone(v)
	}
	for k, v := range t.methods {
		c.methods[k] = maps.Clone(v)
	}
	return c
}

// LoadWorld builds the World from the stored rows.
func (m *Memory) LoadWorld(ctx context.Context) (*world.World, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var (
		objs    []objectRow
		props   []propRow
		methods []methodRow
		players []playerRow
	)
	for _, id := range slices.Sorted(maps.Keys(m.t.objects)) {
		objs = append(objs, m.t.objects[id])
		for _, name := range sortedKeys(m.t.props[id]) {
			props = append(props, m.t.props[id][name])
		}
		for _, name := range sortedKeys(m.t.methods[id]) {
			methods = append(methods, m.t.methods[id][name])
		}
	}
	for _, id := range slices.Sorted(maps.Keys(m.t.players)) {
		players = append(players, m.t.players[id])
	}
	// The highest version kept for each (object, name), like the SQLite
	// store's GROUP BY query.
	type pair struct {
		obj  int64
		name string
	}
	top := map[pair]int64{}
	for k := range m.t.versions {
		key := pair{k.obj, k.name}
		top[key] = max(top[key], k.version)
	}
	var versions []versionMax
	for k, v := range top {
		versions = append(versions, versionMax{Obj: k.obj, Name: k.name, Version: v})
	}
	w, err := buildWorld(objs, props, methods, players, versions)
	if err != nil {
		return nil, fmt.Errorf("store: loading the world: %w", err)
	}
	return w, nil
}

// Commit writes tx to a copy of the tables and keeps the copy only if
// everything succeeded.
func (m *Memory) Commit(ctx context.Context, tx *world.CommittedTx) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	work := m.t.clone()
	work.fail = m.Fail
	seqs, err := writeTx(&work, tx)
	if err != nil {
		return fmt.Errorf("store: commit: %w", err)
	}
	work.fail = nil
	m.t = work
	for i := range tx.Events {
		tx.Events[i].Seq = seqs[i]
	}
	return nil
}

func (t *memTables) putObject(r objectRow) error {
	r.Recycled = false
	t.objects[r.ID] = r
	return nil
}

func (t *memTables) clearSlots(obj int64) error {
	delete(t.props, obj)
	delete(t.methods, obj)
	return nil
}

func (t *memTables) putProp(r propRow) error {
	if t.props[r.Obj] == nil {
		t.props[r.Obj] = map[string]propRow{}
	}
	if _, dup := t.props[r.Obj][r.Name]; dup {
		return fmt.Errorf("store: duplicate property row #%d.%s", r.Obj, r.Name)
	}
	t.props[r.Obj][r.Name] = r
	return nil
}

func (t *memTables) putMethod(r methodRow) error {
	if t.methods[r.Obj] == nil {
		t.methods[r.Obj] = map[string]methodRow{}
	}
	if _, dup := t.methods[r.Obj][r.Name]; dup {
		return fmt.Errorf("store: duplicate method row #%d:%s", r.Obj, r.Name)
	}
	t.methods[r.Obj][r.Name] = r
	return nil
}

func (t *memTables) version(obj int64, name string, version int64) (string, bool, error) {
	r, ok := t.versions[versionKey{obj, name, version}]
	return r.Method, ok, nil
}

func (t *memTables) putVersion(r versionRow) error {
	t.versions[versionKey{r.Obj, r.Name, r.Version}] = r
	return nil
}

func (t *memTables) recycle(obj int64) error {
	r, ok := t.objects[obj]
	if !ok {
		r = objectRow{ID: obj, Owner: -1, Parent: -1, Location: -1, Aliases: "[]"}
	}
	r.Recycled = true
	t.objects[obj] = r
	return nil
}

func (t *memTables) putPlayer(r playerRow) error {
	t.players[r.Obj] = r
	return nil
}

func (t *memTables) appendEvent(r eventRow) (int64, error) {
	t.events = append(t.events, r)
	return int64(len(t.events)), nil
}

func (t *memTables) nextID() (int64, error) {
	next := int64(0)
	for id := range t.objects {
		next = max(next, id+1)
	}
	return next, nil
}

func (t *memTables) failpoint(stage string) error {
	if t.fail == nil {
		return nil
	}
	return t.fail(stage)
}

// AppendExecution adds one execution record.
func (m *Memory) AppendExecution(ctx context.Context, rec Execution) error {
	r, err := executionToRow(rec)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, dup := m.exec[r.ID]; dup {
		return fmt.Errorf("store: appending execution %s: duplicate id", r.ID)
	}
	m.exec[r.ID] = r
	return nil
}

// Execution reads back one execution record.
func (m *Memory) Execution(ctx context.Context, id string) (Execution, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.exec[id]
	if !ok {
		return Execution{}, fmt.Errorf("%w: execution %s", ErrNotFound, id)
	}
	return rowToExecution(r)
}

// PutSnapshot stores body under hash unless the hash is already present.
func (m *Memory) PutSnapshot(ctx context.Context, hash string, body []byte) error {
	if hash == "" || body == nil {
		return fmt.Errorf("%w: a snapshot needs a hash and a body", ErrBadTx)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.snap[hash]; !ok {
		m.snap[hash] = slices.Clone(body)
	}
	return nil
}

// Snapshot reads back the body stored under hash.
func (m *Memory) Snapshot(ctx context.Context, hash string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.snap[hash]
	if !ok {
		return nil, fmt.Errorf("%w: snapshot %s", ErrNotFound, hash)
	}
	return slices.Clone(b), nil
}

// MethodVersion reads back one saved version of a method (Store).
func (m *Memory) MethodVersion(ctx context.Context, obj world.ObjID, name string, version int) (world.Method, error) {
	m.mu.Lock()
	body, ok, _ := m.t.version(int64(obj), name, int64(version))
	m.mu.Unlock()
	if !ok {
		return world.Method{}, fmt.Errorf("%w: version %d of %v:%s", ErrNotFound, version, obj, name)
	}
	return versionToMethod(body)
}

// EventsSince returns at most limit events after seq after, in order.
func (m *Memory) EventsSince(ctx context.Context, after int64, limit int) ([]world.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []world.Event
	for i := after; i < int64(len(m.t.events)) && len(out) < limit; i++ {
		if i < 0 {
			continue
		}
		e, err := rowToEvent(i+1, m.t.events[i])
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// RecipientEventsSince implements Store.
func (m *Memory) RecipientEventsSince(ctx context.Context, recipient world.ObjID, kind string, since time.Time, limit int) ([]world.Event, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := len(m.t.events)
	next := func() (world.Event, bool, error) {
		for i > 0 {
			i--
			r := m.t.events[i]
			if r.Kind != kind || r.Recipient == nil || *r.Recipient != int64(recipient) {
				continue
			}
			e, err := rowToEvent(int64(i+1), r)
			return e, err == nil, err
		}
		return world.Event{}, false, nil
	}
	return newestSince(next, since, limit)
}

// Close does nothing; it is here to satisfy Store.
func (m *Memory) Close() error { return nil }
