// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/fpl9000/nl-moo/internal/world"

	// The blank import registers modernc.org/sqlite with database/sql under
	// the driver name "sqlite". It is SQLite translated to pure Go, so no C
	// compiler is needed to build nl-moo on either Windows or Linux.
	_ "modernc.org/sqlite"
)

// SQLite is the store of design §5: one SQLite database in WAL mode. Use
// Create for a new world, Open for an existing one, and OpenMemory for an
// in-memory database in tests.
type SQLite struct {
	db *sql.DB

	// fail, when set by a test, is called at each named stage of a commit
	// (see writeTx); an error from it aborts the commit, which shows that a
	// failure partway through leaves nothing written.
	fail func(stage string) error
}

// Options adjust how Open opens a database.
type Options struct {
	// ReadOnly opens the database so that nothing can write to it, as
	// nl-moo dump does. A read-only open never migrates the schema, so it
	// refuses a database whose schema is older than SchemaVersion.
	ReadOnly bool
}

// The connection settings, applied by the driver to every connection it
// opens, as "_pragma" parameters of the data source name:
//
//   - busy_timeout: wait up to five seconds for a lock rather than failing
//     at once, which matters only if two processes open one world (nl-moo
//     dump while the server runs, say).
//   - journal_mode WAL: the write-ahead log of §5, so readers never block
//     the writer and a commit is one append to the log.
//   - synchronous FULL: a commit is on disk when Commit returns, even if
//     the power fails, which is what §5's "durable single-writer
//     transactions" means. NORMAL would be faster and could lose the last
//     few commits in a power cut.
const (
	pragmaBusy     = "_pragma=busy_timeout(5000)"
	pragmaWAL      = "_pragma=journal_mode(WAL)"
	pragmaSync     = "_pragma=synchronous(FULL)"
	pragmaReadOnly = "_pragma=query_only(1)"
)

// dsn builds the driver's data source name for a database file. The driver
// takes everything after the first "?" as parameters, so a path holding a
// "?" cannot be named this way and is refused.
func dsn(path string, readOnly bool) (string, error) {
	if path == "" || strings.Contains(path, "?") {
		return "", fmt.Errorf("store: unusable database path %q", path)
	}
	params := []string{pragmaBusy}
	if readOnly {
		params = append(params, pragmaReadOnly)
	} else {
		params = append(params, pragmaWAL, pragmaSync)
	}
	return path + "?" + strings.Join(params, "&"), nil
}

// Create makes a new world database at path, which must not exist yet, with
// the current schema. If anything fails, it removes what it made.
func Create(ctx context.Context, path string) (*SQLite, error) {
	source, err := dsn(path, false)
	if err != nil {
		return nil, err
	}
	// O_EXCL makes creating the file fail if it already exists, so two
	// nl-moo init commands cannot both think they made the world. SQLite
	// treats an empty file as an empty database.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("store: creating %s: %w", path, err)
	}
	f.Close()
	s, err := openDB(source, 0)
	if err == nil {
		err = s.migrate(ctx, true)
		if err != nil {
			s.Close()
		}
	}
	if err != nil {
		removeDB(path)
		return nil, err
	}
	return s, nil
}

// removeDB deletes a database file and the WAL and shared-memory files
// SQLite keeps beside it in WAL mode.
func removeDB(path string) {
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		os.Remove(p)
	}
}

// Remove deletes the database at path and the files SQLite keeps beside it.
// nl-moo init uses it to clean up after a failure.
func Remove(path string) { removeDB(path) }

// Open opens the existing world database at path. It refuses a file that
// does not exist (SQLite would otherwise create an empty one), one that is
// not an NL-MOO database, and one whose schema is newer than this build
// understands. A database with an older schema is migrated, unless opts
// asks for a read-only open.
func Open(ctx context.Context, path string, opts Options) (*SQLite, error) {
	source, err := dsn(path, opts.ReadOnly)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("store: opening %s: %w", path, err)
	}
	s, err := openDB(source, 0)
	if err != nil {
		return nil, err
	}
	if err := s.migrate(ctx, !opts.ReadOnly); err != nil {
		s.Close()
		return nil, fmt.Errorf("store: %s: %w", path, err)
	}
	return s, nil
}

// OpenMemory returns a store over a new, empty in-memory SQLite database
// with the current schema, for tests: it leaves no files behind. An
// in-memory database belongs to one connection, so the pool is limited to
// that one.
func OpenMemory(ctx context.Context) (*SQLite, error) {
	s, err := openDB(":memory:", 1)
	if err != nil {
		return nil, err
	}
	if err := s.migrate(ctx, true); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// openDB opens a database/sql handle. maxConns limits the connection pool;
// 0 leaves it unlimited.
func openDB(source string, maxConns int) (*SQLite, error) {
	db, err := sql.Open("sqlite", source)
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	if maxConns > 0 {
		db.SetMaxOpenConns(maxConns)
	}
	// sql.Open does not connect; Ping does, so an unreadable file is
	// reported here rather than at the first query.
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: %w", err)
	}
	return &SQLite{db: db}, nil
}

// migrate checks the database's identity and schema version, and brings an
// older schema up to SchemaVersion when write is true. A brand-new database
// (application_id and user_version both 0, and no tables) counts as
// version 0 of an NL-MOO database.
func (s *SQLite) migrate(ctx context.Context, write bool) error {
	var appID, version, tables int
	if err := s.db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&appID); err != nil {
		return err
	}
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&tables); err != nil {
		return err
	}
	fresh := appID == 0 && version == 0 && tables == 0
	switch {
	case !fresh && appID != applicationID:
		return errors.New("not an NL-MOO world database")
	case version > SchemaVersion:
		return fmt.Errorf("the database has schema version %d, newer than this nl-moo's %d", version, SchemaVersion)
	case version == SchemaVersion:
		return nil
	case !write:
		return fmt.Errorf("the database has schema version %d and needs upgrading to %d, which a read-only open cannot do", version, SchemaVersion)
	}

	// Each migration runs in its own transaction with the version bump, so
	// an interrupted upgrade leaves the database at a version it really
	// has. SQLite allows schema changes and both pragmas inside a
	// transaction.
	for v := version; v < SchemaVersion; v++ {
		err := s.inTx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, migrations[v]); err != nil {
				return fmt.Errorf("migrating the schema to version %d: %w", v+1, err)
			}
			if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", v+1)); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA application_id = %d", applicationID))
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// inTx runs f in a transaction and commits it if f succeeds, or rolls it
// back if f fails.
func (s *SQLite) inTx(ctx context.Context, f func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := f(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// Close closes the database.
func (s *SQLite) Close() error { return s.db.Close() }

// SchemaVersion returns the database's schema version (PRAGMA user_version).
func (s *SQLite) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v)
	return v, err
}

// LoadWorld reads every table that holds world state and builds the World.
func (s *SQLite) LoadWorld(ctx context.Context) (*world.World, error) {
	var (
		objs     []objectRow
		props    []propRow
		methods  []methodRow
		players  []playerRow
		versions []versionMax
	)
	// One read transaction, so the four reads see one consistent state
	// even if another process commits meanwhile.
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		err := queryRows(ctx, tx, `SELECT id, parent, owner, name, aliases, location, flags, recycled FROM objects ORDER BY id`,
			func(r *sql.Rows) error {
				var o objectRow
				err := r.Scan(&o.ID, &o.Parent, &o.Owner, &o.Name, &o.Aliases, &o.Location, &o.Flags, &o.Recycled)
				objs = append(objs, o)
				return err
			})
		if err != nil {
			return err
		}
		err = queryRows(ctx, tx, `SELECT obj, name, value, owner, perms, schema, type FROM properties ORDER BY obj, name`,
			func(r *sql.Rows) error {
				var p propRow
				err := r.Scan(&p.Obj, &p.Name, &p.Value, &p.Owner, &p.Perms, &p.Schema, &p.Type)
				props = append(props, p)
				return err
			})
		if err != nil {
			return err
		}
		err = queryRows(ctx, tx, `SELECT obj, name, aliases, owner, perms, signature, rule, rule_from, body,
				contract, care, reads, budget, version FROM methods ORDER BY obj, name`,
			func(r *sql.Rows) error {
				var m methodRow
				err := r.Scan(&m.Obj, &m.Name, &m.Aliases, &m.Owner, &m.Perms, &m.Signature, &m.Rule, &m.RuleFrom,
					&m.Body, &m.Contract, &m.Care, &m.Reads, &m.Budget, &m.Version)
				methods = append(methods, m)
				return err
			})
		if err != nil {
			return err
		}
		err = queryRows(ctx, tx, `SELECT obj, pw_hash, quota, last_seen FROM players ORDER BY obj`,
			func(r *sql.Rows) error {
				var p playerRow
				err := r.Scan(&p.Obj, &p.PwHash, &p.Quota, &p.LastSeen)
				players = append(players, p)
				return err
			})
		if err != nil {
			return err
		}
		// The highest version kept for each method name, so that a method
		// saved again after @rmmethod continues its numbering (§5).
		return queryRows(ctx, tx, `SELECT obj, name, MAX(version) FROM method_versions GROUP BY obj, name ORDER BY obj, name`,
			func(r *sql.Rows) error {
				var v versionMax
				err := r.Scan(&v.Obj, &v.Name, &v.Version)
				versions = append(versions, v)
				return err
			})
	})
	if err != nil {
		return nil, fmt.Errorf("store: loading the world: %w", err)
	}
	w, err := buildWorld(objs, props, methods, players, versions)
	if err != nil {
		return nil, fmt.Errorf("store: loading the world: %w", err)
	}
	return w, nil
}

// queryRows runs a query and calls scan for each result row.
func queryRows(ctx context.Context, tx *sql.Tx, query string, scan func(*sql.Rows) error) error {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Commit writes tx in one SQLite transaction (see writeTx).
func (s *SQLite) Commit(ctx context.Context, tx *world.CommittedTx) error {
	var seqs []int64
	err := s.inTx(ctx, func(sqlTx *sql.Tx) error {
		var err error
		seqs, err = writeTx(&sqlTables{ctx: ctx, tx: sqlTx, fail: s.fail}, tx)
		return err
	})
	if err != nil {
		return fmt.Errorf("store: commit: %w", err)
	}
	// Only now, with the transaction committed, do the numbers mean
	// anything.
	for i := range tx.Events {
		tx.Events[i].Seq = seqs[i]
	}
	return nil
}

// sqlTables implements tables over an open SQLite transaction.
type sqlTables struct {
	ctx  context.Context
	tx   *sql.Tx
	fail func(string) error
}

func (t *sqlTables) exec(query string, args ...any) error {
	_, err := t.tx.ExecContext(t.ctx, query, args...)
	return err
}

func (t *sqlTables) putObject(r objectRow) error {
	// An upsert: insert the row, or, if an object with that id exists,
	// replace its columns. Writing a live object also clears recycled.
	return t.exec(`INSERT INTO objects (id, parent, owner, name, aliases, location, flags, recycled)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT (id) DO UPDATE SET parent = excluded.parent, owner = excluded.owner,
			name = excluded.name, aliases = excluded.aliases, location = excluded.location,
			flags = excluded.flags, recycled = 0`,
		r.ID, r.Parent, r.Owner, r.Name, r.Aliases, r.Location, r.Flags)
}

func (t *sqlTables) clearSlots(obj int64) error {
	if err := t.exec(`DELETE FROM properties WHERE obj = ?`, obj); err != nil {
		return err
	}
	return t.exec(`DELETE FROM methods WHERE obj = ?`, obj)
}

func (t *sqlTables) putProp(r propRow) error {
	return t.exec(`INSERT INTO properties (obj, name, value, owner, perms, schema, type) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		r.Obj, r.Name, r.Value, r.Owner, r.Perms, r.Schema, r.Type)
}

func (t *sqlTables) putMethod(r methodRow) error {
	return t.exec(`INSERT INTO methods (obj, name, aliases, owner, perms, signature, rule, rule_from, body,
			contract, care, reads, budget, version) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Obj, r.Name, r.Aliases, r.Owner, r.Perms, r.Signature, r.Rule, r.RuleFrom, r.Body,
		r.Contract, r.Care, r.Reads, r.Budget, r.Version)
}

func (t *sqlTables) version(obj int64, name string, version int64) (string, bool, error) {
	var m string
	err := t.tx.QueryRowContext(t.ctx, `SELECT method FROM method_versions WHERE obj = ? AND name = ? AND version = ?`,
		obj, name, version).Scan(&m)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return m, err == nil, err
}

func (t *sqlTables) putVersion(r versionRow) error {
	return t.exec(`INSERT INTO method_versions (obj, name, version, saved_ts, saved_by, method) VALUES (?, ?, ?, ?, ?, ?)`,
		r.Obj, r.Name, r.Version, r.SavedTS, r.SavedBy, r.Method)
}

func (t *sqlTables) recycle(obj int64) error {
	// An object created and recycled since the last commit has no row yet,
	// so it gets one that records only its number, which keeps that
	// number from ever being handed out again.
	return t.exec(`INSERT INTO objects (id, owner, name, recycled) VALUES (?, -1, '', 1)
		ON CONFLICT (id) DO UPDATE SET recycled = 1`, obj)
}

func (t *sqlTables) putPlayer(r playerRow) error {
	return t.exec(`INSERT INTO players (obj, pw_hash, quota, last_seen) VALUES (?, ?, ?, ?)
		ON CONFLICT (obj) DO UPDATE SET pw_hash = excluded.pw_hash, quota = excluded.quota,
			last_seen = excluded.last_seen`,
		r.Obj, r.PwHash, r.Quota, r.LastSeen)
}

func (t *sqlTables) appendEvent(r eventRow) (int64, error) {
	res, err := t.tx.ExecContext(t.ctx, `INSERT INTO events (ts, kind, actor, room, recipient, payload) VALUES (?, ?, ?, ?, ?, ?)`,
		r.TS, r.Kind, r.Actor, r.Room, r.Recipient, r.Payload)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (t *sqlTables) nextID() (int64, error) {
	var n int64
	err := t.tx.QueryRowContext(t.ctx, `SELECT COALESCE(MAX(id), -1) + 1 FROM objects`).Scan(&n)
	return n, err
}

func (t *sqlTables) failpoint(stage string) error {
	if t.fail == nil {
		return nil
	}
	return t.fail(stage)
}

// AppendExecution adds one row to the executions table.
func (s *SQLite) AppendExecution(ctx context.Context, rec Execution) error {
	r, err := executionToRow(rec)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO executions (id, invocation, parent, seq, ts, method_obj, method_name,
			method_ver, model, snapshot_ref, prompt_tmpl, raw_output, effects, verdict, inputs,
			in_tokens, out_tokens, latency_ms) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.Invocation, r.Parent, r.Seq, r.TS, r.MethodObj, r.MethodName, r.MethodVer, r.Model,
		r.SnapshotRef, r.PromptTmpl, r.RawOutput, r.Effects, r.Verdict, r.Inputs,
		r.InTokens, r.OutTokens, r.LatencyMS)
	if err != nil {
		return fmt.Errorf("store: appending execution %s: %w", rec.ID, err)
	}
	return nil
}

// Execution reads back one executions row.
func (s *SQLite) Execution(ctx context.Context, id string) (Execution, error) {
	var r executionRow
	err := s.db.QueryRowContext(ctx, `SELECT id, invocation, parent, seq, ts, method_obj, method_name, method_ver,
			model, snapshot_ref, prompt_tmpl, raw_output, effects, verdict, inputs, in_tokens, out_tokens,
			latency_ms FROM executions WHERE id = ?`, id).Scan(
		&r.ID, &r.Invocation, &r.Parent, &r.Seq, &r.TS, &r.MethodObj, &r.MethodName, &r.MethodVer,
		&r.Model, &r.SnapshotRef, &r.PromptTmpl, &r.RawOutput, &r.Effects, &r.Verdict, &r.Inputs,
		&r.InTokens, &r.OutTokens, &r.LatencyMS)
	if errors.Is(err, sql.ErrNoRows) {
		return Execution{}, fmt.Errorf("%w: execution %s", ErrNotFound, id)
	}
	if err != nil {
		return Execution{}, fmt.Errorf("store: reading execution %s: %w", id, err)
	}
	return rowToExecution(r)
}

// PutSnapshot stores body under hash, unless the hash is already present:
// snapshots are content-addressed, so equal hashes hold equal bodies.
func (s *SQLite) PutSnapshot(ctx context.Context, hash string, body []byte) error {
	if hash == "" || body == nil {
		return fmt.Errorf("%w: a snapshot needs a hash and a body", ErrBadTx)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO snapshots (hash, body) VALUES (?, ?) ON CONFLICT (hash) DO NOTHING`, hash, body)
	if err != nil {
		return fmt.Errorf("store: storing snapshot %s: %w", hash, err)
	}
	return nil
}

// Snapshot reads back the body stored under hash.
func (s *SQLite) Snapshot(ctx context.Context, hash string) ([]byte, error) {
	var body []byte
	err := s.db.QueryRowContext(ctx, `SELECT body FROM snapshots WHERE hash = ?`, hash).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: snapshot %s", ErrNotFound, hash)
	}
	return body, err
}

// MethodVersion reads back one saved version of a method (Store).
func (s *SQLite) MethodVersion(ctx context.Context, obj world.ObjID, name string, version int) (world.Method, error) {
	var body string
	err := s.db.QueryRowContext(ctx, `SELECT method FROM method_versions WHERE obj = ? AND name = ? AND version = ?`,
		int64(obj), name, int64(version)).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return world.Method{}, fmt.Errorf("%w: version %d of %v:%s", ErrNotFound, version, obj, name)
	}
	if err != nil {
		return world.Method{}, fmt.Errorf("store: reading version %d of %v:%s: %w", version, obj, name, err)
	}
	return versionToMethod(body)
}

// EventsSince returns at most limit events after seq after, in order.
func (s *SQLite) EventsSince(ctx context.Context, after int64, limit int) ([]world.Event, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT seq, ts, kind, actor, room, recipient, payload FROM events
		WHERE seq > ? ORDER BY seq LIMIT ?`, after, limit)
	if err != nil {
		return nil, fmt.Errorf("store: reading events: %w", err)
	}
	defer rows.Close()
	var out []world.Event
	for rows.Next() {
		var (
			seq int64
			r   eventRow
		)
		if err := rows.Scan(&seq, &r.TS, &r.Kind, &r.Actor, &r.Room, &r.Recipient, &r.Payload); err != nil {
			return nil, err
		}
		e, err := rowToEvent(seq, r)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// RecipientEventsSince implements Store.
func (s *SQLite) RecipientEventsSince(ctx context.Context, recipient world.ObjID, kind string, since time.Time, limit int) ([]world.Event, int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT seq, ts, kind, actor, room, recipient, payload FROM events
		WHERE recipient = ? AND kind = ? ORDER BY seq DESC`, int64(recipient), kind)
	if err != nil {
		return nil, 0, fmt.Errorf("store: reading events: %w", err)
	}
	defer rows.Close()
	next := func() (world.Event, bool, error) {
		if !rows.Next() {
			return world.Event{}, false, rows.Err()
		}
		var (
			seq int64
			r   eventRow
		)
		if err := rows.Scan(&seq, &r.TS, &r.Kind, &r.Actor, &r.Room, &r.Recipient, &r.Payload); err != nil {
			return world.Event{}, false, err
		}
		e, err := rowToEvent(seq, r)
		return e, err == nil, err
	}
	return newestSince(next, since, limit)
}

// rowToEvent converts an events row back to an Event.
func rowToEvent(seq int64, r eventRow) (world.Event, error) {
	t, err := parseTime(r.TS)
	if err != nil {
		return world.Event{}, fmt.Errorf("store: event %d: %w", seq, err)
	}
	return world.Event{
		Seq: seq, Time: t, Kind: r.Kind, Actor: idOrNothing(r.Actor),
		Room: idOrNothing(r.Room), Recipient: idOrNothing(r.Recipient), Payload: world.JSONValue(r.Payload),
	}, nil
}

// executionRow is an Execution in the form the table holds it.
type executionRow struct {
	ID, Invocation      string
	Parent              *string
	Seq                 int64
	TS                  string
	MethodObj           int64
	MethodName          string
	MethodVer           int64
	Model               string
	SnapshotRef         *string
	PromptTmpl          *string
	RawOutput           string
	Effects, Verdict    string
	Inputs              string
	InTokens, OutTokens *int64
	LatencyMS           *int64
}

// executionToRow checks rec and converts it to its row.
func executionToRow(rec Execution) (executionRow, error) {
	if rec.ID == "" || rec.Invocation == "" || rec.Time.IsZero() || rec.MethodName == "" || rec.Model == "" || rec.Verdict == "" {
		return executionRow{}, fmt.Errorf("%w: execution %q lacks a required field", ErrBadTx, rec.ID)
	}
	inputs := "{}"
	if len(rec.Inputs) > 0 {
		var err error
		if inputs, err = canonicalJSON(rec.Inputs); err != nil {
			return executionRow{}, err
		}
	}
	return executionRow{
		ID: rec.ID, Invocation: rec.Invocation, Parent: optString(rec.Parent), Seq: rec.Seq,
		TS: formatTime(rec.Time), MethodObj: int64(rec.MethodObj), MethodName: rec.MethodName,
		MethodVer: int64(rec.MethodVer), Model: rec.Model, SnapshotRef: optString(rec.SnapshotRef),
		PromptTmpl: optString(rec.PromptTmpl), RawOutput: rec.RawOutput, Effects: rec.Effects,
		Verdict: rec.Verdict, Inputs: inputs, InTokens: rec.InTokens, OutTokens: rec.OutTokens,
		LatencyMS: rec.LatencyMS,
	}, nil
}

// rowToExecution converts a row back to an Execution.
func rowToExecution(r executionRow) (Execution, error) {
	t, err := parseTime(r.TS)
	if err != nil {
		return Execution{}, fmt.Errorf("store: execution %s: %w", r.ID, err)
	}
	return Execution{
		ID: r.ID, Invocation: r.Invocation, Parent: strOrEmpty(r.Parent), Seq: r.Seq, Time: t,
		MethodObj: world.ObjID(r.MethodObj), MethodName: r.MethodName, MethodVer: int(r.MethodVer),
		Model: r.Model, SnapshotRef: strOrEmpty(r.SnapshotRef), PromptTmpl: strOrEmpty(r.PromptTmpl),
		RawOutput: r.RawOutput, Effects: r.Effects, Verdict: r.Verdict, Inputs: world.JSONValue(r.Inputs),
		InTokens: r.InTokens, OutTokens: r.OutTokens, LatencyMS: r.LatencyMS,
	}, nil
}

// compile-time checks that both stores implement Store.
var (
	_ Store = (*SQLite)(nil)
	_ Store = (*Memory)(nil)
)
