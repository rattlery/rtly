package claims_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/claims"
)

func TestGatherBazelTakesTheNameADependencyIsStatedUnder(t *testing.T) {
	t.Parallel()

	const hash = "sha256:0000000000000000000000000000000000000000000000000000000000000000"

	man := manifest.Manifest{
		Name: "ann/app", Version: "1.0.0", Description: "App", License: "MIT",
		Keywords: nil, Toolchain: hash, CacheKey: "",
		Deps:  []manifest.Dep{{Name: "github.com/acme/coil", Version: "1.0.0", Manifest: hash}},
		Files: []manifest.File{{Role: "source", Hash: hash, Size: 1}},
	}

	key, code := manifest.CacheKey(man)
	if code != "" {
		t.Fatal(code)
	}

	man.CacheKey = key

	stated, err := manifest.Encode(man)
	if err != nil {
		t.Fatal(err)
	}

	dir := tree(t, map[string]string{
		"src/rattle/build/rattle": compiler,
		"app/rattlery.json":       string(stated),
		"app/MODULE.bazel": "local_path_override(module_name = \"rattle\", path = \"../src/rattle\")\n" +
			"bazel_dep(name = \"coil\")\n",
		"app/BUILD.bazel": "load(\"@rattle//bazel:rules.bzl\", \"rattle_library\")\n" +
			"rattle_library(name = \"app\", deps = [\"@coil//:coil\"])\n",
		"app/src/lib.rt": "#[total]\nfn blocks_for(n: u64) -> u64\n    requires { n <= 10 }\n" +
			"    ensures { n <= result }\n{ n }\n",
	})

	got, err := claims.GatherBazel(t.Context(), filepath.Join(dir, "app"),
		func(context.Context, string, ...string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(got.Claims), "rests on github.com/acme/coil 1.0.0") {
		t.Fatal(string(got.Claims), got.Warnings)
	}
}
