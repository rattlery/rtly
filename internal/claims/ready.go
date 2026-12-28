package claims

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/pack"
)

const issuesURL = "https://github.com/rattlery/rtly/issues"

// Readiness is what stands between a Bazel project and a publish, found without building it.
type Readiness struct {
	Blockers []error
	Warnings []string
	Weak     []string
}

const statusProved = "proved"

func Check(dir string) Readiness { return CheckListed(pack.NewListing(dir)) }

// CheckListed is Check for a walk that nothing has written to the folder since.
func CheckListed(listed *pack.Listing) Readiness {
	var out Readiness

	abs, err := filepath.Abs(listed.Dir)
	if err != nil || isToolchain(abs) {
		return out
	}

	listing := listed.In(abs)

	// Not IsBazel: it is false when no library of a workspace can be planned.
	found, err := layoutOf(listing)
	if err != nil || len(found.claimed) == 0 {
		if warning := unclaimedIn(listing); warning != "" {
			out.Warnings = append(out.Warnings, warning)
		}

		if !strings.Contains(strings.Join(out.Warnings, ""), separatePackage) {
			out.Warnings = append(out.Warnings, nestedNotes(listing, found.nested)...)
		}

		return out
	}

	out.compilerBlocker(abs, found.claimed)
	out.libraries(listing)
	out.Warnings = append(out.Warnings, dashWarnings(abs)...)
	out.Warnings = append(out.Warnings, nestedNotes(listing, found.nested)...)

	return out
}

func (r *Readiness) compilerBlocker(abs string, folders []string) {
	start := abs
	if len(folders) == 1 {
		start = filepath.Join(abs, filepath.FromSlash(folders[0]))
	}

	root, err := workspace(start)
	if err == nil {
		if warning := outsideRepo(start, root); warning != "" {
			r.Warnings = append(r.Warnings, warning)
		}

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

func (r *Readiness) libraries(listing *pack.Listing) {
	abs := listing.Dir
	bundle, err := shipped(listing)
	warnings := leftOut(bundle.Warnings)

	if err != nil {
		if len(warnings) > 0 {
			// The warnings say it in full, so the error's own short list of them goes.
			err = shortened{err}
		}

		r.Blockers = append(r.Blockers, plain(err))
	} else {
		if warning := DuplicateWarning(bundle.Properties); warning != "" {
			r.Warnings = append(r.Warnings, warning)
		}

		r.Weak = Weak(abs, bundle.Properties)
	}

	r.Warnings = append(r.Warnings, warnings...)
}

type shortened struct{ error }

func (s shortened) Error() string {
	text, _, _ := strings.Cut(s.error.Error(), ". Left out: ")

	return text
}

func (s shortened) Unwrap() error { return s.error }

// Count is the number of claims a Bazel project plans, or 0 where only the build can tell.
func Count(dir string) int {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return 0
	}

	props, _, err := planned(pack.NewListing(abs))
	if err != nil {
		return 0
	}

	return len(props)
}

// SourceClaims is the claims as the source states them, or nil where only the build can tell.
func SourceClaims(dir string) []byte {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}

	listing := pack.NewListing(abs)
	if !namesLibrary(listing) {
		return nil
	}

	props, unproved, err := planned(listing)
	if err != nil {
		return nil
	}

	raw, err := json.Marshal(map[string]any{"properties": props, "unproved_modules": unproved})
	if err != nil {
		return nil
	}

	return raw
}

// NoneToCome tells that a publish of dir claims nothing, whatever the build says.
func NoneToCome(dir string) bool {
	abs, err := filepath.Abs(dir)
	if err != nil || isToolchain(abs) {
		return false
	}

	listing := pack.NewListing(abs)
	if !namesLibrary(listing) {
		return true
	}

	bundle, err := shipped(listing)

	return err == nil && len(bundle.Libraries) == 0
}

func planned(listing *pack.Listing) ([]core.Property, []string, error) {
	bundle, err := shipped(listing)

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
		text += cannotCheck
	}

	return refusal{cause: err, text: text}
}

func decoded(raw []byte) (core.Claims, error) {
	var got core.Claims

	err := json.Unmarshal(raw, &got)
	if err != nil {
		return got, fmt.Errorf("read claims: %w", err)
	}

	return got, nil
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

// Total counts the claims and the proved ones, or is empty when raw cannot be read.
func Total(raw []byte) string {
	var got core.Claims

	err := json.Unmarshal(raw, &got)
	if err != nil {
		return ""
	}

	proved := 0

	for _, prop := range got.Properties {
		if prop.Status == statusProved {
			proved++
		}
	}

	return fmt.Sprintf("Claims: %d, proved: %d", len(got.Properties), proved)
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
