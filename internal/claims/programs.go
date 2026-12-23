package claims

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

var ErrNoPrograms = errors.New("the Bazel build needs tools that are not on PATH")

const (
	gccTool  = "gcc"
	gccLine  = "sudo apt install gcc (Fedora: sudo dnf install gcc)"
	bazelGet = "mkdir -p ~/.local/bin && curl -fsSLo ~/.local/bin/bazel " +
		"https://github.com/bazelbuild/bazel/releases/download/9.3.1/bazel-9.3.1-linux-x86_64 && " +
		"chmod +x ~/.local/bin/bazel"
)

// ToolchainNote names the programs a Bazel build needs beside the toolchain and how to get them.
func ToolchainNote(look func(string) (string, error)) string {
	var missing, commands []string

	for _, program := range []struct{ name, command string }{
		{gccTool, gccLine},
		{bazelTool, bazelGet},
	} {
		_, err := look(program.name)
		if err != nil {
			missing = append(missing, program.name)
			commands = append(commands, "\n  "+program.command)
		}
	}

	if len(missing) == 0 {
		return ""
	}

	return "Note: a Bazel build also needs " + strings.Join(missing, " and ") +
		", not on PATH. To install:" + strings.Join(commands, "")
}

func buildsWithBazel(dir string) bool {
	abs, err := filepath.Abs(dir)

	return err == nil && (isToolchain(abs) || namesLibrary(abs) || HasSource(abs) && IsBazel(abs))
}

// MissingPrograms names at once every program the project's Bazel build lacks.
func MissingPrograms(dir string, look func(string) (string, error)) error {
	if !buildsWithBazel(dir) {
		return nil
	}

	return MissingBuildTools(look)
}

// MissingBuildTools is MissingPrograms for a build that is known to use Bazel.
func MissingBuildTools(look func(string) (string, error)) error {
	var missing, fixes []string

	for _, program := range []struct{ name, fix string }{
		{bazelTool, BazelInstall},
		{gccTool, "install gcc (on Debian: apt install gcc)"},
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
