package claims

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/bazel"
)

const (
	forkManifest    = "rattlebell.json"
	forkManifestMax = 1 << 20
)

var (
	starlarkComment = regexp.MustCompile(`(?m)#.*$`)
	overrideCall    = regexp.MustCompile(`\b(?:git|archive)_override\s*\([^)]*\)`)
	namesRattle     = regexp.MustCompile(`\bmodule_name\s*=\s*["']rattle["']`)
	forkURL         = regexp.MustCompile(`github\.com[/:]rattle-foundation/rattle(?:\.git)?["'/]`)
)

// ForFork tells whether the project carries a sure mark of the rattle-foundation compiler.
func ForFork(dir string) bool {
	if forkOverride(dir) || forkPackageFile(dir) {
		return true
	}

	entries, err := os.ReadDir(dir)

	return err == nil && slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
		return entry.IsDir() && !bazel.Skipped(entry.Name()) &&
			forkPackageFile(filepath.Join(dir, entry.Name()))
	})
}

// forkPackageFile tells whether the package file of dir asks for that compiler by name.
func forkPackageFile(dir string) bool {
	name := filepath.Join(dir, forkManifest)

	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > forkManifestMax {
		return false
	}

	raw, err := os.ReadFile(name) //nolint:gosec // the project
	if err != nil {
		return false
	}

	var keys struct {
		Rattle string `json:"rattle"`
	}

	return json.Unmarshal(raw, &keys) == nil && strings.HasPrefix(keys.Rattle, "rattle-foundation")
}

func forkOverride(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, moduleFile)) //nolint:gosec // the project
	if err != nil {
		return false
	}

	for _, call := range overrideCall.FindAll(starlarkComment.ReplaceAll(raw, nil), -1) {
		if namesRattle.Match(call) && forkURL.Match(call) {
			return true
		}
	}

	return false
}
