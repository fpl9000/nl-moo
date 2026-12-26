// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/fpl9000/nl-moo/internal/world"
)

// This file is the part of the store that both implementations share: the
// rows of the §5 tables as Go values, the conversion between a World and
// those rows, and the procedure that writes a CommittedTx. Each store
// supplies only the primitive reads and writes, through the tables
// interface, so the SQLite store and the in-memory fake run the same logic.

// objectRow is one row of the objects table.
type objectRow struct {
	ID       int64
	Parent   int64
	Owner    int64
	Name     string
	Aliases  string // JSON array of strings
	Location int64
	Flags    int64
	Recycled bool
}

// propRow is one row of the properties table. Schema and Type are nil for
// NULL.
type propRow struct {
	Obj    int64
	Name   string
	Value  string // canonical JSON
	Owner  int64
	Perms  int64
	Schema *string
	Type   *string
}

// methodRow is one row of the methods table. Its JSON form, with the
// column names as keys, is what method_versions.method holds: "the whole
// methods row as it stood at this version" (§5).
type methodRow struct {
	Obj       int64   `json:"obj"`
	Name      string  `json:"name"`
	Aliases   string  `json:"aliases"`
	Owner     int64   `json:"owner"`
	Perms     int64   `json:"perms"`
	Signature string  `json:"signature"`
	Rule      *string `json:"rule"`
	RuleFrom  *int64  `json:"rule_from"`
	Body      string  `json:"body"`
	Contract  string  `json:"contract"`
	Care      string  `json:"care"`
	Reads     string  `json:"reads"`
	Budget    int64   `json:"budget"`
	Version   int64   `json:"version"`
}

// playerRow is one row of the players table.
type playerRow struct {
	Obj      int64
	PwHash   string
	Quota    int64
	LastSeen *string
}

// versionRow is one row of the method_versions table.
type versionRow struct {
	Obj     int64
	Name    string
	Version int64
	SavedTS string
	SavedBy int64
	Method  string // methodRow as JSON
}

// eventRow is one row of the events table, without its seq.
type eventRow struct {
	TS        string
	Kind      string
	Actor     *int64
	Room      *int64
	Recipient *int64
	Payload   string
}

// formatTime writes a time the way every TEXT time column holds it: RFC
// 3339 in UTC with as many fractional digits as needed, which also sorts
// correctly as text.
func formatTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// parseTime reads a time written by formatTime.
func parseTime(s string) (time.Time, error) { return time.Parse(time.RFC3339Nano, s) }

// canonicalJSON returns v in the form the store writes JSON values: compact,
// with no insignificant white space, and otherwise byte for byte as given,
// so object keys keep their order. v must be valid JSON.
func canonicalJSON(v []byte) (string, error) {
	var b bytes.Buffer
	if err := json.Compact(&b, v); err != nil {
		return "", fmt.Errorf("%w: invalid JSON value: %v", ErrBadTx, err)
	}
	return b.String(), nil
}

// stringsJSON encodes a list of strings as a JSON array, [] for none. It
// does not escape <, > and &, which encoding/json does by default for the
// sake of HTML, because these values are never put into a web page.
func stringsJSON(list []string) (string, error) {
	if list == nil {
		list = []string{}
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(list); err != nil {
		return "", err
	}
	return string(bytes.TrimRight(b.Bytes(), "\n")), nil
}

// parseStrings decodes a JSON array of strings written by stringsJSON,
// returning nil for an empty array, the form the World keeps.
func parseStrings(s string) ([]string, error) {
	var list []string
	if err := json.Unmarshal([]byte(s), &list); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nil
	}
	return list, nil
}

// nullableID turns world.Nothing into NULL for the events table's actor,
// room and recipient columns.
func nullableID(id world.ObjID) *int64 {
	if id == world.Nothing {
		return nil
	}
	n := int64(id)
	return &n
}

// idOrNothing is the inverse of nullableID.
func idOrNothing(p *int64) world.ObjID {
	if p == nil {
		return world.Nothing
	}
	return world.ObjID(*p)
}

// optString turns "" into NULL.
func optString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// strOrEmpty is the inverse of optString.
func strOrEmpty(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// ---------------------------------------------------------------------------
// From a World to rows.

// objectToRows returns the rows that record o: its objects row, a
// properties row for each slot and a methods row for each method, in name
// order so that the same object always gives the same rows.
func objectToRows(o *world.Object) (objectRow, []propRow, []methodRow, error) {
	aliases, err := stringsJSON(o.Aliases)
	if err != nil {
		return objectRow{}, nil, nil, err
	}
	or := objectRow{
		ID: int64(o.ID), Parent: int64(o.Parent), Owner: int64(o.Owner), Name: o.Name,
		Aliases: aliases, Location: int64(o.Location), Flags: int64(o.Flags),
	}
	var props []propRow
	for _, name := range sortedKeys(o.Props) {
		p := o.Props[name]
		value, err := canonicalJSON(p.Value)
		if err != nil {
			return objectRow{}, nil, nil, fmt.Errorf("%v.%s: %w", o.ID, name, err)
		}
		pr := propRow{Obj: int64(o.ID), Name: name, Value: value, Owner: int64(p.Owner), Perms: int64(p.Perms), Type: optString(p.Type)}
		// A schema of JSON null means "no schema", as an absent one does.
		if s := bytes.TrimSpace(p.Schema); len(s) > 0 && !bytes.Equal(s, []byte("null")) {
			schema, err := canonicalJSON(s)
			if err != nil {
				return objectRow{}, nil, nil, fmt.Errorf("schema of %v.%s: %w", o.ID, name, err)
			}
			pr.Schema = &schema
		}
		props = append(props, pr)
	}
	var methods []methodRow
	for _, key := range sortedKeys(o.Methods) {
		m := o.Methods[key]
		mr, err := methodToRow(o.ID, &m)
		if err != nil {
			return objectRow{}, nil, nil, fmt.Errorf("%v:%s: %w", o.ID, m.Name, err)
		}
		methods = append(methods, mr)
	}
	return or, props, methods, nil
}

// methodToRow converts one method of obj to its methods row.
func methodToRow(obj world.ObjID, m *world.Method) (methodRow, error) {
	aliases, err := stringsJSON(m.Aliases)
	if err != nil {
		return methodRow{}, err
	}
	reads, err := stringsJSON(m.Reads)
	if err != nil {
		return methodRow{}, err
	}
	contract, err := canonicalJSON(m.Contract)
	if err != nil {
		return methodRow{}, err
	}
	mr := methodRow{
		Obj: int64(obj), Name: m.Name, Aliases: aliases, Owner: int64(m.Owner),
		Perms: int64(m.Perms), Signature: m.Signature, Body: m.Body, Contract: contract,
		Care: string(m.Care), Reads: reads, Budget: int64(m.Budget), Version: int64(m.Version),
	}
	if r := bytes.TrimSpace(m.Rule); len(r) > 0 && !bytes.Equal(r, []byte("null")) {
		rule, err := canonicalJSON(r)
		if err != nil {
			return methodRow{}, err
		}
		mr.Rule = &rule
	}
	if m.RuleFrom != 0 {
		rf := int64(m.RuleFrom)
		mr.RuleFrom = &rf
	}
	return mr, nil
}

// accountToRow converts p's account to its players row.
func accountToRow(p world.PlayerID, a world.Account) playerRow {
	return playerRow{Obj: int64(p), PwHash: a.PwHash, Quota: int64(a.Quota), LastSeen: optString(a.LastSeen)}
}

// ---------------------------------------------------------------------------
// From rows to a World.

// buildWorld turns the rows of the objects, properties, methods and players
// tables into a World, and checks every invariant over it. Rows may come in
// any order. The next object number is one more than the highest number in
// the objects table, live or recycled, because every object ever created
// keeps its row (recycling only marks it), so no number is reused.
//
// versions holds the highest version that method_versions keeps for each
// (object, name). The world numbers a method saved again after @rmmethod
// above it (world.MethodVersionFloor; §5, "Rebuilding a past prompt").
func buildWorld(objs []objectRow, props []propRow, methods []methodRow, players []playerRow, versions []versionMax) (*world.World, error) {
	byID := make(map[int64]*world.Object)
	var live []*world.Object
	var recycled []world.ObjID
	next := world.ObjID(0)
	for _, r := range objs {
		if world.ObjID(r.ID) >= next {
			next = world.ObjID(r.ID) + 1
		}
		if r.Recycled {
			recycled = append(recycled, world.ObjID(r.ID))
			continue
		}
		aliases, err := parseStrings(r.Aliases)
		if err != nil {
			return nil, fmt.Errorf("%w: aliases of #%d: %v", world.ErrInconsistent, r.ID, err)
		}
		o := &world.Object{
			ID: world.ObjID(r.ID), Parent: world.ObjID(r.Parent), Owner: world.ObjID(r.Owner),
			Name: r.Name, Aliases: aliases, Location: world.ObjID(r.Location), Flags: world.ObjFlags(r.Flags),
			Props: map[string]world.Property{}, Methods: map[string]world.Method{},
		}
		byID[r.ID] = o
		live = append(live, o)
	}
	for _, r := range props {
		o := byID[r.Obj]
		if o == nil {
			return nil, fmt.Errorf("%w: property %q of #%d, which is not a live object", world.ErrInconsistent, r.Name, r.Obj)
		}
		p := world.Property{
			Value: world.JSONValue(r.Value), Owner: world.ObjID(r.Owner),
			Perms: world.PropPerms(r.Perms), Type: strOrEmpty(r.Type),
		}
		if r.Schema != nil {
			p.Schema = world.JSONValue(*r.Schema)
		}
		o.Props[r.Name] = p
	}
	for _, r := range methods {
		o := byID[r.Obj]
		if o == nil {
			return nil, fmt.Errorf("%w: method %q of #%d, which is not a live object", world.ErrInconsistent, r.Name, r.Obj)
		}
		m, err := rowToMethod(r)
		if err != nil {
			return nil, fmt.Errorf("%w: method %q of #%d: %v", world.ErrInconsistent, r.Name, r.Obj, err)
		}
		key := world.MethodKey(m.Name)
		if _, dup := o.Methods[key]; dup {
			return nil, fmt.Errorf("%w: #%d has two methods named %q, ignoring case", world.ErrInconsistent, r.Obj, m.Name)
		}
		o.Methods[key] = m
	}
	accounts := make(map[world.PlayerID]world.Account)
	for _, r := range players {
		accounts[world.ObjID(r.Obj)] = world.Account{PwHash: r.PwHash, Quota: int(r.Quota), LastSeen: strOrEmpty(r.LastSeen)}
	}
	w, err := world.LoadWithAccounts(live, recycled, next, accounts)
	if err != nil {
		return nil, err
	}
	for _, v := range versions {
		w.SetMethodVersionFloor(world.ObjID(v.Obj), v.Name, int(v.Version))
	}
	return w, nil
}

// versionMax is the highest version method_versions holds for one
// (object, name) pair.
type versionMax struct {
	Obj     int64
	Name    string
	Version int64
}

// rowToMethod converts a methods row back to a Method.
// versionToMethod decodes a method_versions.method value, the methods row
// as JSON (methodRow), into the method it records.
func versionToMethod(body string) (world.Method, error) {
	var r methodRow
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		return world.Method{}, fmt.Errorf("store: a method_versions row is not a methods row: %w", err)
	}
	return rowToMethod(r)
}

func rowToMethod(r methodRow) (world.Method, error) {
	aliases, err := parseStrings(r.Aliases)
	if err != nil {
		return world.Method{}, fmt.Errorf("aliases: %v", err)
	}
	reads, err := parseStrings(r.Reads)
	if err != nil {
		return world.Method{}, fmt.Errorf("reads: %v", err)
	}
	m := world.Method{
		Name: r.Name, Aliases: aliases, Signature: r.Signature, Owner: world.ObjID(r.Owner),
		Perms: world.MethodPerms(r.Perms), Body: r.Body, Contract: world.JSONValue(r.Contract),
		Care: world.CareLevel(r.Care), Reads: reads, Budget: int(r.Budget), Version: int(r.Version),
	}
	if r.Rule != nil {
		m.Rule = world.JSONValue(*r.Rule)
	}
	if r.RuleFrom != nil {
		m.RuleFrom = int(*r.RuleFrom)
	}
	return m, nil
}

// ---------------------------------------------------------------------------
// Writing a transaction.

// tables is what a store must provide for writeTx: the primitive writes and
// reads on its tables, within one open transaction. The store wraps a call
// of writeTx in that transaction and commits it only if writeTx succeeds.
type tables interface {
	// putObject inserts or replaces an objects row.
	putObject(r objectRow) error
	// clearSlots deletes every properties and methods row of obj.
	clearSlots(obj int64) error
	putProp(r propRow) error
	putMethod(r methodRow) error
	// version returns the method_versions row's method JSON, and whether
	// the row exists.
	version(obj int64, name string, version int64) (string, bool, error)
	putVersion(r versionRow) error
	// recycle marks obj's objects row recycled, making a row that records
	// only the number if obj has none (it was created since the last
	// commit).
	recycle(obj int64) error
	putPlayer(r playerRow) error
	// appendEvent adds an events row and returns its seq.
	appendEvent(r eventRow) (int64, error)
	// nextID returns one more than the highest id in objects, or 0.
	nextID() (int64, error)
	// failpoint lets a test make the transaction fail at a named stage.
	failpoint(stage string) error
}

// writeTx writes tx through t: the objects, their property and method rows
// and any new method versions, then the recycled objects, the accounts, and
// last the events. It returns the events' sequence numbers. Nothing it
// writes is visible to anyone unless the caller then commits t's
// transaction, so a failure anywhere leaves the database as it was.
func writeTx(t tables, tx *world.CommittedTx) ([]int64, error) {
	when := tx.Time
	if when.IsZero() {
		return nil, fmt.Errorf("%w: no commit time", ErrBadTx)
	}
	for i := range tx.Events {
		if err := tx.Events[i].Check(); err != nil {
			return nil, fmt.Errorf("%w: event %d: %v", ErrBadTx, i, err)
		}
	}

	for _, o := range tx.Objects {
		or, props, methods, err := objectToRows(o)
		if err != nil {
			return nil, err
		}
		if err := t.putObject(or); err != nil {
			return nil, err
		}
		// The object's slots are rewritten whole: deleting them first
		// removes any slot the object no longer has.
		if err := t.clearSlots(or.ID); err != nil {
			return nil, err
		}
		for _, p := range props {
			if err := t.putProp(p); err != nil {
				return nil, err
			}
		}
		for _, m := range methods {
			if err := t.putMethod(m); err != nil {
				return nil, err
			}
			if err := saveVersion(t, m, tx); err != nil {
				return nil, err
			}
		}
	}
	if err := t.failpoint("objects"); err != nil {
		return nil, err
	}

	for _, id := range tx.Recycled {
		if err := t.recycle(int64(id)); err != nil {
			return nil, err
		}
		if err := t.clearSlots(int64(id)); err != nil {
			return nil, err
		}
	}
	for _, id := range sortedIDs(tx.Accounts) {
		if err := t.putPlayer(accountToRow(id, tx.Accounts[id])); err != nil {
			return nil, err
		}
	}
	if err := t.failpoint("state"); err != nil {
		return nil, err
	}

	seqs := make([]int64, len(tx.Events))
	for i, e := range tx.Events {
		ts := e.Time
		if ts.IsZero() {
			ts = when
		}
		payload, err := canonicalJSON(e.Payload)
		if err != nil {
			return nil, err
		}
		seq, err := t.appendEvent(eventRow{
			TS: formatTime(ts), Kind: e.Kind, Actor: nullableID(e.Actor),
			Room: nullableID(e.Room), Recipient: nullableID(e.Recipient), Payload: payload,
		})
		if err != nil {
			return nil, err
		}
		seqs[i] = seq
	}
	if err := t.failpoint("events"); err != nil {
		return nil, err
	}

	// The next object number is not stored; it is derived from the rows
	// (buildWorld). Checking it here catches a transaction that created an
	// object without writing it, which would otherwise come back after a
	// restart as a reused number.
	next, err := t.nextID()
	if err != nil {
		return nil, err
	}
	if world.ObjID(next) != tx.NextID {
		return nil, fmt.Errorf("%w: the transaction says the next object is %v, but its rows say #%d", ErrBadTx, tx.NextID, next)
	}
	return seqs, nil
}

// saveVersion records m in method_versions if its version is new (§5:
// "Saving a method writes its new method_versions row in the same
// transaction that bumps methods.version"). A version already recorded
// must be the same method, or the version number has been reused.
func saveVersion(t tables, m methodRow, tx *world.CommittedTx) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	stored, ok, err := t.version(m.Obj, m.Name, m.Version)
	if err != nil {
		return err
	}
	if ok {
		if stored != string(b) {
			return fmt.Errorf("%w: #%d:%s version %d", ErrVersionReused, m.Obj, m.Name, m.Version)
		}
		return nil
	}
	if tx.SavedBy == world.Nothing {
		return fmt.Errorf("%w: #%d:%s version %d is new, but the transaction names no one who saved it", ErrBadTx, m.Obj, m.Name, m.Version)
	}
	return t.putVersion(versionRow{
		Obj: m.Obj, Name: m.Name, Version: m.Version,
		SavedTS: formatTime(tx.Time), SavedBy: int64(tx.SavedBy), Method: string(b),
	})
}

// sortedKeys returns a string-keyed map's keys in order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// sortedIDs returns an ObjID-keyed map's keys in order.
func sortedIDs[V any](m map[world.ObjID]V) []world.ObjID {
	ids := make([]world.ObjID, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}
