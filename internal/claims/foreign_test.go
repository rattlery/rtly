package claims_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	appManifest = "app/rattlery.json"
	appModule   = "app/MODULE.bazel"
	appBuild    = "app/BUILD.bazel"
)

func stated(t *testing.T, name string, deps ...manifest.Dep) string {
	t.Helper()

	const hash = "sha256:0000000000000000000000000000000000000000000000000000000000000000"

	man := manifest.Manifest{
		Name: name, Version: ver1, Description: "App", License: "MIT",
		Keywords: nil, Toolchain: hash, CacheKey: "", Deps: append([]manifest.Dep{}, deps...),
		Files: []manifest.File{{Role: "source", Hash: hash, Size: 1}},
	}

	key, code := manifest.CacheKey(man)
	if code != "" {
		t.Fatal(code)
	}

	man.CacheKey = key

	out, err := manifest.Encode(man)
	if err != nil {
		t.Fatal(err)
	}

	return string(out)
}

func TestGatherBazelLooksIntoInstalledDependenciesForForeignCode(t *testing.T) {
	t.Parallel()

	const hash = "sha256:0000000000000000000000000000000000000000000000000000000000000000"

	coil := manifest.Dep{Name: "github.com/acme/coil", Version: ver1, Manifest: hash}
	locked := lock.File{Packages: []lock.Package{{
		Name: coil.Name, Version: coil.Version, SHA256: hash, Publisher: "", Index: 1, Direct: true,
	}}}

	for _, installed := range []bool{true, false} {
		files := map[string]string{
			rattleBuilt: compiler,
			appManifest: stated(t, "ann/app", coil),
			appModule: "local_path_override(module_name = \"rattle\", path = \"../src/rattle\")\n" +
				"bazel_dep(name = \"coil\")\n",
			appBuild: "load(\"@rattle//bazel:rules.bzl\", \"rattle_library\")\n" +
				"rattle_library(name = \"app\", deps = [\"@coil//:coil\"])\n",
			"app/src/lib.rt": "#[total]\nfn blocks_for(n: u64) -> u64\n    requires { n <= 10 }\n" +
				"    ensures { n <= result }\n{ n }\n",
		}

		if installed {
			folder := "app/.rtly/pkgs/github.com/acme/coil/1.0.0/"
			files["app/rtly.lock"] = string(locked.Encode())
			files[folder+"rattlery.json"] = stated(t, coil.Name)
			files[folder+"BUILD.bazel"] = lib1("coil")
			files[folder+"src/lib.rt"] = "extern \"C\" {\n    fn abs(n: i32) -> i32;\n}\n"
		}

		got, err := claims.GatherBazel(t.Context(), filepath.Join(tree(t, files), "app"),
			func(context.Context, string, ...string) error { return nil })
		if err != nil {
			t.Fatal(err)
		}

		foreign := strings.Contains(string(got.Claims), "assumes foreign code")
		said := strings.Join(got.Warnings, "\n")
		unchecked := strings.Contains(said, "not looked into for foreign code")
		named := strings.Contains(
			said,
			"run rtly add github.com/acme/coil@1.0.0, then run this again",
		)

		if foreign != installed || unchecked == installed || named == installed {
			t.Fatal(installed, string(got.Claims), got.Warnings)
		}
	}
}

func TestAnIncludeThatOnlyCargoBuildsIsNoWarning(t *testing.T) {
	t.Parallel()

	const cargo = "#[cfg(stripped)]\nmod fast {\n    include!(concat!(env!(\"OUT_DIR\"), \"/fast.rs\"));\n}\n"

	for source, warned := range map[string]bool{
		cargo:                              false,
		cargo + "include!(\"../x.rs\");\n": true,
	} {
		got, err := claims.GatherBazel(t.Context(), filepath.Join(tree(t, map[string]string{
			rattleBuilt: compiler,
			appManifest: stated(t, "ann/app"),
			appModule:   "local_path_override(module_name = \"rattle\", path = \"../src/rattle\")\n",
			appBuild: "load(\"@rattle//bazel:rules.bzl\", \"rattle_library\")\n" +
				"rattle_library(name = \"app\")\n",
			"app/src/lib.rs": source,
		}), "app"), func(context.Context, string, ...string) error { return nil })
		if err != nil {
			t.Fatal(err)
		}

		if strings.Contains(strings.Join(got.Warnings, "\n"), "not looked into") != warned {
			t.Error(warned, got.Warnings, string(got.Claims))
		}
	}
}
