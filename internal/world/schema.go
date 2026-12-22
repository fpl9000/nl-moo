// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package world

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// This file enforces property schemas, §6's fourth invariant: a property
// may carry a JSON Schema (§4.2), and every value written to it must satisfy
// that schema. It is how "gold is a number in 0..1e9" becomes a rule that no
// method, mechanical or natural-language, can break.
//
// Schemas are compiled with github.com/santhosh-tekuri/jsonschema, the
// package the plan names (section 2). Two settings matter:
//
//   - The compiler may not load anything. A schema can refer to another
//     schema by URL ("$ref": "file:///etc/passwd" or "https://..."), and the
//     library's default loader would read files to follow such a reference.
//     A property schema is written by a builder, so it must not make the
//     server touch its disk or the network, and the validator must stay a
//     pure function (§14.2). noLoader refuses every load; references within
//     the schema itself ("#/definitions/...") still work, and so do the
//     standard meta-schemas, which the library carries built in.
//   - Compiled schemas are cached by their text, because the same schema is
//     checked on every write to a property and compiling is the costly part.
//     The cache only remembers results, so it does not make checks impure:
//     the same schema text always compiles to the same result.

// ErrSchema: a value that does not satisfy its property's schema (§6).
var ErrSchema = errors.New("value does not satisfy the property's schema")

// noLoader is a jsonschema.URLLoader that refuses to load anything.
type noLoader struct{}

func (noLoader) Load(url string) (any, error) {
	return nil, fmt.Errorf("schemas may not refer to other documents (%s)", url)
}

// schemaCache maps a schema's text to its compiled form or the error that
// compiling it gave. sync.Map is safe for concurrent use, because the
// validator can run on many goroutines at once (one per inference).
var schemaCache sync.Map // string -> compiledSchema

type compiledSchema struct {
	sch *jsonschema.Schema
	err error
}

// hasSchema reports whether a property's Schema field holds a schema: an
// empty field or a JSON null both mean "no schema".
func hasSchema(schema JSONValue) bool {
	s := bytes.TrimSpace(schema)
	return len(s) > 0 && !bytes.Equal(s, []byte("null"))
}

// compileSchema compiles schema, using the cache. An error wraps
// ErrBadValue, because a schema that does not compile is a malformed
// property definition.
func compileSchema(schema JSONValue) (*jsonschema.Schema, error) {
	key := string(schema)
	if c, ok := schemaCache.Load(key); ok {
		cs := c.(compiledSchema)
		return cs.sch, cs.err
	}
	sch, err := compileSchemaUncached(schema)
	if err != nil {
		err = fmt.Errorf("%w: invalid schema: %v", ErrBadValue, err)
	}
	schemaCache.Store(key, compiledSchema{sch, err})
	return sch, err
}

func compileSchemaUncached(schema JSONValue) (*jsonschema.Schema, error) {
	// UnmarshalJSON decodes numbers as json.Number, which keeps large
	// integers exact; the library expects that representation.
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schema))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.UseLoader(noLoader{})
	// A fixed internal URL names the schema while it compiles. It is never
	// fetched: AddResource supplies the document, and noLoader refuses
	// anything else.
	const url = "urn:nl-moo:property-schema"
	if err := c.AddResource(url, doc); err != nil {
		return nil, err
	}
	return c.Compile(url)
}

// checkSchema verifies that value satisfies schema, if there is one. It
// returns nil when there is no schema, an error wrapping ErrBadValue when the
// schema itself is invalid, and one wrapping ErrSchema when the value does
// not satisfy it.
func checkSchema(schema, value JSONValue) error {
	if !hasSchema(schema) {
		return nil
	}
	sch, err := compileSchema(schema)
	if err != nil {
		return err
	}
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(value))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrBadValue, err)
	}
	if err := sch.Validate(v); err != nil {
		// The library's message spans several lines; a diagnostic is one
		// line (§7.4), so fold it.
		return fmt.Errorf("%w: %s", ErrSchema, strings.Join(strings.Fields(err.Error()), " "))
	}
	return nil
}

// CheckSchema reports whether value satisfies schema, exactly as SetProp
// and DefineProp check it. The validator uses it to report a schema
// violation as such before it applies a write.
func CheckSchema(schema, value JSONValue) error { return checkSchema(schema, value) }
