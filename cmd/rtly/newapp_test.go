package main

import (
	"os"
	"strings"
	"testing"
)

func TestNewAppTakesAddAndInit(t *testing.T) { //nolint:paralleltest // t.Chdir
	twoVersions(t)

	out := mustRun(t, cmdNew, "MyApp")
	if !strings.HasSuffix(out, "  cd myapp\n  rtly add github.com/rattlery/json\n") {
		t.Fatal(out)
	}

	for _, name := range []string{
		"MODULE.bazel", "BUILD.bazel", "src/lib.rt", "proofs/Lib.antt",
		".bazelrc", ".bazelignore", ".bazelversion", ".gitignore",
	} {
		_, err := os.Stat("myapp/" + name)
		if err != nil {
			t.Error(err)
		}
	}

	_, err := os.Stat("myapp/rattlery.json")
	if err == nil {
		t.Error("a project that is not published got rattlery.json")
	}

	t.Chdir("myapp")

	if added := mustRun(t, cmdAdd, libName); !strings.Contains(added, "Added "+libName) {
		t.Fatal(added)
	}

	mustRun(t, "init", "--name", "github.com/acme/myapp", "--description", "An app.",
		"--license", "MIT", "--toolchain", "sha256:"+strings.Repeat("a", 64))

	_, err = os.Stat("rattlery.json")
	if err != nil {
		t.Fatal(err)
	}
}

func TestAddSaysOnceThatBuildingNeedsLinux(t *testing.T) { //nolint:paralleltest // t.Chdir
	twoVersions(t)

	first := mustRun(t, cmdAdd, libName)
	if strings.Contains(first, needsLinux) == hostCanPublish() ||
		!strings.Contains(
			first,
			"rtly.toml and rtly.lock",
		) || !strings.Contains(first, "rtly new <name>") {
		t.Fatal(first)
	}

	if again := mustRun(t, cmdAdd, libName); strings.Contains(again, needsLinux) {
		t.Fatal(again)
	}
}

func TestNewPackageNamesRattleWithoutALocalPath(t *testing.T) { //nolint:paralleltest // t.Chdir
	t.Chdir(t.TempDir())
	mustRun(t, cmdNew, "github.com/acme/widgets")

	const line = `local_path_override(module_name = "rattle", path = ".rtly/rattle")`
	if got := readText(t, "widgets/MODULE.bazel"); !strings.Contains(got, line) {
		t.Fatal(got)
	}
}
