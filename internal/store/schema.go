// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package store

// This file holds the database schema of design §5 and its versioning.
//
// SQLite keeps two integers in a database file's header for applications to
// use, and the store uses both:
//
//   - PRAGMA application_id marks the file as an NL-MOO world, so that
//     nl-moo refuses to open some other program's SQLite database and
//     scribble on it.
//   - PRAGMA user_version is the schema version. migrations[i] takes a
//     database from version i to version i+1, so a new database runs every
//     migration and an older one runs only those it lacks. A later milestone
//     that changes the schema appends one migration and leaves the earlier
//     ones alone, and every existing world is upgraded the next time it is
//     opened for writing.

// applicationID is "NLMO" in ASCII, as a 32-bit big-endian integer.
const applicationID = 0x4E4C4D4F

// migrations are the schema changes, in order; see the file comment.
var migrations = []string{
	schemaV1,
}

// SchemaVersion is the schema version this build of nl-moo writes and
// expects: the number of migrations.
var SchemaVersion = len(migrations)

// schemaV1 is the schema of design §5, as of the design's version of
// 2026-12-21. Comments on each column are in the design; the ones here note
// only how this implementation uses them.
const schemaV1 = `
-- One row per object, live or recycled. Contents is derived from location
-- and never stored (§4.1). A recycled object keeps its row, with recycled
-- set, so its number is never handed out again; its properties and methods
-- rows are deleted.
CREATE TABLE objects (
  id        INTEGER PRIMARY KEY,
  parent    INTEGER NOT NULL DEFAULT -1,
  owner     INTEGER NOT NULL,
  name      TEXT    NOT NULL,
  aliases   TEXT    NOT NULL DEFAULT '[]',
  location  INTEGER NOT NULL DEFAULT -1,
  flags     INTEGER NOT NULL DEFAULT 0,
  recycled  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_objects_location ON objects(location);

-- One row per property slot: a definition or an own value. On a parent
-- chain the highest row of a name is the definition (§4.2), and only a
-- definition's row has a type (B33).
CREATE TABLE properties (
  obj     INTEGER NOT NULL,
  name    TEXT    NOT NULL,
  value   TEXT    NOT NULL,
  owner   INTEGER NOT NULL,
  perms   INTEGER NOT NULL,
  schema  TEXT,
  type    TEXT,
  PRIMARY KEY (obj, name)
);

-- The live version of each method.
CREATE TABLE methods (
  obj       INTEGER NOT NULL,
  name      TEXT    NOT NULL,
  aliases   TEXT    NOT NULL DEFAULT '[]',
  owner     INTEGER NOT NULL,
  perms     INTEGER NOT NULL,
  signature TEXT    NOT NULL,
  rule      TEXT,
  rule_from INTEGER,
  body      TEXT    NOT NULL DEFAULT '',
  contract  TEXT    NOT NULL,
  care      TEXT    NOT NULL DEFAULT 'normal',
  reads     TEXT    NOT NULL DEFAULT '[]',
  budget    INTEGER NOT NULL DEFAULT 4,
  version   INTEGER NOT NULL DEFAULT 1,
  PRIMARY KEY (obj, name)
);

-- Every saved version of every method, append-only (§5).
CREATE TABLE method_versions (
  obj       INTEGER NOT NULL,
  name      TEXT    NOT NULL,
  version   INTEGER NOT NULL,
  saved_ts  TEXT    NOT NULL,
  saved_by  INTEGER NOT NULL,
  method    TEXT    NOT NULL,
  PRIMARY KEY (obj, name, version)
);

-- A player's account. Wizard and Programmer status are flags on the
-- player object, not columns here (§4.1).
CREATE TABLE players (
  obj        INTEGER PRIMARY KEY,
  pw_hash    TEXT    NOT NULL,
  quota      INTEGER NOT NULL DEFAULT 20,
  last_seen  TEXT
);

-- The append-only event log (§5, §10).
CREATE TABLE events (
  seq       INTEGER PRIMARY KEY AUTOINCREMENT,
  ts        TEXT NOT NULL,
  kind      TEXT NOT NULL,
  actor     INTEGER,
  room      INTEGER,
  recipient INTEGER,
  payload   TEXT NOT NULL,
  CHECK (room IS NULL OR recipient IS NULL)
);
CREATE INDEX idx_events_room_seq ON events(room, seq);
CREATE INDEX idx_events_recipient_seq ON events(recipient, seq)
  WHERE recipient IS NOT NULL;

-- Every execution, natural-language or mechanical (§5).
CREATE TABLE executions (
  id           TEXT PRIMARY KEY,
  invocation   TEXT NOT NULL,
  parent       TEXT,
  seq          INTEGER NOT NULL,
  ts           TEXT NOT NULL,
  method_obj   INTEGER NOT NULL,
  method_name  TEXT NOT NULL,
  method_ver   INTEGER NOT NULL,
  model        TEXT NOT NULL,
  snapshot_ref TEXT,
  prompt_tmpl  TEXT,
  raw_output   TEXT NOT NULL,
  effects      TEXT NOT NULL,
  verdict      TEXT NOT NULL,
  inputs       TEXT NOT NULL DEFAULT '{}',
  in_tokens    INTEGER, out_tokens INTEGER, latency_ms INTEGER
);

-- Content-addressed snapshots (§5).
CREATE TABLE snapshots (
  hash TEXT PRIMARY KEY,
  body BLOB NOT NULL
);
`
