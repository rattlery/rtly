package claims

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/pack"
)

var binaryCall = regexp.MustCompile(`(?m)^\s*rattle_binary\s*\([^)]*?\bname\s*=\s*"([\w.+-]+)"`)

// Binary is a rattle_binary target of a package.
type Binary struct{ Dir, Name string }

func (b Binary) Label() string { return "//" + b.Dir + ":" + b.Name }

// Path is where Bazel leaves the program, under the workspace.
func (b Binary) Path() string { return path.Join("bazel-bin", b.Dir, b.Name) }

// Binaries lists the programs of the package in root. Sample folders count only when nothing else has one.
func Binaries(root string) ([]Binary, error) {
	files, err := pack.Sources(root)
	if err != nil {
		return nil, fmt.Errorf("list files: %w", err)
	}

	var all, shipped []Binary

	for _, file := range files {
		dir := path.Dir(file.Path)
		if dir == "." {
			dir = ""
		}

		if !slices.Contains(buildFiles(), path.Base(file.Path)) || nestedModule(root, dir) {
			continue
		}

		full := filepath.Join(root, filepath.FromSlash(file.Path))

		raw, err := os.ReadFile(full) //nolint:gosec // the package
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", file.Path, err)
		}

		for _, match := range binaryCall.FindAllStringSubmatch(string(raw), -1) {
			found := Binary{Dir: dir, Name: match[1]}

			all = append(all, found)
			if !sample(dir) {
				shipped = append(shipped, found)
			}
		}
	}

	if len(shipped) > 0 {
		return shipped, nil
	}

	return all, nil
}

func nestedModule(root, dir string) bool {
	for dir != "" && dir != "." {
		_, err := os.Stat(filepath.Join(root, filepath.FromSlash(dir), moduleFile))
		if err == nil {
			return true
		}

		dir = strings.TrimSuffix(path.Dir(dir), ".")
	}

	return false
}

// BuildBinary builds one program with the installed toolchain, whatever the package's override says.
func BuildBinary(ctx context.Context, run Runner, root string, program Binary) error {
	comp, err := installed()
	if err != nil {
		return err
	}

	return run(
		ctx,
		root,
		slices.Concat([]string{"build"}, comp.flags, []string{program.Label()})...)
}
