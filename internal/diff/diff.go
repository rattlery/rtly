// Package diff compares the claims of two versions of a package.
package diff

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/rattlery/core/claims"
)

const (
	StatusProved    = "proved"
	StatusAssumed   = "assumed"
	StatusFailed    = "failed"
	statusMissing   = "missing"
	statusUnchecked = "unchecked"
	rankProved      = 2
	memorySafe      = "memory safe, no undefined behaviour"
	unsure          = "changed, check it is not weaker"
	noSource        = "no readable source, so a move shows as a change"
	// NowForeign ends the line on a scope that only gained core's note on foreign code.
	NowForeign  = ": now says it " + claims.ForeignScope
	fieldScope  = "scope"
	fieldCovers = "covers"
)

// Unlisted tells that no proof run has listed any of the claims yet.
func Unlisted(statuses []string) bool {
	listed := func(status string) bool { return status != statusUnchecked }

	return len(statuses) > 0 && !slices.ContainsFunc(statuses, listed)
}

func Unchecked(count int) string {
	noun := "properties"
	if count == 1 {
		noun = "property"
	}

	return fmt.Sprintf("%d %s, not checked yet", count, noun)
}

type Property struct {
	Name      string `json:"name"`
	Status    string `json:"status"`
	Says      string `json:"says"`
	Scope     string `json:"scope"`
	Covers    string `json:"covers"`
	Statement string `json:"statement"`
}

//nolint:tagliatelle // the hub's claims contract is snake_case
type Claims struct {
	Properties      []Property `json:"properties"`
	UnprovedModules []string   `json:"unproved_modules"`
	// Functions has what core reads as declared in the version's source.
	//exhaustruct:optional
	Functions []string `json:"-"`
	Axioms    int      `json:"axioms"`
	Holes     int      `json:"holes"`
}

// Move is a function whose path changed only by modules added or taken away.
type Move struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type Change struct {
	Moved *Move
	Name  string
	Text  string
	// Covers is the function a property is about, empty when it names none.
	Covers string
	Weaker bool
}

func rank(status string) int {
	switch status {
	case StatusProved:
		return rankProved
	case StatusAssumed:
		return 1
	case statusMissing:
		return -1
	default:
		return 0
	}
}

func byName(props []Property) map[string]*Property {
	out := make(map[string]*Property, len(props))
	for idx := range props {
		if _, seen := out[props[idx].Name]; !seen {
			out[props[idx].Name] = &props[idx]
		}
	}

	return out
}

func Compare(before, after *Claims) []Change {
	out := compareProperties(before.Properties, after)

	out = append(out, counts("holes", before.Holes, after.Holes)...)
	out = append(out, counts("axioms", before.Axioms, after.Axioms)...)

	unproved := make(map[string]bool, len(before.UnprovedModules))
	for _, module := range before.UnprovedModules {
		unproved[module] = true
	}

	for _, module := range after.UnprovedModules {
		if !unproved[module] {
			part := "module " + module
			if library, whole := strings.CutSuffix(module, "::*"); whole {
				part = "library " + library
			}

			out = append(out, Change{
				Name:   part,
				Text:   part + " is no longer proved",
				Weaker: true,
				Moved:  nil,
				Covers: "",
			})
		}
	}

	return out
}

// MayMove says that reading the functions of after could tell that a path only moved.
func MayMove(before, after *Claims) bool {
	// No path is empty, so this list declares none of them.
	found := claims.Moved(paths(before.Properties), paths(after.Properties), []string{""})

	return len(found) > 0
}

func compareProperties(before []Property, version *Claims) []Change {
	after := version.Properties
	moved := claims.Moved(paths(before), paths(after), version.Functions)
	out := moves(moved)

	if version.Functions == nil && MayMove(
		&Claims{Properties: before}, //nolint:exhaustruct_v5 // only the paths count
		version) {
		out = append(out, Change{Name: "", Text: noSource, Weaker: false, Moved: nil, Covers: ""})
	}

	olds, news := byName(before), byName(after)

	known := make(map[string]bool, len(olds))
	for name := range olds {
		known[name] = true
	}

	for idx := range before {
		old := &before[idx]
		if olds[old.Name] != old {
			continue
		}

		now := news[old.Name]
		if now == nil {
			now = renamed(old, moved, after)
			known[now.Name] = true
		}

		for _, change := range propertyChanges(old, now, moved) {
			change.Covers = cmp.Or(now.Covers, moved[old.Covers], old.Covers)
			out = append(out, change)
		}
	}

	out = append(out, unclaimed(before, after, moved)...)

	for _, now := range after {
		if !known[now.Name] {
			out = append(out, Change{
				Name:   now.Name,
				Text:   fmt.Sprintf("new property %s: %s", now.Name, now.Status),
				Weaker: false,
				Moved:  nil,
				Covers: "",
			})
		}
	}

	return out
}

// The libraries of before that no claim of after covers, which the hub words the same way.
func unclaimed(before, after []Property, moved map[string]string) []Change {
	seen := map[string]bool{"": true}
	for idx := range after {
		seen[libraryOf(after[idx].Covers)] = true
	}

	var out []Change

	for idx := range before {
		library := libraryOf(cmp.Or(moved[before[idx].Covers], before[idx].Covers))
		if seen[library] {
			continue
		}

		seen[library] = true
		out = append(out, Change{
			Name:   library,
			Text:   "library " + library + " has no proved claims in this version",
			Weaker: false,
			Moved:  nil,
			Covers: "",
		})
	}

	return out
}

func libraryOf(covers string) string {
	library, _, _ := strings.Cut(covers, "::")

	return library
}

func paths(props []Property) []string {
	out := make([]string, len(props))
	for idx := range props {
		out[idx] = props[idx].Covers
	}

	return out
}

func moves(moved map[string]string) []Change {
	out := make([]Change, 0, len(moved))

	for _, from := range slices.Sorted(maps.Keys(moved)) {
		out = append(out, Change{
			Name:   from,
			Text:   fmt.Sprintf("%s: moved to %s", from, moved[from]),
			Weaker: false,
			Moved:  &Move{From: from, To: moved[from]},
			Covers: "",
		})
	}

	return out
}

func renamed(old *Property, moved map[string]string, props []Property) *Property {
	best := &Property{
		Name:      old.Name,
		Status:    statusMissing,
		Says:      "",
		Scope:     "",
		Covers:    "",
		Statement: "",
	}

	if old.Covers == "" {
		return best
	}

	covers := cmp.Or(moved[old.Covers], old.Covers)

	if old.Statement == "" {
		return reprefixed(old, covers, props, best)
	}

	for idx := range props {
		now := &props[idx]
		if now.Covers == covers && now.Statement == old.Statement &&
			rank(now.Status) > rank(best.Status) {
			best = now
		}
	}

	return best
}

func reprefixed(old *Property, covers string, props []Property, best *Property) *Property {
	for idx := range props {
		now := &props[idx]
		if now.Covers == covers && prefixed(old.Name, now.Name, old.Covers, covers) &&
			rank(now.Status) > rank(best.Status) {
			best = now
		}
	}

	return best
}

// A library's claim gains or loses its module prefix as the package gains or loses a library.
func prefixed(old, now, was, covers string) bool {
	return now == covers+"::"+old || old == was+"::"+now
}

// A claim about a whole library names it, or a reader cannot tell which lost it.
func ofLibrary(prop *Property) string {
	if prop.Name == memorySafe && prop.Covers != "" {
		return prop.Covers + "::" + prop.Name
	}

	return prop.Name
}

func propertyChanges(old, now *Property, moved map[string]string) []Change {
	var out []Change

	if now.Name != old.Name {
		out = append(out, Change{
			Name:   old.Name,
			Text:   fmt.Sprintf("%s: renamed to %s", old.Name, now.Name),
			Weaker: false,
			Moved:  nil,
			Covers: "",
		})
	}

	delta := rank(now.Status) - rank(old.Status)
	if delta != 0 {
		name := old.Name
		if now.Status == statusMissing {
			name = ofLibrary(old)
		}

		out = append(out, Change{
			Name:   name,
			Text:   fmt.Sprintf("%s: %s before, now %s", name, old.Status, now.Status),
			Weaker: delta < 0,
			Moved:  nil,
			Covers: "",
		})
	}

	if now.Status == statusMissing {
		return out
	}

	for _, field := range []struct{ name, before, after string }{
		{"says", old.Says, now.Says},
		{"statement", old.Statement, now.Statement},
		{fieldScope, old.Scope, now.Scope},
		{fieldCovers, cmp.Or(moved[old.Covers], old.Covers), now.Covers},
	} {
		if field.before != field.after {
			out = append(out, fieldChange(old.Name, field.name, field.before, field.after))
		}
	}

	return out
}

func fieldChange(property, field, before, after string) Change {
	// Older versions could not say this, so it is news and nothing weaker.
	if field == fieldScope && claims.WithoutForeign(after) == before {
		return Change{
			Name:   property,
			Text:   property + NowForeign,
			Weaker: false,
			Moved:  nil,
			Covers: "",
		}
	}

	// A scope or coverage note that was not there before takes nothing away.
	if before == "" && (field == fieldScope || field == fieldCovers) {
		return Change{
			Name:   property,
			Text:   fmt.Sprintf("%s: %s added: %s", property, field, after),
			Weaker: false,
			Moved:  nil,
			Covers: "",
		}
	}

	return Change{
		Name: property,
		Text: fmt.Sprintf(
			"%s: %s %s\n      before: %s\n      now:    %s",
			property, field, unsure, shown(before), shown(after),
		),
		Weaker: true,
		Moved:  nil,
		Covers: "",
	}
}

func shown(text string) string {
	if text == "" {
		return "(none)"
	}

	return text
}

func counts(name string, before, after int) []Change {
	if before == after {
		return nil
	}

	return []Change{{
		Name:   name,
		Text:   fmt.Sprintf("%s: %d before, now %d", name, before, after),
		Weaker: after > before,
		Moved:  nil,
		Covers: "",
	}}
}

// Complete says whether the comparison could read all it needed.
func Complete(changes []Change) bool {
	return !slices.ContainsFunc(
		changes,
		func(change Change) bool { return change.Text == noSource },
	)
}

func Weaker(changes []Change) int {
	total := 0

	for _, change := range changes {
		if change.Weaker {
			total++
		}
	}

	return total
}

func Verb(changes []Change, plural bool) string {
	switch {
	case slices.ContainsFunc(changes, func(change Change) bool {
		return strings.Contains(change.Text, unsure)
	}):
		return "may weaken"
	case plural:
		return "weaken"
	default:
		return "weakens"
	}
}

func Count(n int) string {
	if n == 1 {
		return "1 change"
	}

	return fmt.Sprintf("%d changes", n)
}

func Format(name, before, after string, changes []Change) string {
	return Report(
		fmt.Sprintf("%s %s to %s (claimed by the publisher)", name, before, after),
		changes,
	)
}

func Report(title string, changes []Change) string {
	lines := []string{title}

	if len(changes) == 0 {
		return strings.Join(append(lines, "No contract or claim changes."), "\n") + "\n"
	}

	for _, change := range changes {
		marker := "  "
		if change.Weaker {
			marker = "! "
		}

		lines = append(lines, marker+change.Text)
	}

	weaker := Weaker(changes)
	if weaker == 0 {
		lines = append(lines, "Nothing is weaker.")
	} else {
		lines = append(lines, fmt.Sprintf(
			"%s (!) %s the contract. Read them before you rely on this version.",
			Count(weaker), Verb(changes, weaker != 1),
		))
	}

	return strings.Join(lines, "\n") + "\n"
}
