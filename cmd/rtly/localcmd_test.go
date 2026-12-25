package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const spaced = "a b"

func TestNewBinMakesAProgramAndRunStartsIt(t *testing.T) {
	bench, ctx := installSetup(t, "")

	var started []string

	ctx = context.WithValue(ctx, launchKey{}, func(path string, args, _ []string) error {
		started = append([]string{path}, args...)

		return nil
	})

	rtlyIn(ctx, t, exitOK, cmdNew, "myapp", flagBin)

	for name, want := range map[string]string{buildBazel: "rattle_binary", "src/main.rt": "ensures"} {
		has(t, readText(t, filepath.Join("myapp", name)), want)
	}

	_, err := os.Stat(filepath.Join("myapp", srcLib))
	if err == nil {
		t.Fatal("a program got a library")
	}

	t.Chdir("myapp")

	fake := fakeOf(ctx, t)
	fake.query = fakeOf(labelled(ctx, t, nil, "//:myapp"), t).query
	ctx = context.WithValue(ctx, builderKey{}, fake)

	said := rtlyIn(ctx, t, exitOK, cmdRun, dashes, spaced)
	if strings.Count(said, firstBuild) != 1 {
		t.Fatal(said)
	}

	if len(bench.built) != 1 || !strings.HasSuffix(bench.built[0], "//:myapp") ||
		len(started) != 3 || !slices.Equal(started[1:], []string{"myapp", spaced}) {
		t.Fatal(bench.built, started, said)
	}

	has(t, rtlyIn(ctx, t, exitOK, cmdBuild), "Built ")

	for _, args := range [][]string{{"world"}, {"my-name"}, {"a", "b-c", "d"}} {
		rtlyIn(ctx, t, exitOK, append([]string{cmdRun, dashes}, args...)...)

		if !slices.Equal(started[2:], args) {
			t.Fatal(started)
		}
	}
}

func TestRunInAProjectNamesWhatToDo(t *testing.T) {
	_, ctx := installSetup(t, "")

	has(t, rtlyIn(ctx, t, exitUsage, cmdRun), "rtly new <name> --bin")

	rtlyIn(ctx, t, exitOK, cmdNew, "mylib")

	two := context.WithValue(
		ctx,
		builderKey{},
		fakeOf(labelled(ctx, t, nil, "//:one", "//:two"), t),
	)
	has(t, rtlyIn(two, t, exitUsage, cmdRun, "./mylib"), "several programs: one, two")
	has(t, rtlyIn(ctx, t, exitRefused, cmdRun, "mylib"), "no program")

	tests := fakeOf(ctx, t)
	tests.query = func(context.Context, string, ...string) ([]byte, error) {
		return []byte(`{"rule":{"name":"//:t_harness","ruleClass":"rattle_binary"}}` + "\n" +
			`{"rule":{"name":"//:t","ruleClass":"_crate_test","ruleInput":["//:t_harness"]}}`), nil
	}
	has(t, rtlyIn(context.WithValue(ctx, builderKey{}, tests), t, exitRefused, cmdRun, "mylib"),
		"no program")

	rtlyIn(ctx, t, exitOK, cmdNew, "my-app", flagBin)
	has(t, readText(t, filepath.Join("my-app", buildBazel)), `name = "my_app"`)
	has(t, rtlyIn(ctx, t, exitUsage, cmdNew, "github.com/acme/tool", flagBin), "plain name")

	for name, fault := range map[string]string{
		"my app": "a space", "1app": "a digit", "a.b": "letters a to z", "acme/app": "no slash", "./app": "a slash",
	} {
		has(t, rtlyIn(ctx, t, exitUsage, cmdNew, name), fault)
	}

	rtlyIn(ctx, t, exitOK, cmdNew, "my-lib")
	has(t, readText(t, filepath.Join("my-lib", buildBazel)), `crate = ":my_lib"`)

	err := os.Mkdir("plain", 0o750)
	if err != nil {
		t.Fatal(err)
	}

	has(t, rtlyIn(ctx, t, exitUsage, cmdRun, "plain"), "no project in plain")

	t.Chdir("mylib")
	has(t, rtlyIn(ctx, t, exitOK, cmdNew, "inner", flagBin), "inside the project")
}

const otherName = "other"

func TestRunAndBuildTakeTheProgramsOfTheFolder(t *testing.T) {
	_, ctx := installSetup(t, "")
	rtlyIn(ctx, t, exitOK, cmdNew, appDir, flagBin)
	t.Chdir(appDir)

	for _, dir := range []string{"tools/other/sub", "examples/myapp", "src"} {
		err := os.MkdirAll(dir, 0o750)
		if err != nil {
			t.Fatal(err)
		}
	}

	put(t, "tools/other/BUILD", "")
	put(t, "examples/myapp/BUILD.bazel", "")

	outputs := func(root string) {
		for _, path := range []string{appDir, "tools/other/other", "examples/myapp/myapp"} {
			put(t, filepath.Join(root, "bazel-bin", path), "built")
		}
	}
	all := labelled(ctx, t, outputs, "//:app", "//tools/other:other", "//examples/myapp:myapp")
	built := func(out string, want ...string) {
		t.Helper()

		for _, name := range []string{appDir, otherName, ownApp} {
			dir := map[string]string{appDir: "", otherName: "tools/other", ownApp: "examples/myapp"}[name]
			listed := strings.Contains(out, filepath.Join("bazel-bin", dir, name))

			if listed != slices.Contains(want, name) {
				t.Error(name, out)
			}
		}
	}

	built(rtlyIn(all, t, exitOK, cmdBuild, "examples/myapp"), "myapp")
	built(rtlyIn(all, t, exitOK, cmdBuild, "tools"), "other")
	built(rtlyIn(all, t, exitOK, cmdBuild, "tools/other/sub"), "other")
	built(rtlyIn(all, t, exitOK, cmdBuild), "app", "other")

	out := rtlyIn(all, t, exitOK, cmdBuild, "src")
	has(t, out, "src has no program of its own, so this takes the programs of the whole project")
	built(out, "app", "other")

	t.Chdir("src")

	out = rtlyIn(all, t, exitOK, cmdBuild)
	if strings.Contains(out, "no program of its own") {
		t.Error(out)
	}

	t.Chdir("../tools/other")
	built(rtlyIn(all, t, exitOK, cmdBuild), "other")

	two := labelled(ctx, t, nil, "//:app", "//tools/other:one", "//tools/other:two")
	has(t, rtlyIn(two, t, exitUsage, cmdRun), "tools/other has several programs: one, two.")
	t.Chdir("../..")
	has(t, rtlyIn(two, t, exitUsage, cmdRun, "tools"), "tools has several programs: one, two.")
}

func TestNewSetsUpTheSharedCache(t *testing.T) { //nolint:paralleltest // t.Chdir
	_, ctx := installSetup(t, "")

	const line = "try-import %workspace%/.rtly/bazelrc"

	for _, args := range [][]string{{cmdNew, "mylib"}, {cmdNew, "github.com/acme/other"}, {cmdNew, "mybin", flagBin}} {
		rtlyIn(ctx, t, exitOK, args...)

		dir := args[1][strings.LastIndex(args[1], "/")+1:]
		has(t, readText(t, filepath.Join(dir, ".bazelrc")), line)
		has(t, readText(t, filepath.Join(dir, ".rtly", "bazelrc")), "--disk_cache")
	}
}
