package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/core/recheck"
	localclaims "github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/say"
)

type libraryFailure struct {
	err     error
	library string
}

// buildErrors are the libraries that could not be built, beside the results of the others.
type buildErrors []libraryFailure

func (f buildErrors) Error() string {
	lines := make([]string, len(f))
	for idx, one := range f {
		lines[idx] = fmt.Sprintf("library %s: %v", one.library, one.err)
	}

	return strings.Join(lines, "\n")
}

func (f buildErrors) Unwrap() []error {
	out := make([]error, len(f))
	for idx, one := range f {
		out[idx] = one.err
	}

	return out
}

func (f buildErrors) has(library string) bool {
	return slices.ContainsFunc(f, func(one libraryFailure) bool { return one.library == library })
}

// sourceShape is what the source of a Bazel package declares, and what of it can be built.
type sourceShape struct {
	bundle   claims.Bundle
	declared []string
}

func readShape(dir string, opts claims.Options) sourceShape {
	var out sourceShape

	if !recheck.UsesBazel(dir) {
		return out
	}

	// The runner reports a package that cannot be read.
	out.bundle, _ = claims.Package(dir, opts) //nolint:errcheck // see above

	labels, _ := localclaims.Libraries(dir) //nolint:errcheck // only tells which were left out
	for _, label := range labels {
		out.declared = append(out.declared, label[strings.LastIndex(label, ":")+1:])
	}

	return out
}

func (s *sourceShape) planned(library string) bool {
	return slices.ContainsFunc(s.bundle.Libraries, func(plan claims.Plan) bool {
		return plan.Library == library
	})
}

func (s *sourceShape) leftOut(library string) bool {
	return !s.planned(library) && slices.Contains(s.declared, library)
}

func (s *sourceShape) incomplete() bool {
	return slices.ContainsFunc(s.declared, s.leftOut)
}

// named gives a result the longer name its claim has, when the reader left out the library that
// made the publisher's names differ.
func (s *sourceShape) named(claimed []claims.Property, statuses []recheck.Status) []recheck.Status {
	if !s.incomplete() {
		return statuses
	}

	out := slices.Clone(statuses)

	for idx := range out {
		var longer []string

		for _, prop := range claimed {
			if prop.Covers != "" && prop.Covers == out[idx].Covers &&
				strings.HasSuffix(prop.Name, "::"+out[idx].Name) {
				longer = append(longer, prop.Name)
			}
		}

		if len(longer) == 1 {
			out[idx].Name = longer[0]
		}
	}

	return out
}

type judged struct {
	skipped          map[string]bool
	blocked, refused bool
}

// judge sorts the claims that are not proved into refused ones and ones nothing here could check.
func (s *sourceShape) judge(
	claimed []claims.Property, props []recheck.Property, failed buildErrors, built bool,
) judged {
	out := judged{skipped: map[string]bool{}, blocked: false, refused: false}
	unsure := s.incomplete() || len(failed) > 0

	for idx := range claimed {
		library, _, _ := strings.Cut(claimed[idx].Covers, "::")
		// A claim that names no library may be about one that was not built.
		if library == "" && unsure {
			props[idx].Proved = false
		}

		if !props[idx].Proved {
			s.sort(&out, &claimed[idx], library, failed, built)
		}
	}

	return out
}

func (s *sourceShape) sort(
	out *judged, claim *claims.Property, library string, failed buildErrors, built bool,
) {
	proved := claim.Status == diff.StatusProved

	switch {
	case didNotBuild(failed, library):
		out.skipped[claim.Name] = true
		out.blocked = out.blocked || proved
	case s.unchecked(library, built):
		out.skipped[claim.Name] = true
	default:
		out.refused = out.refused || proved
	}
}

func didNotBuild(failed buildErrors, library string) bool {
	if library == "" {
		return len(failed) > 0
	}

	return failed.has(library)
}

func (s *sourceShape) unchecked(library string, built bool) bool {
	if library == "" {
		return s.incomplete() || built && len(s.bundle.Libraries) > 1
	}

	return s.leftOut(library)
}

// unsaid names what the source leaves unproved or assumes and the claims do not show.
func (s *sourceShape) unsaid(file *claims.Claims) []string {
	out := s.unsaidModules(file.UnprovedModules)

	for _, prop := range s.bundle.Properties {
		idx := slices.IndexFunc(file.Properties, func(said claims.Property) bool {
			return said.Covers == prop.Covers && sameName(said.Name, prop.Name)
		})

		switch {
		case idx < 0 && prop.Status != diff.StatusProved:
			out = append(out, prop.Name+" is assumed")
		case idx >= 0 && prop.Scope != "" && file.Properties[idx].Scope == "":
			out = append(out, prop.Name+" "+prop.Scope)
		default:
		}
	}

	return out
}

func (s *sourceShape) unsaidModules(said []string) []string {
	var out []string

	for _, module := range s.bundle.Unproved {
		if !slices.ContainsFunc(said, func(one string) bool { return sameName(one, module) }) {
			out = append(out, "module "+module+" is not proved")
		}
	}

	return out
}

// sameName holds for two names of which one may carry a library or module more than the other.
func sameName(one, other string) bool {
	return one == other || strings.HasSuffix(one, "::"+other) || strings.HasSuffix(other, "::"+one)
}

func sayShape(out io.Writer, file *claims.Claims, ran *reproduction) {
	for _, warning := range ran.shape.bundle.Warnings {
		say.Printf(out, "warning: %s\n", safe(warning))
	}

	for _, failure := range ran.failed {
		say.Printf(out, "warning: library %s did not build: %v\n",
			safe(failure.library), failure.err)
	}

	if unsaid := ran.shape.unsaid(file); len(unsaid) > 0 {
		say.Printf(out, "warning: the claims leave out what the source shows: %s\n",
			safeAll(unsaid))
	}

	if len(ran.skipped) > 0 {
		say.Printf(out, "%d claims not checked\n", len(ran.skipped))
	}
}

// runProofs gives the results of the libraries that built, and which ones did not.
func runProofs(
	ctx context.Context, runner recheck.Runner, dir string,
) ([]recheck.Status, buildErrors, error) {
	statuses, err := runner.Run(ctx, dir)

	var failed buildErrors

	switch {
	case errors.Is(err, errStopped):
		return nil, nil, err //nolint:wrapcheck // already worded
	case errors.As(err, &failed):
		return statuses, failed, nil
	case err != nil:
		return nil, nil, fmt.Errorf("%w: %w", errCannotRun, err)
	default:
		return statuses, nil, nil
	}
}
