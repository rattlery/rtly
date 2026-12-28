// Package diff compares the claims of two versions of a package.
package diff

import (
	"fmt"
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
	unsure          = "changed, check it is not weaker"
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
	Axioms          int        `json:"axioms"`
	Holes           int        `json:"holes"`
}

type Change struct {
	Name   string
	Text   string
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
	out := compareProperties(before.Properties, after.Properties)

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
				Name: part, Text: part + " is no longer proved", Weaker: true,
			})
		}
	}

	return out
}

func compareProperties(before, after []Property) []Change {
	var out []Change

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
			now = renamed(old, after)
			known[now.Name] = true
		}

		out = append(out, propertyChanges(old, now)...)
	}

	for _, now := range after {
		if !known[now.Name] {
			out = append(out, Change{
				Name:   now.Name,
				Text:   fmt.Sprintf("new property %s: %s", now.Name, now.Status),
				Weaker: false,
			})
		}
	}

	return out
}

func renamed(old *Property, props []Property) *Property {
	best := &Property{
		Name:      old.Name,
		Status:    statusMissing,
		Says:      "",
		Scope:     "",
		Covers:    "",
		Statement: "",
	}

	if old.Covers == "" || old.Statement == "" {
		return best
	}

	for idx := range props {
		now := &props[idx]
		if now.Covers == old.Covers && now.Statement == old.Statement &&
			rank(now.Status) > rank(best.Status) {
			best = now
		}
	}

	return best
}

func propertyChanges(old, now *Property) []Change {
	var out []Change

	if now.Name != old.Name {
		out = append(out, Change{
			Name:   old.Name,
			Text:   fmt.Sprintf("%s: renamed to %s", old.Name, now.Name),
			Weaker: false,
		})
	}

	delta := rank(now.Status) - rank(old.Status)
	if delta != 0 {
		out = append(out, Change{
			Name:   old.Name,
			Text:   fmt.Sprintf("%s: %s before, now %s", old.Name, old.Status, now.Status),
			Weaker: delta < 0,
		})
	}

	if now.Status == statusMissing {
		return out
	}

	for _, field := range []struct{ name, before, after string }{
		{"says", old.Says, now.Says},
		{"statement", old.Statement, now.Statement},
		{fieldScope, old.Scope, now.Scope},
		{fieldCovers, old.Covers, now.Covers},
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
		return Change{Name: property, Text: property + NowForeign, Weaker: false}
	}

	// A scope or coverage note that was not there before takes nothing away.
	if before == "" && (field == fieldScope || field == fieldCovers) {
		return Change{
			Name:   property,
			Text:   fmt.Sprintf("%s: %s added: %s", property, field, after),
			Weaker: false,
		}
	}

	return Change{
		Name: property,
		Text: fmt.Sprintf(
			"%s: %s %s\n      before: %s\n      now:    %s",
			property, field, unsure, shown(before), shown(after),
		),
		Weaker: true,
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
	}}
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
