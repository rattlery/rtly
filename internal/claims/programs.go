package claims

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

var ErrNoPrograms = errors.New("the Bazel build needs programs that are not on PATH")

func buildsWithBazel(dir string) bool {
	abs, err := filepath.Abs(dir)

	return err == nil && (isToolchain(abs) || namesLibrary(abs) || HasSource(abs) && IsBazel(abs))
}

// MissingPrograms names at once every program the project's Bazel build lacks.
func MissingPrograms(dir string, look func(string) (string, error)) error {
	if !buildsWithBazel(dir) {
		return nil
	}

	var missing, fixes []string

	for _, program := range []struct{ name, fix string }{
		{bazelTool, BazelInstall},
		{"gcc", "install gcc (on Debian: apt install gcc)"},
	} {
		_, err := look(program.name)
		if err != nil {
			missing = append(missing, program.name)
			fixes = append(fixes, program.fix)
		}
	}

	if len(missing) == 0 {
		return nil
	}

	return fmt.Errorf("%w: %s. To fix it, %s",
		ErrNoPrograms, strings.Join(missing, " and "), strings.Join(fixes, ", and "))
}
