package claims

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
)

var (
	buildComment = regexp.MustCompile(`(?m)#.*$`)
	libraryCall  = regexp.MustCompile(`rattle_library\((?:[^()]|\((?:[^()]|\([^()]*\))*\))*\)`)
	libraryName  = regexp.MustCompile(`\bname\s*=\s*"([^"]+)"`)
	libraryDeps  = regexp.MustCompile(`\bdeps\s*=\s*\[([^\]]*)\]`)
	settingOf    = regexp.MustCompile(
		`(?:rattle_library (\S+) sets \w+, which|of the library ([^\s,]+))`,
	)
)

type sourceLibrary struct{ folder, name, deps string }

// sourceLibraries reads the libraries the BUILD files state, also those core refuses.
func sourceLibraries(abs string) []sourceLibrary {
	found, err := layoutOf(abs)
	if err != nil {
		return nil
	}

	var out []sourceLibrary

	for _, folder := range found.claimed {
		for _, file := range buildFiles() {
			name := filepath.Join(abs, filepath.FromSlash(folder), file)

			raw, err := os.ReadFile(name) //nolint:gosec // the project
			if err != nil {
				continue
			}

			for _, call := range libraryCall.FindAllString(buildComment.ReplaceAllString(string(raw), ""), -1) {
				named := libraryName.FindStringSubmatch(call)
				if named == nil {
					continue
				}

				library := sourceLibrary{folder: folder, name: named[1], deps: ""}
				if deps := libraryDeps.FindStringSubmatch(call); deps != nil {
					library.deps = deps[1]
				}

				out = append(out, library)
			}

			break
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

	libraries := sourceLibraries(abs)
	out := make([]string, len(libraries))

	for idx, library := range libraries {
		out[idx] = library.name
	}

	return out
}

// NotClaimed names the libraries of dir that a publish claims nothing for.
func NotClaimed(dir string) []string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}

	bundle, err := shipped(abs)
	if err != nil {
		return nil
	}

	return slices.DeleteFunc(LibraryNames(dir), func(name string) bool {
		return slices.ContainsFunc(bundle.Libraries, func(plan core.Plan) bool {
			return plan.Library == name
		})
	})
}

// buildUnchecked compiles the libraries left unclaimed over a setting, so that one that does not
// build is never published.
func buildUnchecked(
	ctx context.Context, run Runner, root, abs string, flags, warnings []string,
) error {
	var names []string

	for _, warning := range warnings {
		for _, match := range settingOf.FindAllStringSubmatch(warning, -1) {
			names = append(names, match[1]+match[2])
		}
	}

	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return err //nolint:wrapcheck // both are absolute
	}

	var targets []string

	for _, library := range sourceLibraries(abs) {
		if slices.Contains(names, library.name) {
			pkg := strings.TrimPrefix(path.Join(filepath.ToSlash(rel), library.folder), ".")
			targets = append(targets, "//"+pkg+":"+library.name)
		}
	}

	if len(targets) == 0 {
		return nil
	}

	return run(ctx, root, slices.Concat([]string{"build"}, flags, targets)...)
}
