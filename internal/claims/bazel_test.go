package claims_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

const buildFile = `load("@rattle//bazel:rules.bzl", "rattle_library", "rattle_test")

# proved = False in a comment is ignored
rattle_library(
    name = "semver",
    deps = ["@rattle//library/std"],
    unproved = ["io-error"],
    axioms = ["Prim.Axiom.lem"],
)

rattle_test(
    name = "semver_test",
    size = "small",
    crate = ":semver",
)
`

var errBoom = errors.New("boom")

func workspace(t *testing.T, build string) string {
	t.Helper()

	base := t.TempDir()
	files := map[string]string{
		"seeds/MODULE.bazel": "module(name = \"w\")\nlocal_path_override(\n    module_name = \"rattle\",\n" +
			"    path = \"../src/rattle\",\n)\n",
		"seeds/semver/BUILD.bazel": build,
		"src/rattle/build/rattle":  "rattle",
	}

	for name, body := range files {
		full := filepath.Join(base, filepath.FromSlash(name))

		err := os.MkdirAll(filepath.Dir(full), 0o750)
		if err != nil {
			t.Fatal(err)
		}

		err = os.WriteFile(full, []byte(body), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	return filepath.Join(base, "seeds", "semver")
}

func TestGatherBazel(t *testing.T) {
	t.Parallel()

	dir := workspace(t, buildFile)

	var calls []string

	run := func(_ context.Context, _ string, args ...string) error {
		calls = append(calls, strings.Join(args, " "))

		return nil
	}

	out, err := claims.GatherBazel(t.Context(), dir, run)
	if err != nil {
		t.Fatal(err)
	}

	want := `{"rattlec":"rattle sha256:309f3cbb24224271","compiler_hash":"sha256:` +
		`309f3cbb242242718db444b03c3710fa317ea62b654fb490e943de31e34d021d","properties":[` +
		`{"name":"memory safe, no undefined behaviour","status":"proved","covers":"semver"}],` +
		`"unproved_modules":["io-error"],"axioms":1,"holes":0,"contract_share":0}`
	if string(out) != want {
		t.Errorf("out = %s", out)
	}

	if strings.Join(calls, "|") != "build //semver:semver|test //semver:semver_test" {
		t.Errorf("calls = %v", calls)
	}
}

func TestGatherBazelBuildFails(t *testing.T) {
	t.Parallel()

	dir := workspace(t, buildFile)

	failing := func(context.Context, string, ...string) error { return errBoom }

	_, err := claims.GatherBazel(t.Context(), dir, failing)
	if !errors.Is(err, errBoom) {
		t.Errorf("err = %v", err)
	}
}

func TestGatherBazelUnprovedCrate(t *testing.T) {
	t.Parallel()

	dir := workspace(
		t,
		strings.Replace(buildFile, `name = "semver",`, `name = "semver", proved = False,`, 1),
	)

	_, err := claims.GatherBazel(
		t.Context(),
		dir,
		func(context.Context, string, ...string) error { return nil },
	)
	if !errors.Is(err, claims.ErrBuild) {
		t.Errorf("err = %v", err)
	}
}

func TestIsBazel(t *testing.T) {
	t.Parallel()

	if !claims.IsBazel(workspace(t, buildFile)) {
		t.Error("a rattle_library folder is not detected")
	}

	if claims.IsBazel(t.TempDir()) {
		t.Error("an empty folder is detected")
	}
}
