package claims

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
)

var (
	ErrAmbiguous = errors.New(
		"several folders hold a rattle_library and none is named like the package",
	)
	ErrNoFolder = errors.New(
		"--package needs a folder, relative to the project, whose BUILD file holds a rattle_library",
	)
)

type AmbiguousError struct {
	Folders []string
}

func (e *AmbiguousError) Error() string {
	return ErrAmbiguous.Error() + ": " + strings.Join(e.Folders, ", ")
}

func (*AmbiguousError) Unwrap() error { return ErrAmbiguous }

//nolint:gochecknoglobals // fixed list of folders that hold samples, not the package
var sampleDirs = []string{
	"example", "examples", "test", "tests", "testdata", "research", "notes", "bench",
}

type found struct {
	dir  string
	rel  string
	plan core.Plan
}

func Package(dir, hint string) (string, core.Plan, error) {
	return PackageIn(dir, hint, "")
}

func PackageIn(dir, hint, folder string) (string, core.Plan, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", core.Plan{}, fmt.Errorf("%w: %w", core.ErrBad, err)
	}

	if core.IsBazel(abs) {
		plan, planErr := core.Bazel(abs)

		return abs, plan, planErr //nolint:wrapcheck // core wraps its own errors
	}

	hits, firstErr := scan(abs)

	pick, err := choose(hits, hint, folder)
	if err != nil {
		return "", core.Plan{}, err
	}

	if pick != nil {
		return pick.dir, pick.plan, nil
	}

	if firstErr != nil {
		return "", core.Plan{}, firstErr
	}

	plan, err := core.Bazel(abs)

	return abs, plan, err //nolint:wrapcheck // core wraps its own errors
}

func HasLibrary(dir string) bool {
	_, _, err := Package(dir, "")

	return err == nil || errors.Is(err, ErrAmbiguous) || core.IsBazel(dir)
}

func scan(abs string) ([]found, error) {
	var hits []found

	var firstErr error

	walkErr := filepath.WalkDir(abs, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return nil //nolint:nilerr // an unreadable folder holds no claim
		}

		if path != abs && skipped(entry.Name()) {
			return filepath.SkipDir
		}

		if path == abs || !core.IsBazel(path) {
			return nil
		}

		plan, planErr := core.Bazel(path)
		if planErr != nil {
			firstErr = cmpErr(firstErr, planErr)

			return nil
		}

		rel, _ := filepath.Rel(abs, path) //nolint:errcheck // path is under abs
		hits = append(hits, found{dir: path, rel: filepath.ToSlash(rel), plan: plan})

		return nil
	})
	if walkErr != nil {
		firstErr = cmpErr(firstErr, fmt.Errorf("%w: %w", core.ErrBad, walkErr))
	}

	return hits, firstErr
}

func cmpErr(first, next error) error {
	if first != nil {
		return first
	}

	return next
}

func skipped(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "bazel-") ||
		name == "node_modules"
}

func choose(hits []found, hint, folder string) (*found, error) {
	if folder != "" {
		want := strings.Trim(filepath.ToSlash(filepath.Clean(folder)), "/")

		for idx := range hits {
			if hits[idx].rel == want {
				return &hits[idx], nil
			}
		}

		return nil, fmt.Errorf("%w: %s", ErrNoFolder, folder)
	}

	if len(hits) <= 1 {
		return first(hits), nil
	}

	main := slices.DeleteFunc(slices.Clone(hits), func(hit found) bool {
		return sample(hit.rel)
	})
	if len(main) == 1 {
		return &main[0], nil
	}

	if len(main) == 0 {
		main = hits
	}

	want := squash(hint)
	wants := []string{want, strings.TrimPrefix(want, "rattle"), strings.TrimSuffix(want, "rattle")}
	named := slices.DeleteFunc(slices.Clone(main), func(hit found) bool {
		return want == "" || !slices.Contains(wants, squash(filepath.Base(hit.rel)))
	})

	if len(named) == 1 {
		return &named[0], nil
	}

	var rels []string
	for idx := range main {
		rels = append(rels, main[idx].rel)
	}

	return nil, &AmbiguousError{Folders: rels}
}

func sample(rel string) bool {
	return slices.ContainsFunc(strings.Split(rel, "/"), func(part string) bool {
		return slices.Contains(sampleDirs, part)
	})
}

func first(hits []found) *found {
	if len(hits) == 0 {
		return nil
	}

	return &hits[0]
}

func squash(name string) string {
	if _, tail, ok := strings.Cut(name, "/"); ok {
		name = tail
	}

	name = strings.ToLower(name)
	name = strings.NewReplacer("-", "", "_", "", ".", "").Replace(name)

	return name
}
