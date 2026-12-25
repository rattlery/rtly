package main

import (
	"os"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

//nolint:paralleltest // t.Chdir
func TestFetchInACloneSaysHowToBuildIt(t *testing.T) {
	for module, want := range map[string]string{
		missingFolder: "run rtly toolchain install --bazelrc user.bazelrc (it writes lines marked # rtly",
		strings.Replace(missingFolder, "../not/here", claims.Link, 1): "run rtly toolchain install, then",
		appModule: noLockHint,
	} {
		t.Chdir(t.TempDir())
		put(t, moduleFile, module)

		code, _, errText := runCLI(t, cmdFetch)
		if code != exitUsage || !strings.Contains(errText, "no rtly.lock in ") {
			t.Fatalf("exit %d: %s", code, errText)
		}

		has(t, errText, want)
	}
}

//nolint:paralleltest // t.Chdir
func TestAClonedProjectIsSentToBazelrc(t *testing.T) {
	got := freshMachine(t, compilerHub(t), "avx2")
	put(t, moduleFile, missingFolder)

	installRC(t, got)
	has(t, got.out.String(), "run rtly toolchain install --bazelrc user.bazelrc", "to undo")

	if strings.Contains(got.out.String(), "change the line") {
		t.Fatal(got.out)
	}

	installRC(t, got, flagBazelrc, "user.bazelrc")
	has(t, got.out.String(),
		"To undo, delete the lines marked # rtly in user.bazelrc and that line in .bazelrc.\n")

	put(t, ".bazelrc", "try-import %workspace%/user.bazelrc\n")

	if notes := overrideNotes("."); len(notes) != 0 {
		t.Fatal(notes)
	}
}

func TestNewNamesTheStepsToTheFirstBuild(t *testing.T) {
	got := freshMachine(t, compilerHub(t), "avx2")
	installRC(t, got)
	t.Chdir("..")

	for dir, args := range map[string]string{
		"geometry": "github.com/acme/geometry",
		"myapp":    "myapp",
	} {
		got.out.Reset()

		err := newCmd(got.ctx(), got.deps, []string{args})
		if err != nil {
			t.Fatal(err)
		}

		has(t, got.out.String(), "  cd "+dir+"\n", "  rtly toolchain install\n",
			"  bazel test //...\n", "15 minutes and 5 GB of disk")

		_, err = os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestDoctorWarnsOnlyAPublisherAboutPublishing(t *testing.T) {
	served := compilerHub(t)
	runHub(t, served)
	t.Setenv("RTLY_FILES", served.Server.URL)
	t.Setenv("PATH", "")
	t.Chdir(t.TempDir())

	_, out, _ := runCLI(t, cmdDoctor)
	has(t, out, "INFO  antt      not on PATH")

	if strings.Contains(out, "WARN  antt") || strings.Contains(out, "WARN  note      publishing") ||
		strings.Contains(out, "WARN  publish") {
		t.Fatal(out)
	}

	_, out, _ = runCLI(t, cmdDoctor, flagPublish)
	has(t, out, "WARN  antt      not on PATH")
}
