// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package contract

import (
	"strings"
	"testing"

	"github.com/fpl9000/nl-moo/internal/world"
)

// TestParseSelector covers the grammar of §7.8 for each kind.
func TestParseSelector(t *testing.T) {
	cases := []struct {
		text string
		kind Kind
		ok   bool
	}{
		// Object selectors.
		{"this", ObjectSel, true},
		{"caller.location", ObjectSel, true},
		{"  caller.location\t", ObjectSel, true}, // trimmed
		{"#412", ObjectSel, true},
		{"#-1", ObjectSel, true},
		{"#new1", ObjectSel, true},
		{"$container", ObjectSel, true},
		{"$container.owner", ObjectSel, true},
		{"args.target", ObjectSel, true},
		{"event.object.location", ObjectSel, true},
		{"created", ObjectSel, true},
		{"*", ObjectSel, true},
		{"", ObjectSel, false},
		{"caller .location", ObjectSel, false}, // no spaces inside
		{"caller.location ", ObjectSel, true},  // but trimmed at the ends
		{"*.location", ObjectSel, false},       // * takes no steps
		{"this.*", ObjectSel, false},           // only a property selector ends in .*
		{"this.contents[*]", ObjectSel, false}, // no fan-out outside Reads
		{"prep", ObjectSel, false},             // an expression root only
		{"result.value", ObjectSel, false},     // likewise
		{"thing", ObjectSel, false},            // unknown root
		{"#007", ObjectSel, false},             // not canonical
		{"#new0", ObjectSel, false},            // placeholders start at 1
		{"#new01", ObjectSel, false},           // canonical only
		{"#new", ObjectSel, false},             //
		{"$", ObjectSel, false},                //
		{"$1abc", ObjectSel, false},            // a name starts with a letter
		{"args", ObjectSel, false},             // args is a map
		{"event", ObjectSel, false},            // event is a map
		{"this.", ObjectSel, false},            //
		{"this..name", ObjectSel, false},       //
		{"this.na-me", ObjectSel, false},       //
		{"this.héllo", ObjectSel, false},       // ASCII names only
		{"this.location.owner.location", ObjectSel, true},

		// Property selectors.
		{"this.gold", PropertySel, true},
		{"caller.location.description", PropertySel, true},
		{"*.gold", PropertySel, true},
		{"dobj.*", PropertySel, true},
		{"*.*", PropertySel, true},
		{"created.description", PropertySel, true},
		{"this", PropertySel, false},                  // no property name
		{"*", PropertySel, false},                     //
		{"*.location.gold", PropertySel, false},       // after * only the name
		{"this.*.gold", PropertySel, false},           // * only last
		{"args.gold", PropertySel, false},             // args alone is no object
		{"args.target.gold", PropertySel, true},       //
		{"this.contents[*].name", PropertySel, false}, //

		// Read selectors.
		{"this.location.contents", ReadSel, true},
		{"this.location.contents[*].description", ReadSel, true},
		{"this.contents[*].contents[*].name", ReadSel, true},
		{"this.location.contents[*:50].name", ReadSel, true},
		{"this.contents[*:0]", ReadSel, false},
		{"this.contents[*:101]", ReadSel, false},
		{"this.contents[*:]", ReadSel, false},
		{"this.contents[*", ReadSel, false},
		{"this.contents[1]", ReadSel, false},
		{"*", ReadSel, false},
	}
	for _, c := range cases {
		s, err := Parse(c.text, c.kind)
		if (err == nil) != c.ok {
			t.Errorf("Parse(%q, %v): err = %v, want ok = %v", c.text, c.kind, err, c.ok)
			continue
		}
		if err == nil && s.Text != strings.Trim(c.text, " \t") {
			t.Errorf("Parse(%q).Text = %q", c.text, s.Text)
		}
	}
}

// TestParseSelectorParts checks the parsed form of a few selectors.
func TestParseSelectorParts(t *testing.T) {
	s, err := Parse("caller.location.description", PropertySel)
	if err != nil {
		t.Fatal(err)
	}
	if s.Root != RootCaller || len(s.Steps) != 1 || s.Steps[0].Name != "location" || s.Prop != "description" {
		t.Errorf("parsed %+v", s)
	}
	if op := s.ObjectPart(); op.Text != "caller.location" || op.Kind != ObjectSel {
		t.Errorf("ObjectPart = %+v", op)
	}
	if s, _ := Parse("#412", ObjectSel); s.Root != RootObjID || s.ID != 412 {
		t.Errorf("parsed %+v", s)
	}
	if s, _ := Parse("$container", ObjectSel); s.Root != RootSystem || s.Ref != "container" {
		t.Errorf("parsed %+v", s)
	}
	if s, _ := Parse("this.c[*:50].d[*]", ReadSel); len(s.Steps) != 4 || s.Steps[1].Cap != 50 || !s.Steps[3].Fanout {
		t.Errorf("parsed %+v", s)
	}
	if !IsPlaceholder("#new12") || IsPlaceholder("#new") || IsPlaceholder("#12") {
		t.Error("IsPlaceholder")
	}
}

// TestCheckSelectorPlaces is the table of §7.8, "Which roots may appear
// where", plus the length and fan-out limits and the wizard-only wildcard.
func TestCheckSelectorPlaces(t *testing.T) {
	plain := SaveContext{}
	wizard := SaveContext{WizardOwned: true}
	hook := SaveContext{Hook: true}
	cases := []struct {
		name  string
		text  string
		kind  Kind
		place Place
		ctx   SaveContext
		ok    bool
	}{
		{"this in a contract", "this", ObjectSel, InContract, plain, true},
		{"caller in an effect", "caller", ObjectSel, InEffect, plain, true},
		{"caller in reads", "caller.name", ReadSel, InReads, plain, true},
		{"dobj in a command", "dobj", ObjectSel, InContract, plain, true},
		{"dobj in a hook", "dobj", ObjectSel, InContract, hook, false},
		{"iobj in a hook's reads", "iobj.name", ReadSel, InReads, hook, false},
		{"event in a hook", "event.object", ObjectSel, InEffect, hook, true},
		{"event in a command", "event.object", ObjectSel, InContract, plain, false},
		{"created in a contract", "created", ObjectSel, InContract, plain, true},
		{"created property in a contract", "created.description", PropertySel, InContract, plain, true},
		{"created in an effect", "created", ObjectSel, InEffect, plain, false},
		{"created with steps", "created.location", ObjectSel, InContract, plain, false},
		{"placeholder in an effect", "#new1", ObjectSel, InEffect, plain, true},
		{"placeholder in a contract", "#new1", ObjectSel, InContract, plain, false},
		{"placeholder in reads", "#new1.name", ReadSel, InReads, plain, false},
		{"literal everywhere", "#412", ObjectSel, InEffect, plain, true},
		{"$name everywhere", "$container", ObjectSel, InContract, plain, true},
		{"wildcard in a wizard contract", "*", ObjectSel, InContract, wizard, true},
		{"wildcard in a plain contract", "*", ObjectSel, InContract, plain, false},
		{"wildcard in an effect", "*", ObjectSel, InEffect, wizard, false},
		{"property wildcard, wizard", "dobj.*", PropertySel, InContract, wizard, true},
		{"property wildcard, plain", "dobj.*", PropertySel, InContract, plain, false},
		{"double wildcard, plain", "*.*", PropertySel, InContract, plain, false},
		{"object wildcard property, plain", "*.gold", PropertySel, InContract, plain, false},
		{"property selector in an effect", "this.gold", PropertySel, InEffect, plain, false},
		{"read selector in a contract", "this.name", ReadSel, InContract, plain, false},
		{"object selector in reads", "this.name", ObjectSel, InReads, plain, false},
		{"8 steps", "this.a.b.c.d.e.f.g.h", ObjectSel, InContract, plain, true},
		{"9 steps", "this.a.b.c.d.e.f.g.h.i", ObjectSel, InContract, plain, false},
		{"8 steps with the property", "this.a.b.c.d.e.f.g.h", PropertySel, InContract, plain, true},
		{"9 steps with the property", "this.a.b.c.d.e.f.g.h.i", PropertySel, InContract, plain, false},
		{"2 fan-outs", "this.contents[*].contents[*].name", ReadSel, InReads, plain, true},
		{"3 fan-outs", "this.contents[*].contents[*].contents[*]", ReadSel, InReads, plain, false},
		{"cap 100", "this.contents[*:100]", ReadSel, InReads, plain, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Check(c.text, c.kind, c.place, c.ctx)
			if (err == nil) != c.ok {
				t.Fatalf("Check(%q) = %v, want ok = %v", c.text, err, c.ok)
			}
			if err != nil && !strings.Contains(err.Error(), c.text) {
				t.Errorf("the error %q does not name the selector", err)
			}
		})
	}
	if err := CheckReads([]string{"this.name", "this.contents[*].name"}, plain); err != nil {
		t.Error(err)
	}
	if err := CheckReads([]string{"this.name", "*"}, plain); err == nil || !strings.Contains(err.Error(), "reads[1]") {
		t.Errorf("CheckReads = %v", err)
	}
}

// TestResolve covers resolving object selectors against a world (§7.8,
// "Resolving a selector").
func TestResolve(t *testing.T) {
	w := newWorld(t)
	r := &resolver{w: w, who: fran, b: &Bindings{This: lamp, Caller: fran, Dobj: world.Nothing, Iobj: chest,
		Args: map[string]jsonRaw{"target": jsonRaw(`"#412"`), "word": jsonRaw(`"xyzzy"`), "m": jsonRaw(`{"k":"#78"}`)}},
		quotas: FixedQuota(20)}
	cases := []struct {
		text    string
		want    world.ObjID
		nothing bool
		errHas  string
	}{
		{"this", lamp, false, ""},
		{"caller.location", garden, false, ""},
		{"this.location.location", garden, false, ""}, // the lamp is in Fran's hands
		{"iobj.owner", michelle, false, ""},
		{"$container", cont, false, ""},
		{"args.target", genie, false, ""},
		{"args.m.k", cellar, false, ""},
		{"#412", genie, false, ""},
		{"dobj", 0, false, "#-1"},
		{"dobj", world.Nothing, true, ""},
		{"$nothing", world.Nothing, true, ""},
		{"dobj.location", 0, true, "through #-1"},
		{"#500", 0, false, "recycled"},
		{"#9999", 0, false, "does not exist"},
		{"args.word", 0, false, "not an object"},
		{"args.missing", 0, false, "no missing"},
		{"this.genie_present", 0, false, "not an object"},
		{"this.nosuch", 0, false, "no property"},
		{"this.secret", 0, false, "not readable"}, // Michelle's, no r bit
		{"$nosuch", 0, false, "no property"},
		{"$welcome_msg", 0, false, "not an object"},
		{"$settings.k", 0, false, "not an object"}, // a map on #0 is no object to step into
		{"#0.settings.k", cellar, false, ""},       // but #0's map itself can be read
		{"event.object", 0, false, "only in hooks"},
	}
	for _, c := range cases {
		s, err := Parse(c.text, ObjectSel)
		if err != nil {
			t.Fatalf("Parse(%q): %v", c.text, err)
		}
		got, err := r.object(s, c.nothing)
		if c.errHas != "" {
			if err == nil || !strings.Contains(err.Error(), c.errHas) {
				t.Errorf("%q: err = %v, want one containing %q", c.text, err, c.errHas)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%q = %v, %v; want %v", c.text, got, err, c.want)
		}
	}
	// A wizard may read what Fran may not.
	r.who = wiz
	if _, err := r.step(lamp, "secret"); err != nil {
		t.Errorf("wizard read: %v", err)
	}
	// quota reads players.quota through the QuotaSource.
	if v, err := r.step(fran, "quota"); err != nil || describeAny(v) != "a number" {
		t.Errorf("quota = %v, %v", v, err)
	}
	if _, err := r.step(lamp, "quota"); err == nil {
		t.Error("a thing has no quota")
	}
}
