// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package mech

// This file holds the values of the expression language (§4.5, "Values"): an
// expression evaluates to one of seven kinds of value, which are JSON's types
// plus object references. In Go they are:
//
//	null              nil
//	boolean           bool
//	number            float64
//	string            string
//	object reference  world.ObjID
//	list              []any
//	map               map[string]any
//
// A JSON string that is exactly an object number in canonical form, such as
// "#1023", is a reference, the convention M1 chose (docs/decisions.md), so a
// property whose stored value is "#78" evaluates to the object #78. As in M1,
// "#-1" in a stored value stays a string; the expression language names
// nowhere with the literal #-1.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/fpl9000/nl-moo/internal/world"
)

// fromJSON converts raw JSON, such as a property's value, to a value.
func fromJSON(raw json.RawMessage) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("malformed JSON value: %v", err)
	}
	return fromDecoded(v)
}

// fromDecoded converts a value decoded by encoding/json with UseNumber.
func fromDecoded(v any) (any, error) {
	switch t := v.(type) {
	case nil, bool:
		return t, nil
	case json.Number:
		f, err := strconv.ParseFloat(string(t), 64)
		if err != nil || math.IsInf(f, 0) {
			return nil, fmt.Errorf("the number %s is out of range", t)
		}
		return f, nil
	case string:
		if id, ok := refOf(t); ok {
			return id, nil
		}
		return t, nil
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			x, err := fromDecoded(e)
			if err != nil {
				return nil, err
			}
			out[i] = x
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			x, err := fromDecoded(e)
			if err != nil {
				return nil, err
			}
			out[k] = x
		}
		return out, nil
	}
	return nil, fmt.Errorf("unexpected JSON value of type %T", v)
}

// refOf reports whether s is an object reference: exactly an object number in
// canonical form, other than #-1.
func refOf(s string) (world.ObjID, bool) {
	if !strings.HasPrefix(s, "#") {
		return 0, false
	}
	id, err := world.ParseObjID(s)
	if err != nil || id < 0 {
		return 0, false
	}
	return id, true
}

// toJSON converts a value to JSON, writing an object reference as its number
// in a string, as stored property values hold references.
func toJSON(v any) (json.RawMessage, error) {
	var b bytes.Buffer
	if err := writeJSON(&b, v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func writeJSON(b *bytes.Buffer, v any) error {
	switch t := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(t))
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return fmt.Errorf("the number %v cannot be written as JSON", t)
		}
		b.WriteString(formatNumber(t))
	case string:
		enc, _ := json.Marshal(t)
		b.Write(enc)
	case world.ObjID:
		enc, _ := json.Marshal(t.String())
		b.Write(enc)
	case []any:
		b.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeJSON(b, e); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys) // a fixed order, so equal maps give equal text
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			enc, _ := json.Marshal(k)
			b.Write(enc)
			b.WriteByte(':')
			if err := writeJSON(b, t[k]); err != nil {
				return err
			}
		}
		b.WriteByte('}')
	default:
		return fmt.Errorf("internal error: no JSON form for %T", v)
	}
	return nil
}

// formatNumber renders a number in its shortest form, with no decimal point
// for a whole number and no exponent (§4.5, Templates).
func formatNumber(f float64) string {
	if f == 0 {
		return "0" // and not "-0"
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// equal compares two values by deep structural equality; values of different
// kinds are unequal (§4.5, "Operators").
func equal(a, b any) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	case float64:
		y, ok := b.(float64)
		return ok && x == y
	case string:
		y, ok := b.(string)
		return ok && x == y
	case world.ObjID:
		y, ok := b.(world.ObjID)
		return ok && x == y
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !equal(x[i], y[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, xv := range x {
			yv, ok := y[k]
			if !ok || !equal(xv, yv) {
				return false
			}
		}
		return true
	}
	return false
}

// kindName names a value's kind for error messages.
func kindName(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case bool:
		return "a boolean"
	case float64:
		return "a number"
	case string:
		return "a string"
	case world.ObjID:
		if t == world.Nothing {
			return "#-1"
		}
		return "an object"
	case []any:
		return "a list"
	case map[string]any:
		return "a map"
	}
	return fmt.Sprintf("a %T", v)
}

// describe renders a value briefly for an error message, never more than a
// few dozen characters, so that a diagnostic cannot carry a long property
// value.
func describe(v any) string {
	switch t := v.(type) {
	case world.ObjID:
		return t.String()
	case string:
		if len(t) > 24 {
			return strconv.Quote(t[:24] + "...")
		}
		return strconv.Quote(t)
	case float64:
		return formatNumber(t)
	case bool:
		return strconv.FormatBool(t)
	case nil:
		return "null"
	}
	return kindName(v)
}
