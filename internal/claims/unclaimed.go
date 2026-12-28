package claims

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/pack"
)

// Unclaimed says why a project that looks like it has proofs will claim none, or is empty.
func Unclaimed(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}

	return unclaimedIn(pack.NewListing(abs))
}

func unclaimedIn(listing *pack.Listing) string {
	abs := listing.Dir
	if isToolchain(abs) || libraryIn(listing) {
		return ""
	}

	found, err := layoutOf(listing)
	if err == nil {
		for _, folder := range found.claimed {
			_, planErr := core.Bazel(filepath.Join(abs, filepath.FromSlash(folder)))
			if planErr != nil {
				return noneClaimed + "since rtly cannot read " + advice(folder, planErr).Error()
			}
		}
	}

	if !hasCode(abs, func(string) bool { return false }) {
		return ""
	}

	return noLibrary(listing, found)
}

const (
	noneClaimed     = "no proofs will be claimed, "
	separatePackage = "has a MODULE.bazel of its own, so it is a separate package: "
)

const namedModules = 3

// nestedNotes names the nested modules whose libraries are left aside though nothing says so.
func nestedNotes(listing *pack.Listing, nested []string) []string {
	files, err := listing.Sources()
	if err != nil {
		return nil
	}

	silent := silentModules(listing.Dir, files, nested)

	slices.Sort(silent)

	var out []string

	for _, module := range silent[:min(len(silent), namedModules)] {
		out = append(out, "the libraries in "+module+" are uploaded with this package but get "+
			"no proofs here, since it has a MODULE.bazel of its own: to claim them, run rtly init in "+
			module+" and publish it as its own package")
	}

	if more := len(silent) - len(out); more > 0 {
		out = append(out, fmt.Sprintf("%d more folders with a MODULE.bazel of their own hold "+
			"libraries that get no proofs here: publish each as its own package too", more))
	}

	return out
}

func silentModules(dir string, files []pack.File, nested []string) []string {
	var silent []string

	for _, file := range files {
		folder := path.Dir(file.Path)
		if !slices.Contains(buildFiles(), path.Base(file.Path)) || sample(folder) {
			continue
		}

		module := moduleOf(folder, nested)
		if module != "" && !slices.Contains(silent, module) &&
			slices.ContainsFunc(
				libraryCalls(buildText(filepath.Join(dir, filepath.FromSlash(folder)))),
				claimable,
			) {
			silent = append(silent, module)
		}
	}

	return silent
}

func moduleOf(folder string, nested []string) string {
	var module string

	for _, one := range nested {
		if len(one) > len(module) && within(folder, []string{one}) {
			module = one
		}
	}

	return module
}

func claimable(call []token) bool {
	proved := stated(call, "proved")

	return len(proved) < 2 || proved[1].text != "False"
}

func noLibrary(listing *pack.Listing, found layout) string {
	abs := listing.Dir
	separate := slices.DeleteFunc(slices.Clone(found.nested), sample)
	notOwn := func(rel string) bool { return sample(rel) || slices.Contains(found.nested, rel) }

	if len(found.claimed) == 0 && len(separate) > 0 && !hasCode(abs, notOwn) {
		return noneClaimed + "since each of these folders " + separatePackage + strings.Join(
			separate,
			", ",
		) + ". Run rtly init in each"
	}

	if program(listing) {
		return noneClaimed + "since this is a program, and a program has no library to claim"
	}

	text := noneClaimed + "although the project has .rt, .rs or .antt files: no BUILD file " +
		"declares a " + libraryRule + " that rtly can claim"

	_, outside := core.Workspace(abs)
	if outside != nil {
		text = noneClaimed + "since this folder has no MODULE.bazel, and only a " + libraryRule +
			" of a Bazel project is claimed"
	}

	if rule := otherRule(listing, found.nested); rule != "" {
		text += ", and rtly does not read " + rule
	}

	see := " (see " + declaring + ")"

	_, noModule := core.Workspace(abs)
	if noModule != nil {
		see = " (rtly new writes both files for a new project: see " + declaring + " and " + moduling + ")"
	}

	return text + ". To claim proofs, " + toDeclare(listing) + see
}

func program(listing *pack.Listing) bool {
	files, _ := listing.Sources() //nolint:errcheck // an unreadable project is not called a program
	has := func(name string) bool {
		return slices.ContainsFunc(files, func(file pack.File) bool {
			return path.Base(file.Path) == name && !sample(path.Dir(file.Path))
		})
	}

	return has("main.rt") && !has("lib.rt")
}

func toDeclare(listing *pack.Listing) string {
	_, noModule := core.Workspace(listing.Dir)
	files, _ := listing.Sources() //nolint:errcheck // an unreadable project has no BUILD file
	noBuild := !slices.ContainsFunc(files, func(file pack.File) bool {
		return slices.Contains(buildFiles(), path.Base(file.Path))
	})

	switch {
	case noModule != nil && noBuild:
		return "add MODULE.bazel and a BUILD.bazel that declares one"
	case noModule != nil:
		return "add MODULE.bazel and declare one in a BUILD.bazel"
	case noBuild:
		return "add a BUILD.bazel that declares one"
	default:
		return "declare one in a BUILD.bazel"
	}
}

var otherLibraryRule = regexp.MustCompile(`^rattl\w*_library$`)

// otherRule names a library rule of the package's own BUILD files that looks like Rattle's.
func otherRule(listing *pack.Listing, nested []string) string {
	abs := listing.Dir

	files, err := listing.Sources()
	if err != nil {
		return ""
	}

	for _, file := range files {
		folder := path.Dir(file.Path)
		if !slices.Contains(buildFiles(), path.Base(file.Path)) || sample(folder) ||
			within(folder, nested) {
			continue
		}

		name := filepath.Join(abs, filepath.FromSlash(file.Path))
		raw, _ := os.ReadFile(name) //nolint:errcheck,gosec // a packed file

		if rule := otherRuleIn(string(raw)); rule != "" {
			return rule
		}
	}

	return ""
}

func within(folder string, modules []string) bool {
	return slices.ContainsFunc(modules, func(module string) bool {
		return folder == module || strings.HasPrefix(folder, module+"/")
	})
}

func otherRuleIn(source string) string {
	tokens := tokensOf(source)

	for idx, one := range tokens {
		if one.kind == wordToken && one.text != libraryRule &&
			otherLibraryRule.MatchString(one.text) && at(tokens, idx+1).is(markToken, "(") {
			return one.text
		}
	}

	return ""
}

func hasCode(dir string, skip func(rel string) bool) bool {
	var found bool

	//nolint:errcheck // an unreadable folder holds no source
	_ = filepath.WalkDir(dir, func(name string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil || found:
			return filepath.SkipAll
		case entry.IsDir() && name != dir && ignored(dir, name, skip):
			return filepath.SkipDir
		case !entry.IsDir() && isCode(entry.Name()):
			found = true
		default:
		}

		return nil
	})

	return found
}

func ignored(dir, folder string, skip func(rel string) bool) bool {
	rel, err := filepath.Rel(dir, folder)

	return skipped(filepath.Base(folder)) || err == nil && skip(filepath.ToSlash(rel))
}

func isCode(name string) bool {
	return name == "antt-project.json" ||
		slices.Contains([]string{".rt", ".rs", ".antt"}, filepath.Ext(name))
}

func namesLibrary(listing *pack.Listing) bool {
	found, err := layoutOf(listing)

	return err == nil && len(found.claimed) > 0
}
