package claims

import (
	"errors"
	"os"
	"path/filepath"

	core "github.com/rattlery/core/claims"
)

// ErrNoModule is a project with a library to build and no MODULE.bazel to build it in.
var ErrNoModule = errors.New("no MODULE.bazel")

// Unbuildable is in the warning for a library that nobody who adds the package can build.
const Unbuildable = "nobody who adds this package can build it"

const (
	declaring = "https://rattlery.dev/configuration#what-your-build-file-may-contain"
	moduling  = "https://rattlery.dev/bazel#add-the-rattle-toolchain"
)

type noModuleError struct{ cause error }

func (e noModuleError) Error() string {
	return plain(
		e.cause,
	).Error() +
		": add one in that folder with bazel_dep(name = \"rattle\") and " +
		"local_path_override(module_name = \"rattle\", path = \".rtly/rattle\"), as " +
		moduling + " shows"
}

func (e noModuleError) Unwrap() []error { return []error{e.cause, ErrNoModule} }

func outsideRepo(dir, root string) string {
	repo := ""

	for cur := dir; cur != root && cur != filepath.Dir(cur); cur = filepath.Dir(cur) {
		_, err := os.Stat(filepath.Join(cur, ".git"))
		if err == nil {
			repo = cur
		}
	}

	if repo == "" {
		return ""
	}

	return "MODULE.bazel is in " + root + ", outside the git repository " + repo +
		", so CI does not have it: add one in " + repo
}

func workspace(dir string) (string, error) {
	root, err := core.Workspace(dir)
	if err != nil {
		return "", noModuleError{cause: err}
	}

	return root, nil
}
