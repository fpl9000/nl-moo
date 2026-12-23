// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

package mech

// This file evaluates expressions (§4.5, "The expression language"). The
// language is deliberately not Turing-complete: no loops, no recursion, no
// user-defined functions and no reassignable variables, so an evaluation
// finishes in time proportional to the size of the expression and of the
// lists it touches. Every step is still counted against the work limit of
// the whole call tree (§4.5, "Limits"), which a long chain of calls could
// otherwise exceed.
//
// Errors are strict on purpose: reading through #-1 or a recycled object, a
// property the object does not have, an absent map key, an operator on the
// wrong kinds, a guard that is not a boolean. The most common mistake in a
// hand-written rule is a misspelled property name, and treating a missing
// property as null would turn every typo into a guard that silently
// evaluates false (§4.5, "Paths").
//
// Errors name kinds, not values, because a diagnostic goes to the object's
// owner, who may not be allowed to read a value the method read (§7.4,
// "Diagnostics").

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/fpl9000/nl-moo/internal/contract"
	"github.com/fpl9000/nl-moo/internal/world"
)

// Limits on one call tree (§4.5, "Limits"). Both are fixed, and no one can
// raise them, a wizard included (decided Dec 21, 2026).
const (
	MaxSteps      = 100_000
	MaxExecutions = 64
	MaxInsideHops = 64
)

// evalError is an evaluation error (§4.5, "Runtime errors"). limit marks an
// exceeded limit, which the executions log records with its own verdict.
type evalError struct {
	msg   string
	limit bool
}

func (e *evalError) Error() string { return e.msg }

func evalErr(format string, args ...any) error {
	return &evalError{msg: fmt.Sprintf(format, args...)}
}

// isLimit reports whether err is an exceeded limit.
func isLimit(err error) bool {
	var e *evalError
	return errors.As(err, &e) && e.limit
}

// meter counts the work and the executions of one call tree.
type meter struct {
	steps      int
	executions int
}

// binding holds the values of the roots for one execution (§4.5, "Roots").
type binding struct {
	this, caller, dobj, iobj world.ObjID
	prep                     any            // a string, or nil when there is no preposition
	args                     map[string]any // named arguments
	event                    any            // a hook's payload, or nil
}

// env is everything an expression is evaluated against.
type env struct {
	// w is the state at the most recent sequence point, plus the objects
	// that this execution's creates have made since then (§4.5,
	// "Evaluation"). Evaluation never changes it.
	w *world.World
	// who is the identity whose read rights every property read uses: the
	// method's owner, or the typing player for a method acting as that
	// player (§4.5, "Read permissions").
	who world.PlayerID
	// acting is true when the method acts as the typing player, which lets
	// match() find an object by number anywhere (§4.5, "Functions").
	acting bool
	b      *binding
	ph     map[string]world.ObjID // placeholder -> provisional object
	draws  []float64
	m      *meter
	// result is the root result inside a call's then branches (§4.5,
	// "Calls"), and nil elsewhere.
	result map[string]any
}

// charge counts n steps of work.
func (e *env) charge(n int) error {
	e.m.steps += n
	if e.m.steps > MaxSteps {
		return &evalError{msg: fmt.Sprintf("the call tree did more than %d steps of work, the limit (§4.5)", MaxSteps), limit: true}
	}
	return nil
}

// chargeString counts the work of reading or building a string: one step for
// every 64 characters (§4.5, "Functions").
func (e *env) chargeString(s string) error { return e.charge(len(s) / 64) }

// eval evaluates an expression.
func (e *env) eval(n node) (any, error) {
	if err := e.charge(1); err != nil {
		return nil, err
	}
	switch t := n.(type) {
	case *litNode:
		if s, ok := t.v.(string); ok {
			if err := e.chargeString(s); err != nil {
				return nil, err
			}
		}
		return t.v, nil
	case *pathNode:
		return e.path(t)
	case *callNode:
		return e.call(t)
	case *unaryNode:
		x, err := e.boolean(t.x, "!")
		if err != nil {
			return nil, err
		}
		return !x, nil
	case *binNode:
		return e.binary(t)
	}
	return nil, evalErr("internal error: unknown expression node %T", n)
}

// boolean evaluates n, which must give a boolean: there is no truthiness
// (§4.5, "Operators").
func (e *env) boolean(n node, op string) (bool, error) {
	v, err := e.eval(n)
	if err != nil {
		return false, err
	}
	b, ok := v.(bool)
	if !ok {
		return false, evalErr("%s needs a boolean, not %s, at column %d (there is no truthiness: say what you mean, such as len(x) == 0)", op, kindName(v), n.at()+1)
	}
	return b, nil
}

// guard evaluates a guard, which must be a boolean.
func (e *env) guard(x *Expr) (bool, error) {
	v, err := e.eval(x.n)
	if err != nil {
		return false, err
	}
	b, ok := v.(bool)
	if !ok {
		return false, evalErr("the guard %q is %s, not a boolean", x.Src, kindName(v))
	}
	return b, nil
}

func (e *env) binary(t *binNode) (any, error) {
	switch t.op {
	case "&&", "||":
		l, err := e.boolean(t.l, t.op)
		if err != nil {
			return nil, err
		}
		// Short-circuit, so a guard can test that something exists before
		// reading from it: valid(dobj) && dobj.open.
		if (t.op == "&&" && !l) || (t.op == "||" && l) {
			return l, nil
		}
		return e.boolean(t.r, t.op)
	}
	l, err := e.eval(t.l)
	if err != nil {
		return nil, err
	}
	r, err := e.eval(t.r)
	if err != nil {
		return nil, err
	}
	switch t.op {
	case "==":
		return equal(l, r), nil
	case "!=":
		return !equal(l, r), nil
	case "in":
		list, ok := r.([]any)
		if !ok {
			return nil, evalErr("the right side of in must be a list, not %s, at column %d", kindName(r), t.pos+1)
		}
		if err := e.charge(len(list)); err != nil {
			return nil, err
		}
		for _, x := range list {
			if equal(l, x) {
				return true, nil
			}
		}
		return false, nil
	case "+":
		if ls, ok := l.(string); ok {
			if rs, ok := r.(string); ok {
				s := ls + rs
				return s, e.chargeString(s)
			}
		}
		fallthrough
	case "-", "<", "<=", ">", ">=":
		ln, lok := l.(float64)
		rn, rok := r.(float64)
		if !lok || !rok {
			what := "two numbers"
			if t.op == "+" {
				what = "two numbers or two strings"
			}
			return nil, evalErr("%s needs %s, not %s and %s, at column %d", t.op, what, kindName(l), kindName(r), t.pos+1)
		}
		switch t.op {
		case "+":
			return checkNumber(ln + rn)
		case "-":
			return checkNumber(ln - rn)
		case "<":
			return ln < rn, nil
		case "<=":
			return ln <= rn, nil
		case ">":
			return ln > rn, nil
		case ">=":
			return ln >= rn, nil
		}
	}
	return nil, evalErr("internal error: unknown operator %s", t.op)
}

// checkNumber rejects a result that JSON cannot hold.
func checkNumber(f float64) (any, error) {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return nil, evalErr("the arithmetic overflowed")
	}
	return f, nil
}

// path evaluates a path: its root, then each name step.
func (e *env) path(p *pathNode) (any, error) {
	v, err := e.root(p)
	if err != nil {
		return nil, err
	}
	for _, name := range p.steps {
		if err := e.charge(1); err != nil {
			return nil, err
		}
		if v, err = e.step(v, name); err != nil {
			return nil, fmt.Errorf("%s: %w", p.text, err)
		}
	}
	return v, nil
}

// root evaluates a path's root.
func (e *env) root(p *pathNode) (any, error) {
	switch p.root {
	case rootThis:
		return e.b.this, nil
	case rootCaller:
		return e.b.caller, nil
	case rootDobj:
		return e.b.dobj, nil
	case rootIobj:
		return e.b.iobj, nil
	case rootPrep:
		return e.b.prep, nil
	case rootArgs:
		return e.b.args, nil
	case rootEvent:
		return e.b.event, nil
	case rootResult:
		if e.result == nil {
			return nil, evalErr("result is bound only inside a call's then branches")
		}
		return e.result, nil
	case rootObjID:
		return p.id, nil
	case rootPlaceholder:
		id, ok := e.ph[p.ref]
		if !ok {
			return nil, evalErr("%s names no object created by an earlier create of this outcome", p.ref)
		}
		return id, nil
	case rootSystem:
		return e.system(p.ref)
	}
	return nil, evalErr("internal error: unknown root")
}

// system evaluates $name: the object stored in #0.name, looked up every time
// (§12.1, "The system object and $name").
func (e *env) system(name string) (world.ObjID, error) {
	v, err := e.objectStep(world.SystemObject, name)
	if err != nil {
		return world.Nothing, evalErr("$%s: %v", name, err)
	}
	id, ok := v.(world.ObjID)
	if !ok {
		return world.Nothing, evalErr("$%s: #0.%s holds %s, not an object", name, name, kindName(v))
	}
	return id, nil
}

// step reads .name from v (§4.5, "Paths"): an engine field or an inherited
// property of an object, or a key of a map.
func (e *env) step(v any, name string) (any, error) {
	switch t := v.(type) {
	case world.ObjID:
		return e.objectStep(t, name)
	case map[string]any:
		x, ok := t[name]
		if !ok {
			return nil, evalErr("the map has no key %q", name)
		}
		return x, nil
	}
	return nil, evalErr("cannot read .%s of %s", name, kindName(v))
}

// objectStep reads an engine field, quota, or a property of object id, with
// the read rights of e.who.
func (e *env) objectStep(id world.ObjID, name string) (any, error) {
	if id == world.Nothing {
		return nil, evalErr("cannot read .%s through #-1", name)
	}
	o, ok := e.w.Object(id)
	if !ok {
		if e.w.IsRecycled(id) {
			return nil, evalErr("cannot read .%s of %v, which has been recycled", name, id)
		}
		return nil, evalErr("cannot read .%s of %v, which does not exist", name, id)
	}
	switch name {
	case "name":
		return o.Name, e.chargeString(o.Name)
	case "aliases":
		out := make([]any, len(o.Aliases))
		for i, a := range o.Aliases {
			out[i] = a
		}
		return out, e.charge(len(out))
	case "location":
		return o.Location, nil
	case "contents":
		// Contents are in object-number order (§7.8, "Order of contents").
		out := make([]any, len(o.Contents))
		for i, c := range o.Contents {
			out[i] = c
		}
		return out, e.charge(len(out))
	case "parent":
		return o.Parent, nil
	case "owner":
		return o.Owner, nil
	case "quota":
		// quota is a read-only view of players.quota that anyone may read
		// (§4.2).
		if !o.Flags.Has(world.FlagPlayer) {
			return nil, evalErr("%v is not a player, so it has no quota", id)
		}
		q, err := e.w.Quota(id)
		if err != nil {
			return nil, evalErr("%v has no quota on record", id)
		}
		return float64(q), nil
	}
	v, found, err := e.optionalProp(id, name)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, evalErr("%v has no property %q", id, name)
	}
	return v, nil
}

// optionalProp reads property name of a live object id with e.who's read
// rights. found is false when the object has no such property, defined or
// inherited; a property e.who may not read is an error.
func (e *env) optionalProp(id world.ObjID, name string) (v any, found bool, err error) {
	if err := e.w.CheckReadProp(e.who, id, name); err != nil {
		switch {
		case errors.Is(err, world.ErrNoSuchProperty):
			return nil, false, nil
		case errors.Is(err, world.ErrPermission):
			return nil, true, evalErr("%v.%s is not readable by the method's owner", id, name)
		}
		return nil, true, evalErr("cannot read %v.%s: %v", id, name, err)
	}
	p, _, err := e.w.LookupProp(id, name)
	if err != nil {
		return nil, false, nil
	}
	if err := e.charge(1 + len(p.Value)/64); err != nil {
		return nil, true, err
	}
	v, err = fromJSON(p.Value)
	if err != nil {
		return nil, true, evalErr("%v.%s: %v", id, name, err)
	}
	return v, true, nil
}

// objectArg evaluates n, which must give an object reference.
func (e *env) objectArg(fn string, n node) (world.ObjID, error) {
	v, err := e.eval(n)
	if err != nil {
		return 0, err
	}
	id, ok := v.(world.ObjID)
	if !ok {
		return 0, evalErr("%s() needs an object, not %s", fn, kindName(v))
	}
	return id, nil
}

func (e *env) liveArg(fn string, n node) (*world.Object, error) {
	id, err := e.objectArg(fn, n)
	if err != nil {
		return nil, err
	}
	o, ok := e.w.Object(id)
	if !ok {
		return nil, evalErr("%s() needs a live object, not %v", fn, id)
	}
	return o, nil
}

func (e *env) stringArg(fn string, n node) (string, error) {
	v, err := e.eval(n)
	if err != nil {
		return "", err
	}
	s, ok := v.(string)
	if !ok {
		return "", evalErr("%s() needs a string, not %s", fn, kindName(v))
	}
	return s, e.chargeString(s)
}

func (e *env) numberArg(fn string, n node) (float64, error) {
	v, err := e.eval(n)
	if err != nil {
		return 0, err
	}
	f, ok := v.(float64)
	if !ok {
		return 0, evalErr("%s() needs a number, not %s", fn, kindName(v))
	}
	return f, nil
}

func (e *env) listArg(fn string, n node) ([]any, error) {
	v, err := e.eval(n)
	if err != nil {
		return nil, err
	}
	l, ok := v.([]any)
	if !ok {
		return nil, evalErr("%s() needs a list, not %s", fn, kindName(v))
	}
	return l, e.charge(len(l))
}

// flagNames maps the names has_flag() accepts to flags (§4.5). "programmer"
// is accepted now and reports false until M6 adds the Programmer flag (plan
// M6; M1 rework item R7).
var flagNames = map[string]world.ObjFlags{
	"player": world.FlagPlayer, "room": world.FlagRoom, "exit": world.FlagExit,
	"wizard": world.FlagWizard, "fertile": world.FlagFertile, "frozen": world.FlagFrozen,
	"vehicle": world.FlagVehicle, "programmer": 0,
}

func (e *env) flagArg(fn string, n node) (world.ObjFlags, error) {
	s, err := e.stringArg(fn, n)
	if err != nil {
		return 0, err
	}
	f, ok := flagNames[s]
	if !ok {
		return 0, evalErr("%s(): %q is not a flag; the flags are player, room, exit, wizard, programmer, fertile, frozen and vehicle", fn, s)
	}
	return f, nil
}

// wholeIndex converts a number that must be a whole number.
func wholeIndex(fn string, f float64) (int, error) {
	if f != math.Trunc(f) || math.IsInf(f, 0) || math.Abs(f) > 1<<31 {
		return 0, evalErr("%s() needs a whole number, not %s", fn, formatNumber(f))
	}
	return int(f), nil
}

// call evaluates a built-in function (§4.5, "Functions").
func (e *env) call(c *callNode) (any, error) {
	a := c.args
	switch c.name {
	case "valid":
		v, err := e.eval(a[0])
		if err != nil {
			return nil, err
		}
		id, ok := v.(world.ObjID)
		return ok && id != world.Nothing && e.w.IsLive(id), nil
	case "has":
		o, err := e.liveArg("has", a[0])
		if err != nil {
			return nil, err
		}
		p, err := e.stringArg("has", a[1])
		if err != nil {
			return nil, err
		}
		if world.IsObjectField(p) {
			return true, nil
		}
		_, _, lerr := e.w.LookupProp(o.ID, p)
		return lerr == nil, nil
	case "has_flag":
		o, err := e.liveArg("has_flag", a[0])
		if err != nil {
			return nil, err
		}
		f, err := e.flagArg("has_flag", a[1])
		if err != nil {
			return nil, err
		}
		return f != 0 && o.Flags.Has(f), nil
	case "inside":
		return e.inside(a)
	case "len":
		v, err := e.eval(a[0])
		if err != nil {
			return nil, err
		}
		switch t := v.(type) {
		case []any:
			return float64(len(t)), nil
		case string:
			return float64(utf8.RuneCountInString(t)), e.chargeString(t)
		}
		return nil, evalErr("len() needs a list or a string, not %s", kindName(v))
	case "names":
		list, err := e.listArg("names", a[0])
		if err != nil {
			return nil, err
		}
		r := &rendering{e: e, reader: world.Nothing, forms: map[world.ObjID]form{}, plural: map[world.ObjID]bool{}}
		if err := r.names(list); err != nil {
			return nil, err
		}
		var b strings.Builder
		for _, s := range r.segs {
			b.WriteString(s.s)
		}
		return b.String(), nil
	case "without":
		list, err := e.listArg("without", a[0])
		if err != nil {
			return nil, err
		}
		x, err := e.eval(a[1])
		if err != nil {
			return nil, err
		}
		out := []any{}
		for _, v := range list {
			if !equal(v, x) {
				out = append(out, v)
			}
		}
		return out, nil
	case "with_flag", "without_flag":
		list, err := e.listArg(c.name, a[0])
		if err != nil {
			return nil, err
		}
		f, err := e.flagArg(c.name, a[1])
		if err != nil {
			return nil, err
		}
		out := []any{}
		for _, v := range list {
			id, ok := v.(world.ObjID)
			o, live := e.w.Object(id)
			if !ok || !live {
				return nil, evalErr("%s() needs a list of live objects, but it holds %s", c.name, kindName(v))
			}
			if (f != 0 && o.Flags.Has(f)) == (c.name == "with_flag") {
				out = append(out, v)
			}
		}
		return out, nil
	case "min", "max":
		x, err := e.numberArg(c.name, a[0])
		if err != nil {
			return nil, err
		}
		y, err := e.numberArg(c.name, a[1])
		if err != nil {
			return nil, err
		}
		if c.name == "min" {
			return math.Min(x, y), nil
		}
		return math.Max(x, y), nil
	case "random":
		f, err := e.numberArg("random", a[0])
		if err != nil {
			return nil, err
		}
		i, err := wholeIndex("random", f)
		if err != nil {
			return nil, err
		}
		if i < 0 || i >= len(e.draws) {
			return nil, evalErr("random(%d): the rule makes %d draws, so the index must be 0 to %d", i, len(e.draws), len(e.draws)-1)
		}
		return e.draws[i], nil
	case "list":
		out := make([]any, 0, len(a))
		for _, n := range a {
			v, err := e.eval(n)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case "dict":
		out := make(map[string]any, len(a)/2)
		for i := 0; i < len(a); i += 2 {
			k, err := e.stringArg("dict", a[i])
			if err != nil {
				return nil, evalErr("dict(): every key must be a string")
			}
			if _, dup := out[k]; dup {
				return nil, evalErr("dict(): the key %q appears twice", k)
			}
			v, err := e.eval(a[i+1])
			if err != nil {
				return nil, err
			}
			out[k] = v
		}
		return out, nil
	case "split":
		s, err := e.stringArg("split", a[0])
		if err != nil {
			return nil, err
		}
		sep, err := e.stringArg("split", a[1])
		if err != nil {
			return nil, err
		}
		if sep == "" {
			return nil, evalErr("split() needs a separator that is not empty")
		}
		parts := strings.Split(s, sep)
		out := make([]any, len(parts))
		for i, p := range parts {
			out[i] = p
		}
		return out, e.charge(len(out))
	case "at":
		list, err := e.listArg("at", a[0])
		if err != nil {
			return nil, err
		}
		f, err := e.numberArg("at", a[1])
		if err != nil {
			return nil, err
		}
		i, err := wholeIndex("at", f)
		if err != nil {
			return nil, err
		}
		if i < 0 || i >= len(list) {
			return nil, evalErr("at(): index %d is out of range for a list of %d", i, len(list))
		}
		return list[i], nil
	case "trim":
		s, err := e.stringArg("trim", a[0])
		if err != nil {
			return nil, err
		}
		return strings.TrimSpace(s), nil
	case "lower":
		s, err := e.stringArg("lower", a[0])
		if err != nil {
			return nil, err
		}
		return strings.ToLower(s), nil
	case "is_json":
		s, err := e.stringArg("is_json", a[0])
		if err != nil {
			return nil, err
		}
		return json.Valid([]byte(s)) && contract.CheckWellFormed([]byte(s)) == nil, nil
	case "parse_json":
		s, err := e.stringArg("parse_json", a[0])
		if err != nil {
			return nil, err
		}
		if !json.Valid([]byte(s)) || contract.CheckWellFormed([]byte(s)) != nil {
			return nil, evalErr("parse_json() was given text that is not one JSON value; test it with is_json() first")
		}
		v, err := fromJSON(json.RawMessage(s))
		if err != nil {
			return nil, evalErr("parse_json(): %v", err)
		}
		return v, nil
	case "match":
		s, err := e.stringArg("match", a[0])
		if err != nil {
			return nil, err
		}
		if len(a) == 2 {
			// match(s, where): only the contents of where (added Dec 22,
			// 2026, for taking things out of a container).
			where, err := e.objectArg("match", a[1])
			if err != nil {
				return nil, err
			}
			return e.matchIn(s, where)
		}
		return e.match(s)
	case "id":
		id, err := e.objectArg("id", a[0])
		if err != nil {
			return nil, err
		}
		return id.String(), nil
	}
	if _, ok := textFuncs[c.name]; ok {
		return nil, evalErr("the text function %s() may be used only in a template", c.name)
	}
	return nil, evalErr("internal error: unknown function %s()", c.name)
}

// inside reports whether x is y or is contained in y at any depth, walking
// x's location chain, at most MaxInsideHops hops (§4.5).
func (e *env) inside(a []node) (any, error) {
	x, err := e.objectArg("inside", a[0])
	if err != nil {
		return nil, err
	}
	y, err := e.objectArg("inside", a[1])
	if err != nil {
		return nil, err
	}
	if !e.w.IsLive(x) {
		return nil, evalErr("inside() needs a live object, not %v", x)
	}
	cur := x
	for hops := 0; ; hops++ {
		if cur == y {
			return true, nil
		}
		if hops == MaxInsideHops {
			return nil, evalErr("inside() walked more than %d hops", MaxInsideHops)
		}
		if err := e.charge(1); err != nil {
			return nil, err
		}
		o, ok := e.w.Object(cur)
		if !ok || o.Location == world.Nothing {
			return false, nil
		}
		cur = o.Location
	}
}

// match finds the object that a phrase names for caller (§4.5, "Functions";
// §9.1, step 4), or #-1 when nothing, or more than one object, matches.
// matchIn is match(s, where): it matches the phrase by name and alias
// among the contents of where alone, retrying without a leading article,
// and never treats "me", "here", an object number or a $name specially
// (§4.5, "Functions"). A where that is not a valid object gives #-1, and so
// does a phrase that names nothing or several things there. Each object
// compared costs one step, as for match(s).
func (e *env) matchIn(phrase string, where world.ObjID) (any, error) {
	if where == world.Nothing || !e.w.IsLive(where) {
		return world.Nothing, nil
	}
	var cost error
	res := MatchIn(e.w, where, phrase, func() {
		if cost == nil {
			cost = e.charge(1)
		}
	})
	if cost != nil {
		return nil, cost
	}
	return res.Obj, nil
}

func (e *env) match(phrase string) (any, error) {
	if !e.w.IsLive(e.b.caller) || e.b.caller == world.Nothing {
		return world.Nothing, nil
	}
	var cost error
	res := MatchObject(e.w, e.b.caller, phrase, MatchOptions{
		Anywhere: e.acting,
		Compare: func() {
			if cost == nil {
				cost = e.charge(1)
			}
		},
		System: func(name string) (world.ObjID, bool) {
			id, err := e.system(name)
			return id, err == nil
		},
	})
	if cost != nil {
		return nil, cost
	}
	return res.Obj, nil
}
