package claims

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/pack"
)

var (
	ErrNoPrograms = errors.New("the Bazel build needs tools that are not on PATH")
	errNoManifest = errors.New("there is no " + pack.ManifestFile + " here: run rtly init")
)

const GCCInstall = "sudo apt install gcc (Fedora: sudo dnf install gcc)"

const (
	gccTool  = "gcc"
	bazelGet = "mkdir -p ~/.local/bin && curl -fsSLo ~/.local/bin/bazel " +
		"https://github.com/bazelbuild/bazelisk/releases/download/v1.31.0/bazelisk-linux-amd64 && " +
		"chmod +x ~/.local/bin/bazel"
)

// ToolchainNote names the programs a Bazel build needs beside the toolchain and how to get them.
func ToolchainNote(look func(string) (string, error)) string {
	var missing, commands []string

	for _, program := range []struct{ name, command string }{
		{gccTool, GCCInstall},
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

func buildsWithBazel(listed *pack.Listing) bool {
	abs, err := filepath.Abs(listed.Dir)
	if err != nil {
		return false
	}

	listing := listed.In(abs)

	return isToolchain(abs) || namesLibrary(listing) || libraryIn(listing)
}

func NeedsBazel(dir string) bool {
	return !hasProjectFile(dir) || buildsWithBazel(pack.NewListing(dir))
}

// PublishNeeds says what publishing dir takes on x86-64 Linux, and whether all of it is here.
// cpu is why this processor cannot run the toolchain, or nil.

func PublishNeeds(dir string, look func(string) (string, error), cpu error) (string, bool) {
	project := hasProjectFile(dir)
	bazel := NeedsBazel(dir)

	var noTools, noManifest error

	needs := "needs the Rattle toolchain, which rtly publish fetches, and a CPU with AVX2"
	if bazel {
		needs = "needs bazel, gcc and a CPU with AVX2"
		noTools = MissingBuildTools(look)
	}

	if project {
		noManifest = missingManifest(dir)
	}

	lacks := texts(noTools, cpu, noManifest)

	var start string

	switch {
	case !project:
		start = "this folder holds no package. A new one (rtly new) "
	case len(lacks) == 0:
		start = "possible here: this project "
	default:
		start = "rtly publish would stop here. This project "
	}

	if len(lacks) == 0 {
		return start + needs + ", all found", true
	}

	return start + needs + ". Missing: " + strings.Join(lacks, ". Also: "), false
}

func missingManifest(dir string) error {
	_, err := os.Stat(filepath.Join(dir, pack.ManifestFile))
	if err != nil {
		return errNoManifest
	}

	return nil
}

func texts(errs ...error) []string {
	var out []string

	for _, err := range errs {
		if err != nil {
			out = append(out, err.Error())
		}
	}

	return out
}

func hasProjectFile(dir string) bool {
	return slices.ContainsFunc(
		append(buildFiles(), pack.ManifestFile, moduleFile, "antt-project.json"),
		func(name string) bool {
			_, err := os.Stat(filepath.Join(dir, name))

			return err == nil
		},
	)
}

// MissingPrograms names at once every program the project's Bazel build lacks.
func MissingPrograms(dir string, look func(string) (string, error)) error {
	return MissingProgramsListed(pack.NewListing(dir), look)
}

// MissingProgramsListed is MissingPrograms for a walk that nothing has written to the folder since.
func MissingProgramsListed(listing *pack.Listing, look func(string) (string, error)) error {
	if !buildsWithBazel(listing) {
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
