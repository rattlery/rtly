package claims

import (
	"context"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/pack"
)

type sourceLibrary struct {
	folder, name string
	repos        []string
}

// sourceLibraries reads the libraries the BUILD files state, also those core refuses.
func sourceLibraries(listing *pack.Listing) []sourceLibrary {
	abs := listing.Dir

	found, err := layoutOf(listing)
	if err != nil {
		return nil
	}

	var out []sourceLibrary

	for _, folder := range found.claimed {
		for _, call := range libraryCalls(buildText(filepath.Join(abs, filepath.FromSlash(folder)))) {
			if name := nameArgument(call); name != "" {
				out = append(out, sourceLibrary{folder: folder, name: name, repos: reposIn(call)})
			}
		}
	}

	return out
}

// LibraryNames names the libraries the BUILD files of dir state.
func LibraryNames(dir string) []string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}

	libraries := sourceLibraries(pack.NewListing(abs))
	out := make([]string, len(libraries))

	for idx, library := range libraries {
		out[idx] = library.name
	}

	return out
}

// everyLibraryNamed tells that each library the BUILD files state has a name to build it by.
func everyLibraryNamed(listing *pack.Listing) bool {
	abs := listing.Dir

	found, err := layoutOf(listing)
	if err != nil {
		return false
	}

	var stated int

	for _, folder := range found.claimed {
		for _, call := range libraryCalls(buildText(filepath.Join(abs, filepath.FromSlash(folder)))) {
			if nameArgument(call) == "" {
				if byHand(call) {
					continue
				}

				return false
			}

			stated++
		}
	}

	return stated > 0
}

// byHand tells a library with a computed name that Bazel builds only when asked for by name.
func byHand(call []token) bool {
	tags := stated(call, "tags")
	if !at(tags, 1).is(markToken, "[") {
		return false
	}

	for _, one := range tags[2:] {
		if one.nesting() < 0 {
			break
		}

		if one.kind == textToken && one.text == "manual" {
			return true
		}
	}

	return false
}

// onlyByHand tells a folder whose every library is byHand and has a computed name.
func onlyByHand(dir string) bool {
	calls := libraryCalls(buildText(dir))

	return len(calls) > 0 && !slices.ContainsFunc(calls, func(call []token) bool {
		return nameArgument(call) != "" || !byHand(call)
	})
}

// buildUnchecked compiles the libraries left unclaimed over a setting, so that one that does not
// build is never published.
func buildUnchecked(ctx context.Context, run Runner, root, abs string, flags []string) error {
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return err //nolint:wrapcheck // both are absolute
	}

	var targets []string

	for _, library := range sourceLibraries(pack.NewListing(abs)) {
		pkg := strings.TrimPrefix(path.Join(filepath.ToSlash(rel), library.folder), ".")
		targets = append(targets, "//"+pkg+":"+library.name)
	}

	return run(ctx, root, slices.Concat([]string{"build"}, flags, targets)...)
}
