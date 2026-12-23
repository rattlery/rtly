package claims_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func library(args string) string { return rulesLoad + "rattle_library(" + args + ")\n" }

const noOverride = "module(name = \"w\")\nbazel_dep(name = \"rattle\")\n"

func home(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("RATTLE_HOME", "")

	return dir
}

//nolint:paralleltest // sets HOME
func TestCheckReportsEveryBlockerAtOnce(t *testing.T) {
	home(t)

	got := claims.Check(tree(t, map[string]string{
		moduleBazel:       noOverride,
		"one/BUILD.bazel": library(`name = "one", logic = "@rattle//x"`),
		"two/BUILD.bazel": library(`name = "two", logic = "@rattle//x"`),
		"six/BUILD.bazel": library(`name = "six", proved = False`),
	}))

	lines := make([]string, 0, len(got.Blockers))
	for _, blocker := range got.Blockers {
		lines = append(lines, blocker.Error())
	}

	all := strings.Join(append(lines, got.Warnings...), "\n")
	if len(lines) != 2 || !errors.Is(got.Blockers[0], claims.ErrNoToolchain) {
		t.Fatalf("blockers:\n%s", all)
	}

	for _, want := range []string{
		claims.ErrNoToolchain.Error(), `"one/BUILD.bazel" line`, `"two/BUILD.bazel" line`,
		"sets logic",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("no %q in:\n%s", want, all)
		}
	}

	if strings.Contains(all, "antt gave") {
		t.Errorf("misleading lead in:\n%s", all)
	}
}

func TestDuplicateNamesWarn(t *testing.T) {
	t.Parallel()

	got := claims.ClaimsWarning([]byte(`{"properties":[{"name":"take.read","covers":"a"},` +
		`{"name":"other"},{"name":"take.read","covers":"b"}]}`))
	if !strings.Contains(got, `"take.read" (on a and b)`) || strings.Contains(got, "other") {
		t.Errorf("warning %q", got)
	}
}

//nolint:paralleltest // sets HOME
func TestGatherBazelUsesTheInstalledToolchain(t *testing.T) {
	root := filepath.Join(home(t), ".rattle")
	sum := strings.Repeat("a", 64)
	space := "workspaces/" + sum[:16] + "/rattle/"

	installed := tree(t, map[string]string{
		"toolchains/x/.package":   `{"sha256":"sha256:` + sum + `"}`,
		"toolchains/x/bin/rattle": compiler,
		space + "MODULE.bazel":    "",
		space + "build/rattle":    compiler,
		"bin/.keep":               "",
	})

	err := os.Rename(installed, root)
	if err != nil {
		t.Fatal(err)
	}

	err = os.Symlink(filepath.Join(root, "toolchains", "x", "bin", "rattle"),
		filepath.Join(root, "bin", "rattle"))
	if err != nil && runtime.GOOS == windowsOS {
		t.Skip("no right to make symbolic links")
	}

	if err != nil {
		t.Fatal(err)
	}

	var call []string

	_, err = claims.GatherBazel(t.Context(), tree(t, map[string]string{
		moduleBazel: noOverride, "BUILD": library(`name = "semver"`),
	}), func(_ context.Context, _ string, args ...string) error {
		call = args

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(call) != 3 || !strings.HasPrefix(call[1], "--override_module=rattle=") ||
		!strings.HasSuffix(filepath.ToSlash(call[1]), "/"+space[:len(space)-1]) {
		t.Errorf("call %q", call)
	}
}

func TestGatherBazelFindsRattleThroughRattleHome(t *testing.T) {
	home(t)

	dir := tree(t, map[string]string{
		"rattle/MODULE.bazel": "module(name = \"rattle\")\n",
		"rattle/build/rattle": compiler,
	})
	t.Setenv("RATTLE_HOME", dir)

	var call []string

	_, err := claims.GatherBazel(t.Context(), tree(t, map[string]string{
		moduleBazel: noOverride, "BUILD": library(`name = "semver"`),
	}), func(_ context.Context, _ string, args ...string) error {
		call = args

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	want := "--override_module=rattle=" + filepath.Join(dir, "rattle")
	if !slices.Contains(call, want) {
		t.Errorf("no %q in %q", want, call)
	}
}
