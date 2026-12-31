package lsp_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
)

type overrideCase struct {
	set  func(t *testing.T, dir string)
	says string
}

func overrideCases() map[string]overrideCase {
	return map[string]overrideCase{
		"rtly override": {func(t *testing.T, dir string) {
			t.Helper()

			local := t.TempDir()
			put(t, filepath.Join(local, moduleName), "module(name = \"acme__lib\")\n")

			err := bazel.SetLocal(dir, libFull, local, nil)
			if err != nil {
				t.Fatal(err)
			}
		}, "`rtly override` takes it from a local folder"},
		moduleName: {func(t *testing.T, dir string) {
			t.Helper()

			path := filepath.Join(dir, moduleName)

			data, err := os.ReadFile(filepath.Clean(path))
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}

			put(t, path, string(data)+
				"local_path_override(module_name = \""+bazel.ModuleName(libFull)+
				"\", path = \"../mine\")\n")
		}, "MODULE.bazel replaces it with other code"},
	}
}

func TestHoverSaysNotKnownUnderAnOverride(t *testing.T) {
	t.Parallel()

	for name, override := range overrideCases() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			hub := newRtHub(t, "")
			dir := t.TempDir()
			put(t, filepath.Join(dir, moduleName), "module(name = \"app\")\n")

			_, err := hub.hub.Client().Add(context.Background(), dir, libFull)
			if err != nil {
				t.Fatal(err)
			}

			err = bazel.Add(dir, libFull, libVersion)
			if err != nil {
				t.Fatal(err)
			}

			put(t, filepath.Join(dir, "main.rt"), libUse)

			session := rtEditor(t, hub)
			uri := session.view(dir)
			wantProof(t, session.read(uri, libUse, "sure(1)"), "proved, says its publisher**")

			override.set(t, dir)

			// The very next hover may not show the word without the doubt.
			neverProved(t, session.at(uri, libUse, "sure(1)"))
			wantProof(t, session.read(uri, libUse, "sure(1)"),
				"**Proof not known**", override.says)
		})
	}
}
