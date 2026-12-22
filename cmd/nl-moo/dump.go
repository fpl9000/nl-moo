// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/fpl9000/nl-moo/internal/store"
	"github.com/fpl9000/nl-moo/internal/world"
)

// runDump is "nl-moo dump <db>": it opens a world database read-only and
// prints a readable listing of its objects, properties, methods and players,
// for checking a world's state without opening it in sqlite3. Password
// hashes are never printed.
func runDump(args []string, c *console) int {
	path, status, ok := dbArg("dump", "Lists the objects, properties, methods and players of the world database <db>, which it does not change.", args, c)
	if !ok {
		return status
	}
	ctx := context.Background()
	s, err := store.Open(ctx, path, store.Options{ReadOnly: true})
	if err != nil {
		fmt.Fprintf(c.stderr, "nl-moo dump: %v\n", err)
		return exitFail
	}
	defer s.Close()
	w, err := s.LoadWorld(ctx)
	if err != nil {
		fmt.Fprintf(c.stderr, "nl-moo dump: %v\n", err)
		return exitFail
	}
	version, err := s.SchemaVersion(ctx)
	if err != nil {
		fmt.Fprintf(c.stderr, "nl-moo dump: %v\n", err)
		return exitFail
	}
	dumpWorld(c.stdout, path, version, w)
	return exitOK
}

// dumpWorld writes the listing. Objects come in number order, and the
// properties and methods of each in name order, so two dumps of the same
// world are identical and can be compared with diff.
func dumpWorld(out io.Writer, path string, version int, w *world.World) {
	recycled := "none"
	if ids := w.RecycledIDs(); len(ids) > 0 {
		recycled = idList(ids)
	}
	fmt.Fprintf(out, "World %s (schema version %d)\n", path, version)
	fmt.Fprintf(out, "%d objects, next object %v, recycled: %s\n", len(w.ObjectIDs()), w.NextID(), recycled)

	for _, id := range w.ObjectIDs() {
		o, _ := w.Object(id)
		fmt.Fprintf(out, "\n%v %q\n", o.ID, o.Name)
		fmt.Fprintf(out, "  parent %v, owner %v, location %v, flags %v\n", o.Parent, o.Owner, o.Location, o.Flags)
		if len(o.Aliases) > 0 {
			fmt.Fprintf(out, "  aliases %s\n", quoteList(o.Aliases))
		}
		if len(o.Contents) > 0 {
			fmt.Fprintf(out, "  contents %s\n", idList(o.Contents))
		}
		for _, name := range sortedKeys(o.Props) {
			p := o.Props[name]
			// A slot is the definition unless an ancestor has the name
			// too, in which case it is this object's own value (§4.2).
			kind := "defined here"
			if o.Parent != world.Nothing {
				if _, _, err := w.LookupProp(o.Parent, name); err == nil {
					kind = "own value"
				}
			}
			details := []string{kind, "owner " + p.Owner.String(), "perms " + permString(p.Perms.String())}
			if p.Type != "" {
				details = append(details, "type "+p.Type)
			}
			if len(p.Schema) > 0 && string(p.Schema) != "null" {
				details = append(details, "schema "+string(p.Schema))
			}
			fmt.Fprintf(out, "  .%s = %s  (%s)\n", name, p.Value, strings.Join(details, ", "))
		}
		for _, key := range sortedKeys(o.Methods) {
			m := o.Methods[key]
			kind, _ := m.Kind()
			kindText := kind.String()
			if m.HasFallback() {
				kindText += " with a fallback rule"
			}
			fmt.Fprintf(out, "  :%s  (%s, version %d, owner %v, perms %s, care %s, budget %d)\n",
				m.Name, kindText, m.Version, m.Owner, permString(m.Perms.String()), m.Care, m.Budget)
			if len(m.Aliases) > 0 {
				fmt.Fprintf(out, "      aliases %s\n", quoteList(m.Aliases))
			}
			fmt.Fprintf(out, "      signature %q\n", m.Signature)
			if m.Body != "" {
				fmt.Fprintf(out, "      body %q\n", m.Body)
			}
			if len(m.Rule) > 0 {
				from := ""
				if m.RuleFrom > 0 {
					from = fmt.Sprintf(" (compiled from version %d)", m.RuleFrom)
				}
				fmt.Fprintf(out, "      rule%s %s\n", from, m.Rule)
			}
			fmt.Fprintf(out, "      contract %s\n", m.Contract)
			if len(m.Reads) > 0 {
				fmt.Fprintf(out, "      reads %s\n", quoteList(m.Reads))
			}
		}
	}

	fmt.Fprintf(out, "\nPlayers with accounts:\n")
	for _, id := range w.AccountIDs() {
		a, _ := w.Account(id)
		name := "(recycled)"
		if o, ok := w.Object(id); ok {
			name = fmt.Sprintf("%q", o.Name)
		}
		seen := a.LastSeen
		if seen == "" {
			seen = "never"
		}
		fmt.Fprintf(out, "  %v %s: quota %d, owns %d, last seen %s, password set\n", id, name, a.Quota, w.OwnedCount(id), seen)
	}
}

// permString shows an empty set of permission bits as "-".
func permString(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// idList renders object numbers separated by spaces.
func idList(ids []world.ObjID) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = id.String()
	}
	return strings.Join(parts, " ")
}

// quoteList renders strings quoted and separated by commas.
func quoteList(list []string) string {
	parts := make([]string, len(list))
	for i, s := range list {
		parts[i] = fmt.Sprintf("%q", s)
	}
	return strings.Join(parts, ", ")
}

// sortedKeys returns a map's keys in order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
