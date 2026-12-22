package claims

import (
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
)

const (
	groupsShown = 8
	namesShown  = 3
)

var (
	oneLibrary = regexp.MustCompile(`rattle_library "([^"]*)" is not claimed(?::|, as it) (.*)$`)
	copyKept   = regexp.MustCompile(`rattle_library "([^"]*)" is not claimed, the one in `)
	wholeFile  = regexp.MustCompile(
		`^"([^"]*)" line \d+: (.*), so no library of this file is claimed$`,
	)
)

// NotClaimed says which libraries of the project are not claimed, and why.
func NotClaimed(dir string) []string {
	abs, err := filepath.Abs(dir)
	if err != nil || isToolchain(abs) || !HasSource(abs) {
		return nil
	}

	plan, _, err := lone(abs)
	if err != nil || plan != nil {
		return nil
	}

	// A refusal is reported by whoever reads the claims.
	bundle, err := shipped(abs)
	if err != nil {
		return nil
	}

	return grouped(warningsOf(&bundle))
}

// Read by name, since not every release of core has the field.
func warningsOf(bundle *core.Bundle) []string {
	field := reflect.ValueOf(bundle).Elem().FieldByName("Warnings")
	if !field.IsValid() {
		return nil
	}

	out, ok := reflect.TypeAssert[[]string](field)
	if !ok {
		return nil
	}

	return out
}

// grouped puts the libraries that share a reason on one line, in one short warning.
func grouped(warnings []string) []string {
	var reasons, plain []string

	named := map[string][]string{}

	for _, warning := range warnings {
		got, ok := split(warning)
		if !ok {
			plain = append(plain, warning)

			continue
		}

		if _, known := named[got.reason]; !known {
			reasons = append(reasons, got.reason)
		}

		if !slices.Contains(named[got.reason], got.name) {
			named[got.reason] = append(named[got.reason], got.name)
		}
	}

	lines := make([]string, 0, len(reasons)+len(plain))
	for _, reason := range reasons {
		lines = append(lines, firstOf(named[reason])+": "+reason)
	}

	lines = append(lines, plain...)
	if len(lines) == 0 {
		return nil
	}

	if len(lines) > groupsShown {
		lines = append(
			lines[:groupsShown],
			fmt.Sprintf("and %d more reasons", len(lines)-groupsShown),
		)
	}

	return []string{"some libraries are not claimed, so nothing is proved for them:\n  - " +
		strings.Join(lines, "\n  - ")}
}

type skip struct{ name, reason string }

// split gives what a warning is about, and why.
func split(warning string) (skip, bool) {
	if match := copyKept.FindStringSubmatch(warning); match != nil {
		return skip{
			match[1],
			"another library of the same name, nearer the top folder, is claimed",
		}, true
	}

	match := oneLibrary.FindStringSubmatch(warning)
	if match == nil {
		match = wholeFile.FindStringSubmatch(warning)
	}

	if match == nil {
		return skip{name: "", reason: ""}, false
	}

	return skip{match[1], strings.TrimPrefix(match[2], "the package could not be checked: ")}, true
}

func firstOf(names []string) string {
	if len(names) <= namesShown {
		return strings.Join(names, ", ")
	}

	return fmt.Sprintf(
		"%s and %d more",
		strings.Join(names[:namesShown], ", "),
		len(names)-namesShown,
	)
}
