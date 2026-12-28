package claims_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/pack"
)

const buildFile = `load("@rattle//bazel:rules.bzl", "rattle_library", "rattle_test")

# proved = False in a comment is ignored
rattle_library(
    name = "semver",
    deps = ["@rattle//library/std"],
    unproved = ["io-error"],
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
		rattleBuilt:                compiler,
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
		`{"name":"memory safe, no undefined behaviour","status":"assumed","covers":"semver"}],` +
		`"unproved_modules":["io-error"],"axioms":0,"holes":0,"contract_share":0}`
	if string(out.Claims) != want || out.Libraries != nil {
		t.Errorf("out = %s %q", out.Claims, out.Libraries)
	}

	if strings.Join(calls, "|") != "test //semver:semver //semver:semver_test" {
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

	report, err := claims.GatherBazel(
		t.Context(),
		dir,
		func(context.Context, string, ...string) error { return nil },
	)
	if err != nil || !strings.Contains(string(report.Claims), `"properties":[]`) {
		t.Errorf("claims = %s, err = %v", report.Claims, err)
	}
}

const aBuild = "a/BUILD.bazel"

func TestGatherBazelBuildsWhatItCannotClaim(t *testing.T) {
	t.Parallel()

	library := func(dep string) string {
		return rulesLoad + "rattle_library(name = \"a\", deps = [\"" + dep + "\"])\n"
	}

	for dep, want := range map[string]string{
		"@foo//:bar": "outside the archive",
		"//b:b":      "//b is outside the package folder, so nobody who adds this package can build it",
	} {
		base := tree(t, map[string]string{
			moduleBazel:     override,
			rattleBinary:    compiler,
			aBuild:          library(dep),
			aSource:         source,
			"b/BUILD.bazel": lib1("b"),
			"b/src/lib.rt":  source,
		})
		dir := filepath.Join(base, "a")

		var calls []string

		got, err := claims.GatherBazel(t.Context(), dir,
			func(_ context.Context, _ string, args ...string) error {
				calls = append(calls, strings.Join(args, " "))

				return nil
			})
		why := strings.Join(got.Warnings, " ")

		empty := strings.Contains(string(got.Claims), `"properties":[]`)
		if err != nil || strings.Join(calls, "|") != "build //a:a" || !empty ||
			!strings.Contains(why, want) {
			t.Errorf("%s: %v, calls %v, warnings %q, claims %s", dep, err, calls, why, got.Claims)
		}

		_, err = claims.GatherBazel(t.Context(), dir,
			func(context.Context, string, ...string) error { return errBoom })
		if !errors.Is(err, errBoom) {
			t.Errorf("%s: err = %v", dep, err)
		}
	}
}

func TestGatherBazelNamesALabelWrittenFromTheWorkspaceRoot(t *testing.T) {
	t.Parallel()

	base := tree(t, map[string]string{
		moduleBazel:         override,
		rattleBinary:        compiler,
		aBuild:              rulesLoad + "rattle_library(name = \"a\", deps = [\"//a/sub:sub\"])\n",
		"a/src/lib.rt":      source,
		"a/sub/BUILD.bazel": lib1("sub"),
		"a/sub/src/lib.rt":  source,
	})

	got, err := claims.GatherBazel(t.Context(), filepath.Join(base, "a"),
		func(context.Context, string, ...string) error { return nil })
	why := strings.Join(got.Warnings, " ")

	if err != nil || strings.Contains(why, "has no BUILD file") ||
		!strings.Contains(why, "//a/sub is inside the package folder") {
		t.Errorf("%v, warnings %q", err, why)
	}
}

func TestGatherBazelAcceptsDeclaredAxiomsWithoutClaims(t *testing.T) {
	t.Parallel()

	dir := workspace(t, strings.Replace(buildFile, `name = "semver",`,
		`name = "semver", axioms = ["Prim.Axiom.lem"],`, 1))

	got, err := claims.GatherBazel(t.Context(), dir,
		func(context.Context, string, ...string) error { return nil })
	if err != nil || !strings.Contains(string(got.Claims), `"properties":[]`) ||
		!strings.Contains(strings.Join(got.Warnings, " "), "sets axioms") {
		t.Errorf("claims = %s %q, %v", got.Claims, got.Warnings, err)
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

const rulesLoad = `load("@rattle//bazel:rules.bzl", "rattle_library")
`

const source = "#[total]\nfn shared(n: u64) -> u64\n    requires { n <= 10 }\n    ensures { n <= result }\n{ n }\n"

func threeLibraries(module string) map[string]string {
	library := func(args string) string { return rulesLoad + "rattle_library(" + args + ")\n" }
	files := map[string]string{
		moduleBazel:        module,
		"one/BUILD.bazel":  library(`name = "one", unproved = ["extra"]`),
		"one/src/lib.rt":   source + "mod extra;\n",
		"one/src/extra.rt": strings.ReplaceAll(source, "shared", "extra"),
		"two/BUILD.bazel":  library(`name = "two"`),
		"two/src/lib.rt":   source,
		"six/BUILD.bazel":  library(`name = "six"`),
		"six/src/lib.rt":   source,
		rattleBinary:       compiler,
	}

	return files
}

const (
	compiler     = "rattle"
	moduleBazel  = "MODULE.bazel"
	rattleBinary = "tc/build/rattle"
)

const override = "module(name = \"w\")\nlocal_path_override(module_name = \"rattle\", path = \"tc\")\n"

func TestGatherBazelSeveralLibraries(t *testing.T) {
	t.Parallel()

	dir := tree(t, threeLibraries(override))

	var calls []string

	got, err := claims.GatherBazel(t.Context(), dir,
		func(_ context.Context, _ string, args ...string) error {
			calls = append(calls, strings.Join(args, " "))

			return nil
		})
	if err != nil {
		t.Fatal(err)
	}

	if strings.Join(calls, "|") != "build //one:one //six:six //two:two" {
		t.Errorf("calls = %v", calls)
	}

	lines := strings.Join(got.Libraries, "\n")
	for _, want := range []string{"one: ", "six: ", "two: ", " proved, unproved modules: extra"} {
		if !strings.Contains(lines, want) {
			t.Errorf("no %q in %s", want, lines)
		}
	}

	for _, want := range []string{"one::shared", "two::shared", "one::extra", `"status":"assumed"`} {
		if !strings.Contains(string(got.Claims), want) {
			t.Errorf("no %q in %s", want, got.Claims)
		}
	}

	failing := func(context.Context, string, ...string) error {
		return fmt.Errorf("%w: ERROR: /x/BUILD:2:1: Checking //two:two failed", claims.ErrBuild)
	}

	_, err = claims.GatherBazel(t.Context(), dir, failing)
	if !errors.Is(err, claims.ErrBuild) || !strings.HasPrefix(err.Error(), "library two: ") {
		t.Errorf("err = %v", err)
	}
}

func TestGatherBazelNamesTheLibraryThatDidNotCompile(t *testing.T) {
	t.Parallel()

	dir := tree(t, threeLibraries(override))

	compiling := func(context.Context, string, ...string) error {
		return fmt.Errorf("%w: %s", claims.ErrBuild, claims.FirstError(
			"ERROR: /x/BUILD:2:1: Compiling Rust rlib two failed: (from target //two:two)\n"+
				"error[E0308]: mismatched types\n"))
	}

	_, err := claims.GatherBazel(t.Context(), dir, compiling)
	if err == nil || !strings.HasPrefix(err.Error(), "library two: ") {
		t.Errorf("err = %v", err)
	}
}

func TestGatherBazelLeavesBazelLinks(t *testing.T) {
	t.Parallel()

	dir := tree(t, threeLibraries(override))
	link := filepath.Join(dir, "bazel-bin")

	err := os.Symlink(t.TempDir(), link)
	if err != nil {
		t.Skip(err)
	}

	_, err = claims.GatherBazel(t.Context(), dir,
		func(context.Context, string, ...string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}

	packed, err := pack.Sources(dir)
	if err != nil {
		t.Fatal(err)
	}

	_, err = os.Lstat(link)
	if err != nil || slices.ContainsFunc(packed, func(file pack.File) bool {
		return strings.HasPrefix(file.Path, "bazel-")
	}) {
		t.Errorf("link: %v, packed %v", err, packed)
	}
}

func TestGatherBazelLeavesHiddenFoldersOut(t *testing.T) {
	t.Parallel()

	files := threeLibraries(override)
	files[".old/BUILD.bazel"] = lib1("hidden")

	got, err := claims.GatherBazel(t.Context(), tree(t, files),
		func(context.Context, string, ...string) error { return nil })
	if err != nil || strings.Contains(string(got.Claims), "hidden") {
		t.Errorf("claims = %s, %v", got.Claims, err)
	}
}

func TestGatherBazelBelowTheWorkspace(t *testing.T) {
	t.Parallel()

	files := map[string]string{moduleBazel: override}
	for name, body := range threeLibraries(override) {
		files["sub/"+name] = body
	}

	delete(files, "sub/MODULE.bazel")

	dir := tree(t, files)

	_, err := claims.GatherBazel(t.Context(), filepath.Join(dir, "sub"),
		func(context.Context, string, ...string) error { return nil })

	want := "move rattlery.json to " + dir
	if !errors.Is(err, claims.ErrBad) || !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v", err)
	}
}

func TestFromSourceClaimsEveryLibrary(t *testing.T) {
	t.Parallel()

	files := threeLibraries(override)
	delete(files, "MODULE.bazel")

	out, err := claims.FromSource(tree(t, files), "sha256:"+strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"one::shared", "two::shared", "six"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("no %q in %s", want, out)
		}
	}
}

func TestGatherBazelInTheRattleModule(t *testing.T) {
	home := tree(t, map[string]string{".rattle/bin/rattle": compiler})
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	got, err := claims.GatherBazel(
		t.Context(),
		tree(t, threeLibraries("module(name = \"rattle\")\n")),
		func(context.Context, string, ...string) error { return nil },
	)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(got.Claims), "sha256:309f3cbb24224271") {
		t.Errorf("claims = %s", got.Claims)
	}
}

func TestGatherBazelNoTests(t *testing.T) {
	t.Parallel()

	dir := workspace(t, strings.Split(buildFile, "rattle_test(\n")[0])

	var calls []string

	_, err := claims.GatherBazel(t.Context(), dir,
		func(_ context.Context, _ string, args ...string) error {
			calls = append(calls, strings.Join(args, " "))

			return nil
		})
	if err != nil || strings.Join(calls, "|") != "build //semver:semver" {
		t.Errorf("calls = %v %v", calls, err)
	}
}

func TestGatherBazelIgnoresSamplesAndNestedModules(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		moduleBazel:                override,
		rattleBinary:               compiler,
		"lib/BUILD.bazel":          lib1("lib"),
		"testdata/bad/BUILD.bazel": "rattle_library(\n    name = \"bad\",\n    proved = False,\n)\n",
		"examples/BUILD.bazel":     lib1("lib"),
		"other/mod/MODULE.bazel":   "module(name = \"other\")\n",
		"other/mod/BUILD.bazel":    lib1("nested"),
	}

	var calls []string

	got, err := claims.GatherBazel(t.Context(), tree(t, files),
		func(_ context.Context, _ string, args ...string) error {
			calls = append(calls, strings.Join(args, " "))

			return nil
		})
	if err != nil || strings.Join(calls, "|") != "build //lib:lib" || got.Libraries != nil {
		t.Errorf("calls = %v, %v", calls, err)
	}
}

func TestGatherBazelNamesTheFoldersOfOneName(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		moduleBazel:     override,
		rattleBinary:    compiler,
		aBuild:          lib1("same"),
		"b/BUILD.bazel": lib1("same"),
	}

	got, err := claims.GatherBazel(t.Context(), tree(t, files),
		func(context.Context, string, ...string) error { return nil })
	why := strings.Join(got.Warnings, " ")

	if err != nil || !strings.Contains(why, "\"a/BUILD.bazel\"") ||
		!strings.Contains(why, "\"b/BUILD.bazel\"") {
		t.Errorf("warnings = %q, %v", why, err)
	}
}

func TestBazelArgsIgnoreRcFiles(t *testing.T) {
	t.Parallel()

	dir := tree(t, map[string]string{
		".bazelrc": "common --registry=https://r.example\ntest --build_tests_only\n",
	})

	got := strings.Join(claims.Args(dir, []string{"test", "//a:a"}), " ")
	if got != "--ignore_all_rc_files test --registry=https://r.example //a:a" {
		t.Errorf("args = %s", got)
	}
}

func TestBazelArgsKeepTheRustChannel(t *testing.T) {
	t.Parallel()

	dir := tree(t, map[string]string{
		".bazelrc": "build --@rules_rust//rust/toolchain/channel=nightly\nbuild --jobs=2\n" +
			"# build --@rules_rust//rust/toolchain/channel=beta\n",
	})

	got := strings.Join(claims.Args(dir, []string{"test", "//a:a"}), " ")
	if got != "--ignore_all_rc_files test --@rules_rust//rust/toolchain/channel=nightly //a:a" {
		t.Errorf("args = %s", got)
	}
}
