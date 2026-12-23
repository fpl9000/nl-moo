// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package bootstrap

import (
	"encoding/json"
	"fmt"

	"github.com/fpl9000/nl-moo/internal/world"
)

// Demo holds the object numbers AddDemo made.
type Demo struct {
	Garden, North, South, Lamp, Chest world.ObjID
}

// AddDemo furnishes a new world with a little to play with: a second room,
// the garden, north of the first room, joined to it by the exits north (n)
// and south (s), and in the first room a brass lamp (lamp) and an oak chest
// (chest), all owned by #2. "nl-moo init -demo" uses it, and so do the
// session-transcript tests, because the building commands that would make
// these from inside the world arrive only with M7, and M6's milestone is to
// walk between two rooms and take and give things (plan M6, "Done when").
func AddDemo(w *world.World) (Demo, error) {
	var d Demo
	err := func() error {
		start, err := SystemName(w, "player_start")
		if err != nil {
			return err
		}
		mk := func(parent world.ObjID, name string, aliases []string, flags world.ObjFlags, where world.ObjID) (world.ObjID, error) {
			id, err := w.Create(parent, FirstPlayer, name, flags)
			if err != nil {
				return world.Nothing, err
			}
			if len(aliases) > 0 {
				if err := w.SetAliases(id, aliases); err != nil {
					return world.Nothing, err
				}
			}
			if where != world.Nothing {
				if err := w.Move(id, where); err != nil {
					return world.Nothing, err
				}
			}
			return id, nil
		}
		set := func(id world.ObjID, prop string, v any) error {
			b, err := json.Marshal(v)
			if err != nil {
				return err
			}
			return w.SetProp(id, prop, b)
		}
		if d.Garden, err = mk(3, "garden", nil, world.FlagRoom, world.Nothing); err != nil {
			return err
		}
		if err := set(d.Garden, "description", "A small walled garden, with a gate to the south."); err != nil {
			return err
		}
		if err := set(start, "description", "A plain room with a doorway to the north."); err != nil {
			return err
		}
		exit := func(name, alias string, from, to world.ObjID, leave, arrive string) (world.ObjID, error) {
			id, err := mk(4, name, []string{alias}, world.FlagExit, from)
			if err != nil {
				return world.Nothing, err
			}
			for prop, v := range map[string]string{"destination": to.String(), "oleave_msg": leave, "oarrive_msg": arrive} {
				if err := set(id, prop, v); err != nil {
					return world.Nothing, err
				}
			}
			return id, nil
		}
		if d.North, err = exit("north", "n", start, d.Garden, "leaves north", "arrives from the south"); err != nil {
			return err
		}
		if d.South, err = exit("south", "s", d.Garden, start, "leaves south", "arrives from the north"); err != nil {
			return err
		}
		if d.Lamp, err = mk(5, "brass lamp", []string{"lamp"}, 0, start); err != nil {
			return err
		}
		if err := set(d.Lamp, "description", "A dented brass lamp."); err != nil {
			return err
		}
		if d.Chest, err = mk(6, "oak chest", []string{"chest"}, 0, start); err != nil {
			return err
		}
		return set(d.Chest, "description", "A heavy oak chest with an iron lock.")
	}()
	if err != nil {
		return Demo{}, fmt.Errorf("bootstrap: the demo objects: %w", err)
	}
	return d, nil
}
