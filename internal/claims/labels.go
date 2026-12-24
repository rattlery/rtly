package claims

import (
	"os"
	"path/filepath"

	core "github.com/rattlery/core/claims"
)

const libraryRule = "rattle_library"

type ruleCall struct{ folder, name string }

// Libraries lists the rattle_library targets of a package, such as //:name or //folder:name.
func Libraries(dir string) ([]string, error) {
	found, err := ruleCalls(dir)
	if err != nil {
		return nil, err
	}

	var out []string

	for _, one := range found {
		if one.name == "" {
			continue
		}

		label := "//" + one.folder
		if one.folder == "." {
			label = "//"
		}

		out = append(out, label+":"+one.name)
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

	found, err := layoutBy(abs, func(folder string) bool {
		return core.IsBazel(folder) || len(namesIn(folder)) > 0
	})
	if err != nil {
		return nil, err
	}

	var out []ruleCall

	for _, folder := range found.claimed {
		for _, name := range namesIn(filepath.Join(abs, filepath.FromSlash(folder))) {
			out = append(out, ruleCall{folder: folder, name: name})
		}
	}

	return out, nil
}

func namesIn(folder string) []string {
	for _, name := range buildFiles() {
		raw, err := os.ReadFile(filepath.Join(folder, name)) //nolint:gosec // the package
		if err == nil {
			return declaredNames(string(raw))
		}
	}

	return nil
}
