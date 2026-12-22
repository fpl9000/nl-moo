// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package contract

// This file is the strict JSON reading that §7.4, step 1 asks for: "Parse
// strictly. No unknown fields." The standard library's encoding/json is not
// strict enough on its own, for three reasons:
//
//   - It matches object keys to struct fields without regard to case, so
//     {"OP": "move"} would quietly fill a field tagged "op". A document an
//     interpreter wrote with the wrong case is wrong, and the strict parse
//     rejects it.
//   - It keeps the last of two equal keys, so {"op": "move", "op":
//     "set_prop"} would be read as a set_prop. Duplicate keys anywhere in a
//     document are rejected, because a reader that took the first would see
//     a different document.
//   - It ignores data after the first value only if you never ask, so a
//     document followed by a second one would pass unnoticed.
//
// So every object in a contract or an effects document is read with
// readObject, which checks its keys exactly against the allowed set, and
// each field's value is then decoded on its own.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
)

// errParse marks every error from the strict reader, so callers can tell a
// malformed document (verdict rejected:parse) from other failures.
var errParse = errors.New("malformed JSON")

// parseErr builds a parse error that names where in the document it is.
func parseErr(where, format string, args ...any) error {
	return fmt.Errorf("%w: %s: %s", errParse, where, fmt.Sprintf(format, args...))
}

// checkWellFormed verifies that data is exactly one JSON value, with only
// white space around it, and that no object anywhere in it has two equal
// keys.
func checkWellFormed(data []byte) error {
	if !json.Valid(data) {
		return fmt.Errorf("%w: not a single valid JSON value", errParse)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	// Each open object gets a set of the keys seen so far; an open list gets
	// nil. expectKey tracks whether the next token in an object is a key.
	type frame struct {
		keys      map[string]bool
		expectKey bool
	}
	var stack []*frame
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%w: %v", errParse, err)
		}
		var top *frame
		if len(stack) > 0 {
			top = stack[len(stack)-1]
		}
		isKey := top != nil && top.keys != nil && top.expectKey
		if d, ok := tok.(json.Delim); ok {
			switch d {
			case '{', '[':
				if top != nil && top.keys != nil {
					top.expectKey = true // this container is a value
				}
				f := &frame{}
				if d == '{' {
					f.keys = map[string]bool{}
					f.expectKey = true
				}
				stack = append(stack, f)
			case '}', ']':
				stack = stack[:len(stack)-1]
			}
			continue
		}
		if isKey {
			k := tok.(string)
			if top.keys[k] {
				return fmt.Errorf("%w: the key %q appears twice in one object", errParse, k)
			}
			top.keys[k] = true
			top.expectKey = false
			continue
		}
		if top != nil && top.keys != nil {
			top.expectKey = true
		}
	}
}

// object is one JSON object read by readObject: its fields, keyed exactly
// as written, with each value kept as raw JSON for decoding on its own.
type object struct {
	where  string                     // a path such as "effects[2]", for errors
	fields map[string]json.RawMessage // the object's fields
}

// readObject reads raw as a JSON object whose keys must all be in allowed,
// compared exactly, case included. It assumes checkWellFormed has already
// passed on the whole document, so it need not look for duplicates.
func readObject(raw json.RawMessage, where string, allowed ...string) (*object, error) {
	if kindOf(raw) != "map" {
		return nil, parseErr(where, "want a JSON object, got %s", describeKind(raw))
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, parseErr(where, "%v", err)
	}
	ok := make(map[string]bool, len(allowed))
	for _, a := range allowed {
		ok[a] = true
	}
	// Report unknown keys in a fixed order so error messages are stable.
	for _, k := range sortedKeys(fields) {
		if !ok[k] {
			return nil, parseErr(where, "unknown field %q", k)
		}
	}
	return &object{where: where, fields: fields}, nil
}

// has reports whether the object has field k, with any value, null
// included.
func (o *object) has(k string) bool {
	_, ok := o.fields[k]
	return ok
}

// at names field k of the object for error messages.
func (o *object) at(k string) string { return o.where + "." + k }

// raw returns field k's raw JSON, or nil if it is absent.
func (o *object) raw(k string) json.RawMessage { return o.fields[k] }

// str decodes field k as a JSON string. A missing field is an error if
// required, and otherwise gives "" and false.
func (o *object) str(k string, required bool) (string, bool, error) {
	r, ok := o.fields[k]
	if !ok {
		if required {
			return "", false, parseErr(o.where, "missing field %q", k)
		}
		return "", false, nil
	}
	if kindOf(r) != "string" {
		return "", false, parseErr(o.at(k), "want a string, got %s", describeKind(r))
	}
	var s string
	if err := json.Unmarshal(r, &s); err != nil {
		return "", false, parseErr(o.at(k), "%v", err)
	}
	return s, true, nil
}

// boolean decodes field k as a JSON boolean; absent is false.
func (o *object) boolean(k string) (bool, error) {
	r, ok := o.fields[k]
	if !ok {
		return false, nil
	}
	if kindOf(r) != "boolean" {
		return false, parseErr(o.at(k), "want true or false, got %s", describeKind(r))
	}
	return bytes.Equal(bytes.TrimSpace(r), []byte("true")), nil
}

// list decodes field k as a JSON list, returning its elements as raw JSON;
// absent gives nil.
func (o *object) list(k string) ([]json.RawMessage, error) {
	r, ok := o.fields[k]
	if !ok {
		return nil, nil
	}
	if kindOf(r) != "list" {
		return nil, parseErr(o.at(k), "want a list, got %s", describeKind(r))
	}
	var out []json.RawMessage
	if err := json.Unmarshal(r, &out); err != nil {
		return nil, parseErr(o.at(k), "%v", err)
	}
	return out, nil
}

// strings decodes field k as a list of JSON strings; absent gives nil.
func (o *object) strings(k string) ([]string, error) {
	elems, err := o.list(k)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(elems))
	for i, e := range elems {
		if kindOf(e) != "string" {
			return nil, parseErr(fmt.Sprintf("%s[%d]", o.at(k), i), "want a string, got %s", describeKind(e))
		}
		var s string
		if err := json.Unmarshal(e, &s); err != nil {
			return nil, parseErr(o.at(k), "%v", err)
		}
		out = append(out, s)
	}
	return out, nil
}

// number decodes field k as a JSON number. ok is false when it is absent.
func (o *object) number(k string) (float64, bool, error) {
	r, present := o.fields[k]
	if !present {
		return 0, false, nil
	}
	n, err := toNumber(r)
	if err != nil {
		return 0, false, parseErr(o.at(k), "%v", err)
	}
	return n, true, nil
}

// toNumber decodes a raw JSON number as a float64. Every number in a
// contract (a range, a tolerance, a maximum) is small enough for float64,
// and the value checks compare in float64 too.
func toNumber(r json.RawMessage) (float64, error) {
	if kindOf(r) != "number" {
		return 0, fmt.Errorf("want a number, got %s", describeKind(r))
	}
	f, err := strconv.ParseFloat(string(bytes.TrimSpace(r)), 64)
	if err != nil {
		return 0, fmt.Errorf("number out of range: %v", err)
	}
	return f, nil
}

// kindOf names the JSON kind of a raw value by its first character: "null",
// "boolean", "number", "string", "list" or "map". It assumes the value is
// valid JSON, and returns "" for an empty value.
func kindOf(r json.RawMessage) string {
	r = bytes.TrimSpace(r)
	if len(r) == 0 {
		return ""
	}
	switch r[0] {
	case 'n':
		return "null"
	case 't', 'f':
		return "boolean"
	case '"':
		return "string"
	case '[':
		return "list"
	case '{':
		return "map"
	default:
		return "number"
	}
}

// describeKind is kindOf with an article, for error messages: "a string",
// "nothing" for a missing value.
func describeKind(r json.RawMessage) string {
	switch k := kindOf(r); k {
	case "":
		return "nothing"
	case "null":
		return "null"
	default:
		return "a " + k
	}
}

// decodeString decodes a raw JSON string. ok is false if r is not a string.
func decodeString(r json.RawMessage) (string, bool) {
	if kindOf(r) != "string" {
		return "", false
	}
	var s string
	if err := json.Unmarshal(r, &s); err != nil {
		return "", false
	}
	return s, true
}

// CheckWellFormed reports whether data is exactly one JSON value, with only
// white space around it, and no object anywhere in it has two equal keys.
// It is the first half of the strict reading that every contract and
// effects document gets, for other strict readers such as the mechanical
// rule parser (internal/mech) to share.
func CheckWellFormed(data []byte) error { return checkWellFormed(data) }
