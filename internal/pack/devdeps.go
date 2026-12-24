package pack

import (
	"os"
	"path/filepath"

	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/starlark"
)

// DevNames names the locked packages that MODULE.bazel marks as for development only.
func DevNames(dir string) map[string]bool {
	out := map[string]bool{}

	raw, err := os.ReadFile(filepath.Join(dir, "MODULE.bazel")) //nolint:gosec // the project
	if err != nil {
		return out
	}

	file, err := lock.Read(dir)
	if err != nil {
		return out
	}

	modules := starlark.DevModules(string(raw))

	for _, row := range file.Packages {
		if modules[row.ModuleName()] {
			out[row.Name] = true
		}
	}

	return out
}
