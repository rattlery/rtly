package claims

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/pack"
)

const libraryRule = "rattle_library"

type ruleCall struct {
	folder, name, crate string
	repos               []string
	statesCrate         bool
}

func (r *ruleCall) label() string {
	if r.folder == "." {
		return "//:" + r.name
	}

	return "//" + r.folder + ":" + r.name
}

// Reach is a library and the repos that it depends on.
type Reach struct {
	Library string
	Repos   []string
}

// Reaches lists what each library outside tests depends on.
func Reaches(dir string) []Reach {
	found, err := ruleCalls(dir)
	if err != nil {
		return nil
	}

	var out []Reach

	for _, one := range found {
		if !slices.Contains(strings.Split(one.folder, "/"), "tests") {
			out = append(out, Reach{Library: one.label(), Repos: one.repos})
		}
	}

	return out
}

// dashWarnings names the libraries whose crate would get a dash, which Rattle takes in no crate name.
func dashWarnings(dir string) []string {
	found, err := ruleCalls(dir)
	if err != nil {
		return nil
	}

	var out []string

	for _, one := range found {
		fix, crate := "set name to ", one.name
		if one.statesCrate {
			fix, crate = "remove crate_name and set name to ", one.crate
		}

		if strings.Contains(crate, "-") {
			out = append(out, one.label()+": Rattle takes no dash in a crate name, so "+fix+
				strings.ReplaceAll(crate, "-", "_"))
		}
	}

	return out
}

// Libraries lists the rattle_library targets of a package, such as //:name or //folder:name.
func Libraries(dir string) ([]string, error) {
	found, err := ruleCalls(dir)
	if err != nil {
		return nil, err
	}

	var out []string

	for _, one := range found {
		if one.name != "" {
			out = append(out, one.label())
		}
	}

	return out, nil
}

func Declared(dir string) ([]string, error) {
	found, err := ruleCalls(dir)

	out := make([]string, len(found))
	for idx, one := range found {
		out[idx] = one.name
	}

	return out, err
}

func ruleCalls(dir string) ([]ruleCall, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err //nolint:wrapcheck // the caller only skips the hint
	}

	found, err := layoutBy(pack.NewListing(abs), func(folder string) bool {
		return core.IsBazel(folder) || len(namesIn(folder)) > 0
	})
	if err != nil {
		return nil, err
	}

	var out []ruleCall

	for _, folder := range found.claimed {
		for _, call := range libraryCalls(buildText(filepath.Join(abs, filepath.FromSlash(folder)))) {
			out = append(
				out,
				ruleCall{
					folder: folder, name: nameArgument(call), crate: argument(call, "crate_name"),
					statesCrate: states(call, "crate_name"), repos: reposIn(call),
				},
			)
		}
	}

	return out, nil
}

func namesIn(folder string) []string { return declaredNames(buildText(folder)) }

func buildText(folder string) string {
	for _, name := range buildFiles() {
		raw, err := os.ReadFile(filepath.Join(folder, name)) //nolint:gosec // the package
		if err == nil {
			return string(raw)
		}
	}

	return ""
}
