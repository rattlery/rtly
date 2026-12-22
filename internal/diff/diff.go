// Package diff compares the claims of two versions of a package.
package diff

import (
	"fmt"
	"strings"
)

const (
	StatusProved  = "proved"
	StatusAssumed = "assumed"
	StatusFailed  = "failed"
	statusMissing = "missing"
	rankProved    = 2
)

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
	var out []Change

	olds, news := byName(before.Properties), byName(after.Properties)

	for idx := range before.Properties {
		old := &before.Properties[idx]
		if olds[old.Name] != old {
			continue
		}

		now := news[old.Name]
		if now == nil {
			now = &Property{
				Name:      old.Name,
				Status:    statusMissing,
				Says:      "",
				Scope:     "",
				Covers:    "",
				Statement: "",
			}
		}

		out = append(out, propertyChanges(old, now)...)
	}

	for _, now := range after.Properties {
		if olds[now.Name] == nil {
			out = append(out, Change{
				Text:   fmt.Sprintf("new property %s: %s", now.Name, now.Status),
				Weaker: false,
			})
		}
	}

	out = append(out, counts("holes", before.Holes, after.Holes)...)
	out = append(out, counts("axioms", before.Axioms, after.Axioms)...)

	unproved := make(map[string]bool, len(before.UnprovedModules))
	for _, module := range before.UnprovedModules {
		unproved[module] = true
	}

	for _, module := range after.UnprovedModules {
		if !unproved[module] {
			out = append(
				out,
				Change{Text: "module " + module + " is no longer proved", Weaker: true},
			)
		}
	}

	return out
}

func propertyChanges(old, now *Property) []Change {
	var out []Change

	delta := rank(now.Status) - rank(old.Status)
	if delta != 0 {
		out = append(out, Change{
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
		{"scope", old.Scope, now.Scope},
		{"covers", old.Covers, now.Covers},
	} {
		if field.before != field.after {
			out = append(out, Change{
				Text: fmt.Sprintf(
					"%s: %s changed, check it is not weaker\n      before: %s\n      now:    %s",
					old.Name, field.name, shown(field.before), shown(field.after),
				),
				Weaker: true,
			})
		}
	}

	return out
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

func Format(name, before, after string, changes []Change) string {
	lines := []string{
		fmt.Sprintf("%s %s to %s (claimed by the publisher, re-check queued)", name, before, after),
	}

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
			"%d changes (!) weaken the contract. Read them before you rely on this version.",
			weaker,
		))
	}

	return strings.Join(lines, "\n") + "\n"
}
