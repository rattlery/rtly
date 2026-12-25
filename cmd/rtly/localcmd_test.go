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
