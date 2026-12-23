package claims

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
)

const forkManifest = "Rattle.json"

var (
	starlarkComment = regexp.MustCompile(`(?m)#.*$`)
	overrideCall    = regexp.MustCompile(`\b(?:git|archive)_override\s*\([^)]*\)`)
	namesRattle     = regexp.MustCompile(`\bmodule_name\s*=\s*["']rattle["']`)
	forkURL         = regexp.MustCompile(`github\.com[/:]rattle-foundation/rattle(?:\.git)?["'/]`)
)

// ForFork tells whether the project carries a sure mark of the rattle-foundation compiler.
func ForFork(dir string) bool {
	return forkPackageFile(dir) || forkOverride(dir)
}

func forkPackageFile(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, forkManifest)) //nolint:gosec // the project
	if err != nil {
		return false
	}

	var keys map[string]json.RawMessage
	if json.Unmarshal(raw, &keys) != nil {
		return false
	}

	for _, key := range []string{"crates", "packages", "workspace"} {
		if _, ok := keys[key]; ok {
			return true
		}
	}

	return false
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
