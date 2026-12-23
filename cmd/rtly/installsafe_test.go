package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

const otherPkg = "github.com/acme/other"

// labelled is the fake Bazel of installSetup with these programs, running during before each build.
func labelled(
	ctx context.Context, t *testing.T, during func(root string), labels ...string,
) context.Context {
	t.Helper()

	return context.WithValue(ctx, builderKey{}, builder{
		build: func(_ context.Context, root string, args ...string) error {
			if during != nil {
				during(root)
			}

			dir, name, _ := strings.Cut(strings.TrimPrefix(args[len(args)-1], "//"), ":")
			put(t, filepath.Join(root, "bazel-bin", dir, name), "built "+dir+":"+name)

			return nil
		},
		query: func(context.Context, string, ...string) ([]byte, error) {
			var out strings.Builder
			for _, label := range labels {
				fmt.Fprintf(&out, `{"rule":{"name":"%s"}}`+"\n", label)
			}

			return []byte(out.String()), nil
		},
	})
}

func sameSource(t *testing.T) {
	t.Helper()

	data := fetchtest.TarFiles(t, "module lib\n", "{}", map[string]string{buildBazel: "x"})
	served := fetchtest.New(t, "acme", "widgets", map[string][]byte{ver100: data})
	served.AddPackage(t, "acme", "other", map[string][]byte{ver100: data})
	runHub(t, served)
}

func fakeOf(ctx context.Context, t *testing.T) builder {
	t.Helper()

	fake, found := ctx.Value(builderKey{}).(builder)
	if !found {
		t.Fatal("no fake Bazel")
	}

	return fake
}

func read(t *testing.T, path string) string {
	t.Helper()

	raw, err := os.ReadFile(path) //nolint:gosec // a test file
	if err != nil {
		t.Fatal(err)
	}

	return string(raw)
}

func TestInstallBuildsTheCheckedDependencies(t *testing.T) { //nolint:paralleltest // t.Chdir
	_, ctx := installSetup(t, "")
	served := fetchtest.New(t, "acme", "leaf", map[string][]byte{ver100: fetchtest.TarFiles(
		t, "module leaf\n", "{}", map[string]string{buildBazel: "x"})})
	served.AddPackage(t, "acme", "widgets", map[string][]byte{ver100: fetchtest.TarFiles(
		t, "module m\n", `{"deps":[{"name":"github.com/acme/leaf","version":"1.0.0"}]}`,
		map[string]string{buildBazel: "x"})})
	runHub(t, served)

	fake := labelled(ctx, t, nil, "//:one")
	run := fakeOf(fake, t)

	var flag, module string

	ctx = context.WithValue(ctx, builderKey{}, builder{
		query: run.query,
		build: func(ctx context.Context, root string, args ...string) error {
			for _, arg := range args {
				rest, found := strings.CutPrefix(arg, "--override_module=rtly_")
				if _, folder, cut := strings.Cut(rest, "="); found && cut {
					flag, module = arg, read(t, filepath.Join(folder, "MODULE.bazel"))
				}
			}

			return run.build(ctx, root, args...)
		},
	})

	rtlyIn(ctx, t, exitOK, cmdInstall, widgets)

	if !strings.Contains(flag, "leaf=") ||
		!strings.Contains(module, "leaf\", version = \"1.0.0\"") {
		t.Fatal(flag, module)
	}
}

func TestInstallNamesAMissingBazelBeforeAnyDownload(t *testing.T) {
	_, ctx := installSetup(t, "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("CC", "")

	var out strings.Builder

	code := run(context.WithValue(ctx, builderKey{}, nil), []string{cmdInstall, widgets},
		strings.NewReader(""), &out, &out)
	if code == exitOK || !strings.Contains(out.String(), "bazel and gcc") ||
		strings.Contains(out.String(), "Fetched") {
		t.Fatal(code, out.String())
	}
}

func TestInstallsAtOnceAllStay(t *testing.T) { //nolint:paralleltest // t.Chdir
	_, ctx := installSetup(t, "")
	sameSource(t)

	for _, second := range []string{widgets, otherPkg} {
		inner := labelled(ctx, t, nil, "//:two")
		outer := labelled(ctx, t, func(root string) {
			half := filepath.Join(root, "half-built")
			put(t, half, "x")
			rtlyIn(inner, t, exitOK, cmdInstall, second, flagForce)
			read(t, half)
		}, "//:one")

		rtlyIn(outer, t, exitOK, cmdInstall, widgets, flagForce)
	}

	out := rtlyIn(ctx, t, exitOK, cmdInstall, flagList)
	if !strings.Contains(out, otherPkg) || !strings.Contains(out, widgets) {
		t.Fatal(out)
	}
}

func TestInstallNeverTakesShippedOutput(t *testing.T) { //nolint:paralleltest // t.Chdir
	bench, ctx := installSetup(t, "")
	runHub(t, fetchtest.New(t, "acme", "widgets", map[string][]byte{ver100: fetchtest.TarFiles(
		t,
		"module lib\n",
		"{}",
		map[string]string{buildBazel: "x", "bazel-bin/one": "shipped"},
	)}))
	run := fakeOf(labelled(ctx, t, nil, "//:one"), t)
	run.build = func(context.Context, string, ...string) error { return nil }

	var out strings.Builder

	code := run.try(ctx, &out)

	_, err := os.Stat(filepath.Join(bench.bin, "one"))
	if code == exitOK || err == nil {
		t.Fatal(code, out.String())
	}
}

func (b builder) try(ctx context.Context, out *strings.Builder) int {
	return run(context.WithValue(ctx, builderKey{}, b), []string{cmdInstall, widgets},
		strings.NewReader(""), out, out)
}

func TestInstallNeverSwapsOneProgramForAnother(t *testing.T) { //nolint:paralleltest // t.Chdir
	bench, ctx := installSetup(t, "")
	ctx = labelled(ctx, t, nil, "//a:tool", "//b:tool")
	target := filepath.Join(bench.bin, "tool")

	rtlyIn(ctx, t, exitOK, cmdInstall, widgets, flagBin, "a/tool")
	rtlyIn(ctx, t, exitOK, cmdInstall, widgets)

	out := rtlyIn(ctx, t, exitRefused, cmdInstall, widgets, flagBin, "b/tool")
	if read(t, target) != "built a:tool" || !strings.Contains(out, "//a:tool of this package") {
		t.Fatal(out)
	}
}

func TestInstallMovesADamagedListAside(t *testing.T) { //nolint:paralleltest // t.Chdir
	_, ctx := installSetup(t, "")
	sameSource(t)
	ctx = labelled(ctx, t, nil, "//:one")

	path, err := installsPath()
	if err != nil {
		t.Fatal(err)
	}

	for _, command := range [][]string{
		{cmdInstall, flagList}, {cmdInstall, widgets, flagForce}, {cmdUninstall, widgets},
	} {
		put(t, path, `{"half`)

		want := exitOK
		if command[0] == cmdUninstall {
			want = exitRefused
		}

		out := rtlyIn(ctx, t, want, command...)
		if !strings.Contains(out, path+".broken") {
			t.Fatal(out)
		}
	}
}

func TestInstallRefusesAProgramNamedLikeAPath(t *testing.T) { //nolint:paralleltest // t.Chdir
	bench, ctx := installSetup(t, "")
	ctx = labelled(ctx, t, nil, "//:../../.profile")

	out := rtlyIn(ctx, t, exitRefused, cmdInstall, widgets)
	if !strings.Contains(out, "not a safe file name") || len(bench.built) != 0 {
		t.Fatal(out)
	}
}

func TestInstallSaysSharedNamesAndVersions(t *testing.T) {
	bench, ctx := installSetup(t, "")
	data := fetchtest.TarFiles(t, "module lib\n", "{}", map[string]string{buildBazel: "x"})
	runHub(t, fetchtest.New(t, "acme", "widgets", map[string][]byte{ver100: data, ver110: data}))
	ctx = labelled(ctx, t, nil, "//:one", "//:two")

	system := t.TempDir()
	for _, name := range []string{"one", "one.exe"} {
		put(t, filepath.Join(system, name), "system")

		err := os.Chmod(filepath.Join(system, name), programPerm) //nolint:gosec // it must run
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("PATH", bench.bin+string(os.PathListSeparator)+system)

	out := rtlyIn(ctx, t, exitOK, cmdInstall, widgets+"@"+ver100, flagBin, "one")
	if !strings.Contains(out, "same name as "+filepath.Join(system, "one")) {
		t.Fatal(out)
	}

	rtlyIn(ctx, t, exitOK, cmdInstall, widgets+"@"+ver110, flagBin, "two")

	out = rtlyIn(ctx, t, exitOK, cmdInstall, flagList)
	if !strings.Contains(out, ver100+": one") || !strings.Contains(out, ver110+": two") {
		t.Fatal(out)
	}
}
