package bazel_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	pinned   = "acme/lib"
	held100  = "1.0.0"
	moduleAt = "module(name = \"app\")\n"
	heldAt   = "single_version_override(module_name = \"rtly_acme_lib\", version = \"1.0.0\")\n"
	patched  = "single_version_override(\n    module_name = \"rtly_acme_lib\",\n" +
		"    patches = [\"a.patch\"],\n    version = \"1.0.0\",\n)\n"
)

func inModule(t *testing.T, text string, change func(dir string) (bool, error)) (string, bool) {
	t.Helper()

	dir := t.TempDir()
	path := filepath.Join(dir, "MODULE.bazel")

	err := os.WriteFile(path, []byte(text), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	changed, err := change(dir)
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(path) //nolint:gosec // the test folder
	if err != nil {
		t.Fatal(err)
	}

	return string(got), changed
}

func TestPinWritesMovesAndKeepsAnOverride(t *testing.T) {
	t.Parallel()

	for before, want := range map[string]string{
		moduleAt:                 moduleAt + heldAt,
		"module(name = \"app\")": moduleAt + heldAt,
		moduleAt + heldAt:        moduleAt + heldAt,
		moduleAt + patched:       moduleAt + patched,
		moduleAt + "# " + heldAt: moduleAt + "# " + heldAt + heldAt,
		moduleAt + "single_version_override(\n    module_name = \"rtly_acme_lib\",\n" +
			"    version = \"0.9.0\",\n)\n": moduleAt + heldAt,
		moduleAt + "single_version_override (module_name = \"rtly_acme_lib\", " +
			"version = \"0.9.0\")\n": moduleAt + heldAt,
		moduleAt + "single_version_override\n(module_name = \"rtly_acme_lib\", " +
			"version = \"0.9.0\")\n": moduleAt + heldAt,
	} {
		got, changed := inModule(t, before, func(dir string) (bool, error) {
			return bazel.Pin(dir, pinned, held100)
		})
		if got != want || changed != (before != want) {
			t.Errorf("%q: %q %v", before, got, changed)
		}
	}
}

func TestUnpinTakesOnlyItsOwnOverride(t *testing.T) {
	t.Parallel()

	for before, want := range map[string]string{
		moduleAt + heldAt:                   moduleAt,
		moduleAt + patched:                  moduleAt + patched,
		moduleAt + "# " + heldAt:            moduleAt + "# " + heldAt,
		heldAt[:len(heldAt)-1] + " # why\n": " # why\n",
		moduleAt:                            moduleAt,
	} {
		got, changed := inModule(t, before, func(dir string) (bool, error) {
			return bazel.Unpin(dir, pinned, held100)
		})
		if got != want || changed != (before != want) {
			t.Errorf("%q: %q %v", before, got, changed)
		}
	}

	got, _ := inModule(t, heldAt, func(dir string) (bool, error) {
		return bazel.Unpin(dir, pinned, "2.0.0")
	})
	if got != heldAt {
		t.Error(got)
	}
}

func TestOverridesLeavesOutTheLockedPin(t *testing.T) {
	t.Parallel()

	for version, want := range map[string][]string{
		held100: nil, "2.0.0": {"single_version_override of rtly_acme_lib"},
	} {
		var got []string

		inModule(t, heldAt, func(dir string) (bool, error) {
			got = bazel.Overrides(dir, lock.File{Packages: []lock.Package{{
				Name: pinned, Version: version, SHA256: "", Publisher: "", Index: 0, Direct: true,
			}}})

			return false, nil
		})

		if !slices.Equal(got, want) {
			t.Errorf("%s: %v", version, got)
		}
	}
}
