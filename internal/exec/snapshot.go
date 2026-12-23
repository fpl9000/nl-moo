// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package exec

// Content-addressed snapshots (§5, §15.5). The state an execution saw
// repeats from one execution to the next, so the executions table stores a
// hash, and the snapshots table stores each distinct snapshot once,
// compressed, under that hash.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/klauspost/compress/zstd"

	"github.com/fpl9000/nl-moo/internal/contract"
	"github.com/fpl9000/nl-moo/internal/store"
)

// CanonicalJSON returns raw in the canonical form whose hash names a
// snapshot (§5, "SHA-256 of canonical JSON"): every object's keys sorted by
// their bytes, no white space outside strings, strings escaped only where
// JSON requires it (so "<" stays "<"), and every number written exactly as
// it was in raw. Two snapshots that differ only in key order or spacing
// therefore get one hash.
//
// Numbers are kept as written, not normalized (1.0 stays 1.0), because the
// snapshot builder (M9) writes every snapshot with encoding/json and so
// already writes equal numbers alike; normalizing would only risk changing
// a value. raw must be one well-formed JSON value with no duplicate keys,
// which the validator's strict reader checks, because a document with a
// duplicate key has no single meaning to hash.
func CanonicalJSON(raw []byte) ([]byte, error) {
	if err := contract.CheckWellFormed(raw); err != nil {
		return nil, fmt.Errorf("exec: a snapshot is not well-formed JSON: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	// UseNumber keeps each number as its literal text (json.Number), which
	// the encoder writes back unchanged, instead of a float64 that could
	// lose digits.
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("exec: reading a snapshot: %w", err)
	}
	// encoding/json writes a map's keys in sorted order, which is what
	// makes the output canonical.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("exec: writing a snapshot: %w", err)
	}
	// Encode ends its output with a newline, which is not part of the value.
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// SnapshotHash returns the SHA-256 hash of canonical, in lower-case hex: the
// snapshot's name in executions.snapshot_ref and snapshots.hash. canonical
// must already be in CanonicalJSON's form.
func SnapshotHash(canonical []byte) string {
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}

// The zstd encoder and decoder are made once and shared: EncodeAll and
// DecodeAll are safe for concurrent use, and making either is far more
// expensive than using it. Concurrency 1 keeps each from starting
// goroutines it would never use for whole-buffer calls.
var (
	zstdEncoder, _ = zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	zstdDecoder, _ = zstd.NewReader(nil, zstd.WithDecoderConcurrency(1),
		// A snapshot is capped at 200 objects of bounded size (§7.8), so
		// anything that claims to unpack to more than this is not one of
		// ours, and refusing it keeps a damaged row from exhausting memory.
		zstd.WithDecoderMaxMemory(maxSnapshotBytes))
)

// maxSnapshotBytes is the largest snapshot that LoadSnapshot unpacks.
const maxSnapshotBytes = 64 << 20

// CompressSnapshot returns body compressed with zstd, the form the
// snapshots table stores (§5).
func CompressSnapshot(body []byte) []byte {
	return zstdEncoder.EncodeAll(body, nil)
}

// DecompressSnapshot reverses CompressSnapshot.
func DecompressSnapshot(compressed []byte) ([]byte, error) {
	out, err := zstdDecoder.DecodeAll(compressed, nil)
	if err != nil {
		return nil, fmt.Errorf("exec: decompressing a snapshot: %w", err)
	}
	return out, nil
}

// PutSnapshot stores the snapshot raw, a JSON value, in its canonical form,
// compressed, under its hash, and returns the hash. Storing a snapshot that
// is already stored writes nothing (store.Store.PutSnapshot).
func PutSnapshot(ctx context.Context, st store.Store, raw []byte) (string, error) {
	canonical, err := CanonicalJSON(raw)
	if err != nil {
		return "", err
	}
	hash := SnapshotHash(canonical)
	if err := st.PutSnapshot(ctx, hash, CompressSnapshot(canonical)); err != nil {
		return "", fmt.Errorf("exec: storing snapshot %s: %w", hash, err)
	}
	return hash, nil
}

// LoadSnapshot reads back the snapshot stored under hash, in its canonical
// form, and checks that it still has that hash, so that a damaged row is
// reported rather than used to rebuild a prompt that was never sent.
func LoadSnapshot(ctx context.Context, st store.Store, hash string) ([]byte, error) {
	compressed, err := st.Snapshot(ctx, hash)
	if err != nil {
		return nil, err
	}
	body, err := DecompressSnapshot(compressed)
	if err != nil {
		return nil, fmt.Errorf("snapshot %s: %w", hash, err)
	}
	if got := SnapshotHash(body); got != hash {
		return nil, fmt.Errorf("exec: snapshot %s holds a body whose hash is %s", hash, got)
	}
	return body, nil
}
