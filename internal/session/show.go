// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package session

// This file holds the built-ins that read what others built (§9.3,
// "Reading what others built"): @show, @methods and @props. They write
// nothing, so they need no flag, and they show a property's value only when
// the typing player may read it, and a method's body, rule and Reads only
// when its r bit is set or the player owns it or is a wizard (§4.4, "Who
// may read a method"). Everything else about a method, its contract
// included, is shown to everyone, so a player can always see what a
// stranger's object may do to them.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/fpl9000/nl-moo/internal/engine"
	"github.com/fpl9000/nl-moo/internal/world"
)

// show is "@show OBJECT" and "@show OBJECT.NAME" (§9.3).
func (s *Session) show(args string) bool {
	if args == "" {
		s.tell("Usage: @show <object>, or @show <object>.<name>")
		return false
	}
	s.build("showing", func(w *world.World, me world.ObjID) (string, engine.Change, error) {
		objArg, name, dotted := splitDotted(args)
		if !dotted {
			obj, why := matchArg(w, me, args)
			if why != "" {
				return refuse(why)
			}
			return refuse(showObject(w, obj))
		}
		obj, why := matchArg(w, me, objArg)
		if why != "" {
			return refuse(why)
		}
		var parts []string
		if text, ok := showProperty(w, me, obj, name); ok {
			parts = append(parts, text)
		}
		if m, def, err := w.LookupMethod(obj, name); err == nil {
			parts = append(parts, showMethod(w, me, obj, def, m))
		}
		if len(parts) == 0 {
			return refuse(fmt.Sprintf("%s has no property or method named %s.", capFirst(theName(w, obj)), name))
		}
		return refuse(strings.Join(parts, "\n"))
	})
	return false
}

// showObject is "@show OBJECT": the object's name and number, parent,
// owner, location, flags, and the names of the properties and methods
// defined on it, with no values (§9.3).
func showObject(w *world.World, obj world.ObjID) string {
	o, _ := w.Object(obj)
	parent := "none"
	if o.Parent != world.Nothing {
		parent = named(w, o.Parent)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%v)\n", o.Name, obj)
	if len(o.Aliases) > 0 {
		fmt.Fprintf(&b, "  Aliases:    %s\n", strings.Join(o.Aliases, ", "))
	}
	fmt.Fprintf(&b, "  Parent:     %s\n", parent)
	fmt.Fprintf(&b, "  Owner:      %s\n", named(w, o.Owner))
	fmt.Fprintf(&b, "  Location:   %s\n", named(w, o.Location))
	fmt.Fprintf(&b, "  Flags:      %s\n", o.Flags)
	fmt.Fprintf(&b, "  Properties: %s\n", noneIfEmpty(definedProps(w, obj)))
	fmt.Fprintf(&b, "  Methods:    %s", noneIfEmpty(definedMethods(o)))
	return b.String()
}

// definedProps lists the properties defined on obj itself, not those it
// inherits or holds its own values for (§4.2, "Where a property is
// defined"), in order of name.
func definedProps(w *world.World, obj world.ObjID) []string {
	o, _ := w.Object(obj)
	var out []string
	for _, name := range sortedKeys(o.Props) {
		if def, _ := w.DefiningObject(obj, name); def == obj {
			out = append(out, name)
		}
	}
	return out
}

// definedMethods lists the names of the methods defined on o, in order of
// their keys.
func definedMethods(o *world.Object) []string {
	var out []string
	for _, k := range sortedKeys(o.Methods) {
		out = append(out, o.Methods[k].Name)
	}
	return out
}

func noneIfEmpty(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

// showProperty shows the property name as seen from obj, if it has one: its
// value, owner, bits, schema and where it is defined, when the player may
// read it, and a refusal otherwise (§9.3). The built-in properties that are
// not stored as properties (name, aliases, and a player's quota) are shown
// too. ok is false when obj has no such property.
func showProperty(w *world.World, me, obj world.ObjID, name string) (string, bool) {
	o, _ := w.Object(obj)
	switch name {
	case "name", "aliases", "quota":
		var v any
		switch name {
		case "name":
			v = o.Name
		case "aliases":
			v = o.Aliases
			if o.Aliases == nil {
				v = []string{}
			}
		case "quota":
			q, err := w.Quota(obj)
			if err != nil {
				return "", false // only players have a quota
			}
			v = q
		}
		b, _ := json.Marshal(v)
		return fmt.Sprintf("Property %s of %s, built in:\n  Value:  %s", name, named(w, obj), b), true
	}
	if world.IsReservedName(name) {
		return "", false
	}
	p, where, err := w.LookupProp(obj, name)
	if err != nil {
		return "", false
	}
	if err := w.CheckReadProp(me, obj, name); err != nil {
		return fmt.Sprintf("You may not read %s on %s.", name, theName(w, obj)), true
	}
	def, _ := w.DefiningObject(obj, name)
	schema := "none"
	if s := strings.TrimSpace(string(p.Schema)); s != "" && s != "null" {
		schema = compact(p.Schema)
	}
	// The value, owner and bits are those of the slot a read finds, which
	// is an own value when it is not on the defining object (§4.2).
	own := ""
	if where != def {
		own = fmt.Sprintf("\n  An own value, held on %s.", named(w, where))
	}
	return fmt.Sprintf("Property %s, defined on %s:\n  Value:  %s\n  Owner:  %s\n  Bits:   %s\n  Schema: %s%s",
		name, named(w, def), compact(p.Value), named(w, p.Owner), bitsText(p.Perms.String()), schema, own), true
}

// showMethod shows method m, found on obj's chain and defined on def:
// everything about it, with its body, rule and Reads replaced by one line
// when its r bit is clear and the player neither owns it nor is a wizard
// (§4.4, "Who may read a method").
func showMethod(w *world.World, me, obj, def world.ObjID, m world.Method) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Method %s, defined on %s:\n", m.Name, named(w, def))
	aliases := "none"
	if len(m.Aliases) > 0 {
		aliases = strings.Join(m.Aliases, ", ")
	}
	kind, _ := m.Kind()
	kindText := "rule"
	switch {
	case m.HasFallback():
		kindText = "NL, with a fallback rule"
	case kind == world.NaturalLanguage:
		kindText = "NL"
	}
	fmt.Fprintf(&b, "  Owner:     %s\n", named(w, m.Owner))
	fmt.Fprintf(&b, "  Bits:      %s\n", bitsText(m.Perms.String()))
	fmt.Fprintf(&b, "  Aliases:   %s\n", aliases)
	fmt.Fprintf(&b, "  Signature: %s\n", m.Signature)
	fmt.Fprintf(&b, "  Kind:      %s\n", kindText)
	if kind == world.NaturalLanguage {
		fmt.Fprintf(&b, "  Care:      %s\n", m.Care)
		fmt.Fprintf(&b, "  Budget:    %d\n", m.Budget)
	}
	fmt.Fprintf(&b, "  Version:   %d\n", m.Version)
	fmt.Fprintf(&b, "  Contract:\n%s", indented(m.Contract))
	if m.Perms&world.MethodRead == 0 && !w.Controls(me, m.Owner) {
		fmt.Fprintf(&b, "\n  The body of %s on %s is not readable.", m.Name, theName(w, obj))
		return b.String()
	}
	fmt.Fprintf(&b, "\n  Reads:     %s", noneIfEmpty(m.Reads))
	if m.Body != "" {
		fmt.Fprintf(&b, "\n  Body:      %s", m.Body)
	}
	if len(m.Rule) > 0 {
		fmt.Fprintf(&b, "\n  Rule:\n%s", indented(m.Rule))
	}
	return b.String()
}

// compact is JSON text without insignificant white space.
func compact(v json.RawMessage) string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, v); err != nil {
		return string(v)
	}
	return buf.String()
}

// indented is JSON text laid out over lines, each indented four spaces, so
// that a contract or rule is readable however the session wraps it.
func indented(v json.RawMessage) string {
	var buf bytes.Buffer
	if err := json.Indent(&buf, v, "    ", "  "); err != nil {
		return "    " + string(v)
	}
	return "    " + buf.String()
}

// methods is "@methods OBJECT" (§9.3): one line for each method defined on
// the object, not those it inherits, with its name, aliases, kind, owner,
// bits and signature.
func (s *Session) methods(args string) bool {
	if args == "" {
		s.tell("Usage: @methods <object>")
		return false
	}
	s.build("listing methods", func(w *world.World, me world.ObjID) (string, engine.Change, error) {
		obj, why := matchArg(w, me, args)
		if why != "" {
			return refuse(why)
		}
		o, _ := w.Object(obj)
		if len(o.Methods) == 0 {
			return refuse(fmt.Sprintf("%s defines no methods.", capFirst(named(w, obj))))
		}
		lines := []string{fmt.Sprintf("Methods defined on %s:", named(w, obj))}
		for _, k := range sortedKeys(o.Methods) {
			m := o.Methods[k]
			name := m.Name
			if len(m.Aliases) > 0 {
				name += " (" + strings.Join(m.Aliases, ", ") + ")"
			}
			kind := "rule"
			if k, _ := m.Kind(); k == world.NaturalLanguage {
				kind = "NL"
			}
			lines = append(lines, fmt.Sprintf("  %s: %s, owner %s, bits %s, signature %s",
				name, kind, named(w, m.Owner), bitsText(m.Perms.String()), m.Signature))
		}
		return refuse(strings.Join(lines, "\n"))
	})
	return false
}

// props is "@props OBJECT" (§9.3): one line for each property defined on
// the object, not those it inherits, with its name, owner, bits, schema and
// value, the value only when @show would show it.
func (s *Session) props(args string) bool {
	if args == "" {
		s.tell("Usage: @props <object>")
		return false
	}
	s.build("listing properties", func(w *world.World, me world.ObjID) (string, engine.Change, error) {
		obj, why := matchArg(w, me, args)
		if why != "" {
			return refuse(why)
		}
		names := definedProps(w, obj)
		if len(names) == 0 {
			return refuse(fmt.Sprintf("%s defines no properties.", capFirst(named(w, obj))))
		}
		o, _ := w.Object(obj)
		lines := []string{fmt.Sprintf("Properties defined on %s:", named(w, obj))}
		for _, name := range names {
			p := o.Props[name]
			value := "not readable"
			if err := w.CheckReadProp(me, obj, name); err == nil {
				value = compact(p.Value)
			}
			schema := ""
			if sc := strings.TrimSpace(string(p.Schema)); sc != "" && sc != "null" {
				schema = ", schema " + compact(p.Schema)
			}
			lines = append(lines, fmt.Sprintf("  %s: owner %s, bits %s%s, value %s",
				name, named(w, p.Owner), bitsText(p.Perms.String()), schema, value))
		}
		return refuse(strings.Join(lines, "\n"))
	})
	return false
}

// sortedKeys returns a string-keyed map's keys in order, so that listings
// are the same every time.
func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}
