package claims

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
)

const (
	sharedRefusal = "hold a rattle_library named"
	issuesURL     = "https://github.com/rattlery/rtly/issues"
)

// Readiness is what stands between a Bazel project and a publish, found without building it.
type Readiness struct {
	Blockers []error
	Warnings []string
}

const statusProved = "proved"

func Check(dir string) Readiness {
	var out Readiness

	abs, err := filepath.Abs(dir)
	if err != nil || isToolchain(abs) {
		return out
	}

	// Not IsBazel: it is false when no library of a workspace can be planned.
	found, err := layoutOf(abs)
	if err != nil || len(found.claimed) == 0 {
		if warning := Unclaimed(abs); warning != "" {
			out.Warnings = append(out.Warnings, warning)
		}

		return out
	}

	out.compilerBlocker(abs, found.claimed)
	out.libraries(abs, found.claimed)

	return out
}

func (r *Readiness) compilerBlocker(abs string, folders []string) {
	start := abs
	if len(folders) == 1 {
		start = filepath.Join(abs, filepath.FromSlash(folders[0]))
	}

	root, err := core.Workspace(start)
	if err == nil {
		var with compiler

		with, err = compilerFor(root)
		if with.warning != "" {
			r.Warnings = append(r.Warnings, with.warning)
		}
	}

	if err != nil {
		r.Blockers = append(r.Blockers, plain(err))
	}
}

func (r *Readiness) libraries(abs string, folders []string) {
	props, _, whole := planned(abs)
	if whole == nil {
		if warning := DuplicateWarning(props); warning != "" {
			r.Warnings = append(r.Warnings, warning)
		}

		return
	}

	before := len(r.Blockers)

	for _, folder := range folders {
		_, err := core.Bazel(filepath.Join(abs, filepath.FromSlash(folder)))
		// ErrBad also covers a BUILD file that holds several libraries, which the whole plan takes.
		// A workspace may hold libraries with proved = False, which only the whole plan can judge.
		if err == nil || strings.Contains(err.Error(), "expected one rattle_library") ||
			len(folders) > 1 && errors.Is(err, core.ErrBuild) {
			continue
		}

		r.Blockers = append(r.Blockers, advice(folder, err))
	}

	if len(r.Blockers) == before || strings.Contains(whole.Error(), sharedRefusal) {
		r.Blockers = append(r.Blockers, plain(whole))
	}
}

// Count is the number of claims a Bazel project plans, or 0 where only the build can tell.
func Count(dir string) int {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return 0
	}

	props, _, err := planned(abs)
	if err != nil {
		return 0
	}

	return len(props)
}

func planned(abs string) ([]core.Property, []string, error) {
	plan, _, err := lone(abs)
	if err != nil {
		return nil, nil, err
	}

	if plan != nil {
		return plan.Properties, plan.Unproved, nil
	}

	bundle, err := shipped(abs)

	return bundle.Properties, bundle.Unproved, err
}

type refusal struct {
	cause error
	text  string
}

func (r refusal) Error() string { return r.text }

func (r refusal) Unwrap() error { return r.cause }

// plain drops core's opening words, which speak of an antt report and help nobody.
func plain(err error) error {
	text := err.Error()
	for _, lead := range []error{core.ErrBad, core.ErrRefused, core.ErrBuild} {
		text = strings.TrimPrefix(text, lead.Error()+": ")
	}

	return refusal{cause: err, text: text}
}

func advice(folder string, err error) error {
	file := "BUILD.bazel"
	if folder != "." {
		file = folder + "/" + file
	}

	text := file + ": " + plain(err).Error()
	if strings.Contains(text, " sets ") {
		text += ". The hub cannot check a library with that setting yet: remove it only if the " +
			"library still proves without it, or tell us at " + issuesURL
	}

	return refusal{cause: err, text: text}
}

// DuplicateWarning names the proofs that share a name, or is empty.
func DuplicateWarning(props []core.Property) string {
	where := map[string][]string{}

	for _, prop := range props {
		where[prop.Name] = append(where[prop.Name], prop.Covers)
	}

	var shared []string

	for _, prop := range props {
		places := where[prop.Name]
		if len(places) <= 1 {
			continue
		}

		delete(where, prop.Name)

		places = slices.DeleteFunc(places, func(place string) bool { return place == "" })

		text := fmt.Sprintf("%q", prop.Name)
		if len(places) > 0 {
			text += " (on " + strings.Join(places, " and ") + ")"
		}

		shared = append(shared, text)
	}

	if len(shared) == 0 {
		return ""
	}

	return "several proofs share a name: " + strings.Join(shared, ", ") +
		". Readers and reports cannot tell them apart, so unique names are recommended"
}

// ProvedParts says which parts of the claims are proved and which are not, or is empty when none
// is listed as unproved.
func ProvedParts(raw []byte) string {
	var got core.Claims

	err := json.Unmarshal(raw, &got)
	if err != nil {
		return ""
	}

	return describeParts(got.Properties, got.UnprovedModules)
}

func describeParts(props []core.Property, unproved []string) string {
	if len(unproved) == 0 {
		return ""
	}

	missing := make([]string, len(unproved))
	for idx, name := range unproved {
		missing[idx] = strings.TrimSuffix(name, wholeLibrary)
	}

	var proved []string

	for _, prop := range props {
		library, _, _ := strings.Cut(prop.Covers, "::")
		if prop.Status == statusProved && library != "" && !slices.Contains(proved, library) {
			proved = append(proved, library)
		}
	}

	text := "Not proved: " + strings.Join(missing, ", ") + "."
	if len(proved) > 0 {
		text = "Proved: " + strings.Join(proved, ", ") + ". " + text
	}

	if slices.ContainsFunc(
		props,
		func(prop core.Property) bool { return prop.Status == statusProved },
	) {
		text = "Partly proved. " + text
	}

	return text
}

// ClaimsWarning is DuplicateWarning for claims already made.
func ClaimsWarning(raw []byte) string {
	var got core.Claims

	err := json.Unmarshal(raw, &got)
	if err != nil {
		return ""
	}

	return DuplicateWarning(got.Properties)
}
