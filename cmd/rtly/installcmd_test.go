package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

var (
	named  = regexp.MustCompile(`name = "(\w+)"`)
	tested = regexp.MustCompile(`rattle_test\(name = "(\w+)"\)`)
)

type installBench struct {
	bin   string
	built []string
}

const goarchAMD64 = "amd64"

func installSetup(t *testing.T, build string) (*installBench, context.Context) {
	t.Helper()

	data := fetchtest.TarFiles(
		t,
		"module lib\n",
		"name = \"x\"\n",
		map[string]string{buildBazel: build},
	)
	runHub(t, fetchtest.New(t, "acme", "widgets", map[string][]byte{ver100: data}))

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "config"))
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "cache"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("RTLY_INSTALL", "")

	rattle := filepath.Join(home, "rattlehome")
	put(t, filepath.Join(rattle, "rattle", "MODULE.bazel"), "module(name = \"rattle\")\n")
	put(t, filepath.Join(rattle, "rattle", "build", "rattle"), "rattle")
	t.Setenv("RATTLE_HOME", rattle)

	cpu := filepath.Join(home, "cpuinfo")
	put(t, cpu, "flags : avx2\n")
	t.Chdir(home)

	bench := &installBench{bin: filepath.Join(home, ".local", "bin"), built: nil}
	fake := builder{
		build: func(_ context.Context, root string, args ...string) error {
			bench.built = append(bench.built, strings.Join(args, " "))
			_, name, _ := strings.Cut(args[len(args)-1], ":")
			put(t, filepath.Join(root, "bazel-bin", name), "program "+name)

			return nil
		},
		query: func(_ context.Context, root string, args ...string) ([]byte, error) {
			if out, asked := outputsAsked(root, args); asked {
				return out, nil
			}

			var out strings.Builder

			for _, test := range tested.FindAllStringSubmatch(build, -1) {
				fmt.Fprintf(&out, `{"rule":{"name":"//:%[1]s","ruleClass":"_crate_test",`+
					`"ruleInput":["//:%[1]s_harness"]}}`+"\n{\"rule\":{\"name\":\"//:%[1]s_harness\"}}\n", test[1])
			}

			for _, match := range named.FindAllStringSubmatch(tested.ReplaceAllString(build, ""), -1) {
				fmt.Fprintf(&out, `{"rule":{"name":"//:%s"}}`+"\n", match[1])
			}

			return []byte(out.String()), nil
		},
	}
	ctx := context.WithValue(context.Background(), machineKey{},
		machine{goos: goosLinux, goarch: goarchAMD64, cpuinfo: cpu, meminfo: ""})

	return bench, context.WithValue(ctx, builderKey{}, fake)
}

func rtlyIn(ctx context.Context, t *testing.T, want int, args ...string) string {
	t.Helper()

	var out strings.Builder

	code := run(ctx, args, strings.NewReader(""), &out, &out)
	if code != want {
		t.Fatal(code, out.String())
	}

	return out.String()
}

func TestInstallUpdateListUninstall(t *testing.T) { //nolint:paralleltest // t.Chdir
	bench, ctx := installSetup(t, "rattle_binary(\n    name = \"hello\",\n    deps = [],\n)\n")
	target := filepath.Join(bench.bin, "hello")

	for range 2 {
		out := rtlyIn(ctx, t, exitOK, cmdInstall, widgets)
		if !strings.Contains(out, target) {
			t.Fatal(out)
		}
	}

	if len(bench.built) != 2 ||
		!strings.HasPrefix(bench.built[0], "build --override_module=rattle=") {
		t.Fatal(bench.built)
	}

	out := rtlyIn(ctx, t, exitOK, cmdInstall, flagList)
	if !strings.Contains(out, widgets+" "+ver100) {
		t.Fatal(out)
	}

	rtlyIn(ctx, t, exitOK, cmdUninstall, "widgets")

	_, err := os.Stat(target)
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestInstallLeavesAForeignFileWithoutForce(t *testing.T) { //nolint:paralleltest // t.Chdir
	bench, ctx := installSetup(t, "rattle_binary(name = \"hello\")\n")
	target := filepath.Join(bench.bin, "hello")
	put(t, target, mine)

	out := rtlyIn(ctx, t, exitRefused, cmdInstall, widgets)
	if !strings.Contains(out, flagForce) || len(bench.built) != 0 {
		t.Fatal(out)
	}

	untouched(t, target)

	out = rtlyIn(ctx, t, exitOK, cmdInstall, widgets, flagForce)
	if !strings.Contains(out, "replacing") {
		t.Fatal(out)
	}

	put(t, target, mine)

	out = rtlyIn(ctx, t, exitOK, cmdUninstall, widgets)
	if !strings.Contains(out, "kept") {
		t.Fatal(out)
	}

	untouched(t, target)
}

func TestInstallAsksWhichProgram(t *testing.T) { //nolint:paralleltest // t.Chdir
	bench, ctx := installSetup(t, "rattle_binary(name = \"one\")\nrattle_binary(name = \"two\")\n")

	out := rtlyIn(ctx, t, exitUsage, cmdInstall, widgets)
	if !strings.Contains(out, "one, two") {
		t.Fatal(out)
	}

	other := t.TempDir()
	out = rtlyIn(ctx, t, exitOK, cmdInstall, flagTo, other, widgets, flagBin, "two")

	_, err := os.Stat(filepath.Join(other, "two"))
	if err != nil || len(bench.built) != 1 {
		t.Fatal(err, out)
	}
}

func TestInstallTakesNoTestHarnessForAProgram(t *testing.T) { //nolint:paralleltest // t.Chdir
	bench, ctx := installSetup(t, oneProgram+"rattle_test(name = \"unit\")\n")

	out := rtlyIn(ctx, t, exitOK, cmdInstall, widgets)

	_, err := os.Stat(filepath.Join(bench.bin, "hello"))
	if err != nil || len(bench.built) != 1 {
		t.Fatal(err, out)
	}
}

func TestUninstallSaysWhatIsNotInstalled(t *testing.T) { //nolint:paralleltest // t.Chdir
	_, ctx := installSetup(t, "")

	out := rtlyIn(ctx, t, exitRefused, cmdUninstall, widgets)
	if !strings.Contains(out, "has not installed \""+widgets+"\"") {
		t.Fatal(out)
	}
}

func TestInstallSaysWhereItWorks(t *testing.T) { //nolint:paralleltest // t.Chdir
	_, ctx := installSetup(t, "")
	ctx = context.WithValue(
		ctx,
		machineKey{},
		machine{goos: osWindows, goarch: "arm64", cpuinfo: "", meminfo: ""},
	)

	out := rtlyIn(ctx, t, exitUnsupported, cmdInstall, widgets)
	if !strings.Contains(out, "in WSL 2, a Linux VM or a CI job") {
		t.Fatal(out)
	}
}
