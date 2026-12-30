// Copyright (C) 2026 Francis Litterio
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU Affero General Public License as published by the
// Free Software Foundation, either version 3 of the License, or (at your
// option) any later version. See the LICENSE file for the full text.

// Package parser is stage 1 of the hybrid parser of design §9.1: the
// deterministic grammar that turns a typed line into a method to run, with
// its bindings, and no inference. Built-in commands are matched before it
// (§9.1, "Built-in commands come first"), by internal/session.
//
// Parse is a pure function of the world it is given. The session layer runs
// it on the engine's writer goroutine, in the same step that starts the
// method (engine.Dispatch), so the names in a command are matched against
// the world as it is when the command runs (§9.1, "When names are
// matched").
//
// The steps, numbered as in §9.1:
//
//  1. Shorthand: a line starting with " or : becomes say or emote.
//  2. Verb: the longest run of words at the start of the line that is the
//     name or an alias of a method on the player, the room or an object in
//     reach. Failing that, a line that is the name or an alias of an exit
//     in the player's location runs that exit's go method.
//  3. Preposition: the rest of the line is split at the first preposition,
//     taking the longest one that starts there.
//  4. Objects: each phrase is matched by name and alias against the
//     player's inventory and the room's contents (mech.MatchObject), and an
//     ambiguous phrase gets a disambiguation prompt.
//  5. Search: the player, the room, the direct object and the indirect
//     object are searched, each with its parent chain, for a method whose
//     name or alias is the verb and whose signature fits.
//  6. Misses: "I see no lamp here." when a phrase names nothing anywhere in
//     reach, and otherwise "I don't understand that." until stage 2 of the
//     parser exists (M13).
package parser

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/fpl9000/nl-moo/internal/contract"
	"github.com/fpl9000/nl-moo/internal/mech"
	"github.com/fpl9000/nl-moo/internal/world"
)

// Replies the parser gives itself, with no method run (§9.1, step 6).
const (
	// DontUnderstand is LambdaMOO's reply to a line stage 1 cannot place.
	// Stage 2 (M13) will take such lines instead.
	DontUnderstand = "I don't understand that."
)

// Slot names a place in a command that an object phrase fills.
type Slot int

const (
	SlotDobj Slot = iota + 1 // the direct-object phrase
	SlotIobj                 // the indirect-object phrase
	SlotExit                 // the whole line, naming an exit (step 2)
)

// Command is a method to run, with the bindings of §9.1: what the engine's
// InvokeRequest needs, less who typed it.
type Command struct {
	// This is the object the method was found through, Definer the object
	// on This's parent chain that defines it, and Method its name.
	This, Definer world.ObjID
	Method        string
	// Dobj and Iobj are the matched objects, Nothing when a phrase matched
	// nothing or was absent. Prep is the preposition's group name, or nil.
	Dobj, Iobj world.ObjID
	Prep       *string
	// Args are the words as typed: verb, argstr, dobjstr, prepstr and
	// iobjstr, each "" when absent, and, with a preposition, the
	// indirect-object phrase again under the group's name.
	Args map[string]string
}

// Pending is a disambiguation prompt waiting for the player's answer. The
// session keeps it and hands it back to Answer with the next line.
type Pending struct {
	// Line is the command as typed, after the shorthand of step 1.
	Line string
	// Slot is the phrase that was ambiguous, Phrase its words, and
	// Candidates the objects it matched, in object-number order.
	Slot       Slot
	Phrase     string
	Candidates []world.ObjID
	// Chosen holds the answers to earlier prompts for the same line, when
	// both of its phrases were ambiguous.
	Chosen map[Slot]world.ObjID
}

// Result is what Parse or Answer decided: exactly one of a command to run,
// a reply to show, or a question to ask. All three empty means an empty
// line, which needs nothing.
type Result struct {
	Cmd   *Command
	Reply string
	Ask   *Pending
	// Prompt is the question to show with Ask, such as "Which chest do you
	// mean, the oak chest or the pine chest?"
	Prompt string
}

// Parse runs stage 1 on line for player against w.
func Parse(w *world.World, player world.ObjID, line string) Result {
	return parse(w, player, shorthand(line), nil)
}

// Answer takes a player's answer to a disambiguation prompt. The answer is
// matched, by name or alias or as an object number, against those of the
// prompt's candidates that are still in the player's reach, on the writer
// goroutine like every other match (§9.1, "When names are matched"). One
// match runs the original command with that object in the ambiguous place;
// several ask again among them. ok is false when the answer names none of
// them, and the session then treats the line as a new command.
func Answer(w *world.World, player world.ObjID, p *Pending, answer string) (r Result, ok bool) {
	reach := reachSet(w, player)
	var live []world.ObjID
	for _, c := range p.Candidates {
		if reach[c] || (p.Slot == SlotExit && isExitHere(w, player, c)) {
			live = append(live, c)
		}
	}
	picked := pick(w, live, answer)
	switch {
	case len(picked) == 0:
		return Result{}, false
	case len(picked) > 1:
		np := *p
		np.Candidates = picked
		return Result{Ask: &np, Prompt: prompt(w, np.Phrase, picked)}, true
	}
	chosen := map[Slot]world.ObjID{}
	for k, v := range p.Chosen {
		chosen[k] = v
	}
	chosen[p.Slot] = picked[0]
	return parse(w, player, p.Line, chosen), true
}

// shorthand applies step 1: " and : at the start of a line.
func shorthand(line string) string {
	line = strings.TrimSpace(line)
	switch {
	case strings.HasPrefix(line, `"`):
		return "say " + line[1:]
	case strings.HasPrefix(line, ":"):
		return "emote " + line[1:]
	}
	return line
}

// word is a word of the line with its byte offsets, so that the strings in
// args can be cut from the line as typed.
type word struct {
	text       string
	start, end int
}

// splitWords splits s at runs of white space.
func splitWords(s string) []word {
	var out []word
	start := -1
	for i, r := range s {
		space := r == ' ' || r == '\t'
		switch {
		case !space && start < 0:
			start = i
		case space && start >= 0:
			out = append(out, word{s[start:i], start, i})
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, word{s[start:], start, len(s)})
	}
	return out
}

// textOf returns the words ws as typed, from the first's start to the
// last's end, or "" for none.
func textOf(line string, ws []word) string {
	if len(ws) == 0 {
		return ""
	}
	return line[ws[0].start:ws[len(ws)-1].end]
}

// match is how a phrase matched in step 4.
type match struct {
	phrase     string
	obj        world.ObjID
	candidates []world.ObjID // set when ambiguous
	far        bool          // an object number or $name out of reach
}

func (m match) ambiguous() bool { return len(m.candidates) > 1 }

// parse runs steps 2 to 6 on a line that has had its shorthand applied.
// chosen holds answers to disambiguation prompts.
func parse(w *world.World, player world.ObjID, line string, chosen map[Slot]world.ObjID) Result {
	me, ok := w.Object(player)
	if !ok {
		return Result{Reply: DontUnderstand}
	}
	words := splitWords(line)
	if len(words) == 0 {
		return Result{}
	}
	here := me.Location

	// Step 2: the verb, the longest run of words that names a method on
	// the player, the room or an object in reach.
	names := commandNames(w, player)
	k := 0
	for n := len(words); n >= 1; n-- {
		if names.has(words[:n]) {
			k = n
			break
		}
	}
	if k == 0 {
		return exitCommand(w, player, line, words, chosen)
	}
	verbWords, rest := words[:k], words[k:]
	verb := joinLower(verbWords)

	// Step 3: the preposition, the first word where one begins.
	pi, pn, group := len(rest), 0, ""
	for i := range rest {
		if n, g := prepAt(textsOf(rest), i); n > 0 {
			pi, pn, group = i, n, g
			break
		}
	}
	dobjstr := textOf(line, rest[:pi])
	prepstr := textOf(line, rest[pi:pi+pn])
	iobjstr := ""
	if pi+pn < len(rest) {
		iobjstr = textOf(line, rest[pi+pn:])
	}
	args := map[string]string{
		"verb": textOf(line, verbWords), "argstr": textOf(line, rest),
		"dobjstr": dobjstr, "prepstr": prepstr, "iobjstr": iobjstr,
	}
	var prep *string
	if group != "" {
		g := group
		prep = &g
		args[group] = iobjstr
	}

	// Step 4: the objects.
	dm := matchPhrase(w, player, dobjstr, chosen[SlotDobj])
	im := matchPhrase(w, player, iobjstr, chosen[SlotIobj])

	// Step 5: the search. The player and the room come first. An
	// ambiguous phrase names no single object there, so a method on either
	// that accepts any phrase in its place (say, emote) runs with #-1 in
	// it; otherwise an ambiguous phrase gets the prompt before the objects
	// are searched, since it is not known which one to search.
	ctx := fitCtx{verb: verb, prep: group, dobj: dm, iobj: im}
	targets := []world.ObjID{player}
	if here != world.Nothing && w.IsLive(here) {
		targets = append(targets, here)
	}
	found := search(w, targets, ctx)
	if found == nil {
		for _, sm := range []struct {
			slot Slot
			m    match
		}{{SlotDobj, dm}, {SlotIobj, im}} {
			if sm.m.ambiguous() {
				p := &Pending{Line: line, Slot: sm.slot, Phrase: stripArticle(sm.m.phrase),
					Candidates: sm.m.candidates, Chosen: chosen}
				return Result{Ask: p, Prompt: prompt(w, p.Phrase, p.Candidates)}
			}
		}
		var more []world.ObjID
		for _, m := range []match{dm, im} {
			if m.obj != world.Nothing && !m.far {
				more = append(more, m.obj)
			}
		}
		found = search(w, more, ctx)
	}
	if found == nil {
		// Step 6: the misses.
		for _, m := range []match{dm, im} {
			if m.phrase != "" && m.obj == world.Nothing && !m.ambiguous() && !wordInReach(w, player, m.phrase) {
				// The phrase as typed, less a leading article: "take the
				// sword" reads "I see no sword here."
				return Result{Reply: fmt.Sprintf("I see no %s here.", stripArticle(m.phrase))}
			}
		}
		return Result{Reply: DontUnderstand}
	}

	// A phrase that matched an object out of reach by number or $name
	// matches nothing unless the method acts as the typing player (§9.1,
	// step 4).
	dobj, iobj := dm.obj, im.obj
	if (dm.far || im.far) && !runsAsPlayer(found.method) {
		if dm.far {
			dobj = world.Nothing
		}
		if im.far {
			iobj = world.Nothing
		}
	}
	if dm.ambiguous() {
		dobj = world.Nothing
	}
	if im.ambiguous() {
		iobj = world.Nothing
	}
	return Result{Cmd: &Command{
		This: found.this, Definer: found.definer, Method: found.method.Name,
		Dobj: dobj, Iobj: iobj, Prep: prep, Args: args,
	}}
}

// exitCommand is the end of step 2: a line that names an exit in the
// player's location runs that exit's go method, as if go and the line had
// been typed (decided Dec 21, 2026).
func exitCommand(w *world.World, player world.ObjID, line string, words []word, chosen map[Slot]world.ObjID) Result {
	text := textOf(line, words)
	want := joinLower(words)
	var exits []world.ObjID
	if id, ok := chosen[SlotExit]; ok && isExitHere(w, player, id) {
		exits = []world.ObjID{id}
	} else {
		me, _ := w.Object(player)
		if loc, ok := w.Object(me.Location); ok {
			for _, id := range loc.Contents {
				o, _ := w.Object(id)
				if o == nil || !o.Flags.Has(world.FlagExit) || !hasGo(w, id) {
					continue
				}
				for _, n := range append([]string{o.Name}, o.Aliases...) {
					if strings.Join(strings.Fields(strings.ToLower(n)), " ") == want {
						exits = append(exits, id)
						break
					}
				}
			}
		}
	}
	switch len(exits) {
	case 0:
		return Result{Reply: DontUnderstand}
	case 1:
	default:
		p := &Pending{Line: line, Slot: SlotExit, Phrase: text, Candidates: exits, Chosen: chosen}
		return Result{Ask: p, Prompt: prompt(w, text, exits)}
	}
	_, def, _ := w.LookupMethod(exits[0], "go")
	return Result{Cmd: &Command{
		This: exits[0], Definer: def, Method: "go", Dobj: exits[0], Iobj: world.Nothing,
		Args: map[string]string{"verb": "go", "argstr": text, "dobjstr": text, "prepstr": "", "iobjstr": ""},
	}}
}

// isExitHere reports whether id is an exit with a go method directly inside
// the player's location.
func isExitHere(w *world.World, player, id world.ObjID) bool {
	me, ok1 := w.Object(player)
	o, ok2 := w.Object(id)
	return ok1 && ok2 && o.Location == me.Location && me.Location != world.Nothing &&
		o.Flags.Has(world.FlagExit) && hasGo(w, id)
}

// hasGo reports whether an exit has a go method, defined or inherited.
func hasGo(w *world.World, id world.ObjID) bool {
	_, _, err := w.LookupMethod(id, "go")
	return err == nil
}

// matchPhrase is step 4 for one phrase. A phrase answered by an earlier
// prompt keeps that answer while the object is still in reach.
func matchPhrase(w *world.World, player world.ObjID, phrase string, chosen world.ObjID) match {
	m := match{phrase: phrase, obj: world.Nothing}
	if phrase == "" {
		return m
	}
	if chosen != 0 && reachSet(w, player)[chosen] {
		m.obj = chosen
		return m
	}
	sys := func(name string) (world.ObjID, bool) { return systemName(w, name) }
	r := mech.MatchObject(w, player, phrase, mech.MatchOptions{System: sys})
	if r.Ambiguous() {
		m.candidates = r.Candidates
		return m
	}
	if r.Obj != world.Nothing {
		m.obj = r.Obj
		return m
	}
	if strings.HasPrefix(phrase, "#") || strings.HasPrefix(phrase, "$") {
		if r := mech.MatchObject(w, player, phrase, mech.MatchOptions{Anywhere: true, System: sys}); r.Obj != world.Nothing {
			m.obj, m.far = r.Obj, true
		}
	}
	return m
}

// systemName resolves $name through #0 (§12.1, "The system object").
func systemName(w *world.World, name string) (world.ObjID, bool) {
	p, _, err := w.LookupProp(world.SystemObject, name)
	if err != nil {
		return world.Nothing, false
	}
	s := strings.Trim(string(p.Value), `"`)
	id, err := world.ParseObjID(s)
	if err != nil || !w.IsLive(id) {
		return world.Nothing, false
	}
	return id, true
}

// fitCtx is what a signature is fitted against.
type fitCtx struct {
	verb       string // lower case, single spaces
	prep       string // the group name, or ""
	dobj, iobj match
}

// found is the method step 5 chose.
type found struct {
	this, definer world.ObjID
	method        world.Method
}

// search looks for a method on each target in turn, each with its parent
// chain, whose name or alias is the verb and whose signature fits (§9.1,
// step 5). Hooks are never candidates, and the x bit is not consulted.
func search(w *world.World, targets []world.ObjID, c fitCtx) *found {
	for _, t := range targets {
		chain := []world.ObjID{t}
		if anc, err := w.Ancestors(t); err == nil {
			chain = append(chain, anc...)
		}
		for _, d := range chain {
			o, ok := w.Object(d)
			if !ok {
				continue
			}
			keys := make([]string, 0, len(o.Methods))
			for k := range o.Methods {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				m := o.Methods[k]
				if IsHook(m.Signature) || !methodAnswers(&m, c.verb) {
					continue
				}
				sig, err := ParseSignature(m.Signature)
				if err != nil || !fits(sig, t, c) {
					continue
				}
				return &found{this: t, definer: d, method: m}
			}
		}
	}
	return nil
}

// fits reports whether a signature accepts the command, for a method found
// through this (§4.3, "Names and signatures"; §9.1, step 5).
func fits(sig Signature, this world.ObjID, c fitCtx) bool {
	objFits := func(spec string, m match) bool {
		switch spec {
		case SpecNone:
			return m.phrase == ""
		case SpecAny:
			return true
		default: // this
			return m.phrase != "" && !m.ambiguous() && !m.far && m.obj == this
		}
	}
	switch sig.Prep {
	case SpecNone:
		if c.prep != "" {
			return false
		}
	case SpecAny:
	default:
		if c.prep != sig.Prep {
			return false
		}
	}
	return objFits(sig.Dobj, c.dobj) && objFits(sig.Iobj, c.iobj)
}

// runsAsPlayer reports whether a method's contract sets RunsAs: player.
func runsAsPlayer(m world.Method) bool {
	c, err := contract.ParseContract(m.Contract)
	return err == nil && c.RunsAs == contract.RunsAsPlayer
}

// nameSet is the method names and aliases a line's verb may be, gathered
// for step 2.
type nameSet struct {
	exact  map[string]bool // lower case, single spaces, no abbreviation mark
	abbrev []abbrev        // one-word names with an abbreviation mark
}

// abbrev is a name with an abbreviation mark: a typed word matches it when
// it is a prefix of full at least min runes long ("l*ook" answers to l,
// lo, loo and look).
type abbrev struct {
	full string
	min  int
}

// has reports whether the words name something in the set.
func (s *nameSet) has(ws []word) bool {
	p := joinLower(ws)
	if s.exact[p] {
		return true
	}
	if len(ws) != 1 {
		return false
	}
	for _, a := range s.abbrev {
		if abbrevMatches(a, p) {
			return true
		}
	}
	return false
}

func abbrevMatches(a abbrev, typed string) bool {
	return utf8.RuneCountInString(typed) >= a.min && strings.HasPrefix(a.full, typed)
}

// patternOf turns a stored name or alias into what a typed verb is
// compared with.
func patternOf(n string) (exact string, ab *abbrev) {
	n = strings.ToLower(n)
	if i := strings.Index(n, "*"); i >= 0 {
		full := n[:i] + n[i+1:]
		return "", &abbrev{full: full, min: utf8.RuneCountInString(n[:i])}
	}
	return strings.Join(strings.Fields(n), " "), nil
}

// methodAnswers reports whether the verb (lower case, single spaces) is the
// method's name or one of its aliases, honoring abbreviation marks.
func methodAnswers(m *world.Method, verb string) bool {
	for _, n := range append([]string{m.Name}, m.Aliases...) {
		ex, ab := patternOf(n)
		if ab != nil {
			if !strings.Contains(verb, " ") && abbrevMatches(*ab, verb) {
				return true
			}
		} else if ex == verb {
			return true
		}
	}
	return false
}

// commandNames gathers the names and aliases of every method that a typed
// line could reach: those on the player, the room and each object in
// reach, with their parent chains, hooks left out (§9.1, step 2).
func commandNames(w *world.World, player world.ObjID) *nameSet {
	s := &nameSet{exact: map[string]bool{}}
	seen := map[world.ObjID]bool{}
	add := func(id world.ObjID) {
		for id != world.Nothing && !seen[id] {
			seen[id] = true
			o, ok := w.Object(id)
			if !ok {
				return
			}
			for _, m := range o.Methods {
				if IsHook(m.Signature) {
					continue
				}
				for _, n := range append([]string{m.Name}, m.Aliases...) {
					if ex, ab := patternOf(n); ab != nil {
						s.abbrev = append(s.abbrev, *ab)
					} else {
						s.exact[ex] = true
					}
				}
			}
			id = o.Parent
		}
	}
	for id := range reachSet(w, player) {
		add(id)
	}
	return s
}

// InReach reports whether id is in the player's reach as the parser
// defines it (reachSet): the player, the player's location, the player's
// inventory, or the location's contents. The orchestrator uses it to check
// again, when an NL execution commits, that what the match found in reach
// is still there (§9.1, "When names are matched").
func InReach(w *world.World, player, id world.ObjID) bool {
	return reachSet(w, player)[id]
}

// reachSet is the player, the player's location, the player's inventory
// and the location's contents.
func reachSet(w *world.World, player world.ObjID) map[world.ObjID]bool {
	set := map[world.ObjID]bool{}
	me, ok := w.Object(player)
	if !ok {
		return set
	}
	set[player] = true
	for _, id := range me.Contents {
		set[id] = true
	}
	if loc, ok := w.Object(me.Location); ok {
		set[loc.ID] = true
		for _, id := range loc.Contents {
			set[id] = true
		}
	}
	return set
}

// articles are the leading words dropped from a phrase (§9.1, step 4).
var articles = []string{"the", "a", "an", "some"}

// stripArticle drops one leading article, if the phrase has more words.
func stripArticle(p string) string {
	ws := strings.Fields(p)
	if len(ws) > 1 && slices.Contains(articles, strings.ToLower(ws[0])) {
		return strings.Join(ws[1:], " ")
	}
	return strings.Join(ws, " ")
}

// wordInReach reports whether some word of the phrase, other than an
// article, is a word of the name or an alias of anything in reach (§9.1,
// step 6). If so, the phrase may describe something present, and the miss
// is left to stage 2.
func wordInReach(w *world.World, player world.ObjID, phrase string) bool {
	vocab := map[string]bool{}
	for id := range reachSet(w, player) {
		o, ok := w.Object(id)
		if !ok {
			continue
		}
		for _, n := range append([]string{o.Name}, o.Aliases...) {
			for _, x := range strings.Fields(strings.ToLower(n)) {
				vocab[x] = true
			}
		}
	}
	for _, x := range strings.Fields(strings.ToLower(phrase)) {
		if !slices.Contains(articles, x) && vocab[x] {
			return true
		}
	}
	return false
}

// pick matches an answer to a prompt against the candidates: an object
// number, or a name or alias, exactly or by a prefix, with and without a
// leading article.
func pick(w *world.World, candidates []world.ObjID, answer string) []world.ObjID {
	a := strings.Join(strings.Fields(strings.ToLower(answer)), " ")
	if a == "" {
		return nil
	}
	if id, err := world.ParseObjID(a); err == nil {
		if slices.Contains(candidates, id) {
			return []world.ObjID{id}
		}
		return nil
	}
	try := func(a string) []world.ObjID {
		var exact, prefix []world.ObjID
		for _, id := range candidates {
			o, ok := w.Object(id)
			if !ok {
				continue
			}
			e, p := false, false
			for _, n := range append([]string{o.Name}, o.Aliases...) {
				n = strings.Join(strings.Fields(strings.ToLower(n)), " ")
				switch {
				case n == a:
					e = true
				case strings.HasPrefix(n, a):
					p = true
				}
			}
			if e {
				exact = append(exact, id)
			} else if p {
				prefix = append(prefix, id)
			}
		}
		if len(exact) > 0 {
			return exact
		}
		return prefix
	}
	if got := try(a); len(got) > 0 {
		return got
	}
	if s := stripArticle(a); s != a {
		return try(s)
	}
	return nil
}

// prompt is LambdaMOO's disambiguation question, "Which chest do you mean,
// the oak chest or the pine chest?". Two candidates whose names read the
// same are told apart by their numbers.
func prompt(w *world.World, phrase string, candidates []world.ObjID) string {
	names := make([]string, len(candidates))
	count := map[string]int{}
	for i, id := range candidates {
		// The renderer capitalizes the start of a message, so the name is
		// rendered after a word and the word is dropped: "of the oak
		// chest" becomes "the oak chest", and "Michelle" stays capital.
		names[i] = strings.TrimPrefix(mech.RenderNotice(w, "of {the(this)}", id, world.Nothing), "Of ")
		count[names[i]]++
	}
	for i, id := range candidates {
		if count[names[i]] > 1 {
			names[i] += " (" + id.String() + ")"
		}
	}
	var list string
	switch len(names) {
	case 2:
		list = names[0] + " or " + names[1]
	default:
		list = strings.Join(names[:len(names)-1], ", ") + ", or " + names[len(names)-1]
	}
	return fmt.Sprintf("Which %s do you mean, %s?", phrase, list)
}

// joinLower joins words in lower case with single spaces.
func joinLower(ws []word) string {
	return strings.ToLower(strings.Join(textsOf(ws), " "))
}

// textsOf returns the words' texts.
func textsOf(ws []word) []string {
	out := make([]string, len(ws))
	for i, x := range ws {
		out[i] = x.text
	}
	return out
}
