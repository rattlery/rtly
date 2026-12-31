package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
)

func cloneFetch(t *testing.T, module string, canPublish bool) string {
	t.Helper()
	put(t, moduleFile, module)

	deps := testEnv(io.Discard)
	deps.canPublish = canPublish

	err := fetchCmd(t.Context(), deps, nil)
	if err == nil {
		t.Fatal("fetched without rtly.lock")
	}

	return err.Error()
}

func TestFetchInACloneSaysHowToBuildIt(t *testing.T) {
	t.Setenv("RATTLE_HOME", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Chdir(t.TempDir())

	foreign := cloneFetch(t, missingFolder, true)
	has(t, foreign, "so there is nothing to fetch",
		"\n  rtly toolchain install --bazelrc user.bazelrc\n  rtly build\n",
		"add it before building")

	put(t, moduleFile, strings.Replace(missingFolder, "../not/here", claims.Link, 1))

	var linked bytes.Buffer

	deps := testEnv(&linked)
	deps.canPublish = true

	err := fetchCmd(t.Context(), deps, nil)
	if err != nil {
		t.Fatal(err)
	}

	has(t, linked.String(), "Nothing to fetch", "rtly build")

	named := appModule + "bazel_dep(name = \"rattle\")\n" +
		"bazel_dep(name = \"rtly_github.com_acme_lib\", version = \"1.0.0\")\n"
	got := cloneFetch(t, named, true)
	has(t, got, "nothing locks", "\n  common --registry=", "\n  rtly build\n")

	put(t, ".bazelrc", strings.Join(bazel.RegistryLines(), "\n")+"\n")

	if got = cloneFetch(t, named, true); strings.Contains(got, "--registry") {
		t.Fatal(got)
	}

	elsewhere := cloneFetch(t, missingFolder, false)
	has(t, elsewhere, needsLinux)

	if strings.Contains(elsewhere, "toolchain install") {
		t.Fatal(elsewhere)
	}

	has(t, cloneFetch(t, appModule, true), "rtly add <github.com/owner/name> brings a package in")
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

func TestNewLinksAnInstalledToolchain(t *testing.T) {
	got := freshMachine(t, compilerHub(t), "avx2")
	installRC(t, got)
	t.Chdir("..")

	for dir, arg := range map[string]string{
		"geometry": "github.com/acme/geometry",
		"my-app":   "my-app",
	} {
		got.out.Reset()

		err := newCmd(got.ctx(), got.deps, []string{arg})
		if err != nil {
			t.Fatal(err)
		}

		has(t, got.out.String(), "  cd "+dir+"\n", "  rtly test\n",
			"several minutes and 17 GB of disk")

		_, err = os.Lstat(filepath.Join(dir, claims.Link))
		if err != nil || strings.Contains(got.out.String(), "rtly toolchain install") ||
			strings.Contains(got.out.String(), "Before building") {
			t.Fatal(err, got.out, got.errs)
		}
	}
}

func TestNewWithoutBazelOrToolchainSaysSo(t *testing.T) {
	got := freshMachine(t, compilerHub(t), "avx2")
	t.Setenv("PATH", "")
	t.Chdir("..")

	err := newCmd(got.ctx(), got.deps, []string{"myapp"})
	if err != nil {
		t.Fatal(err)
	}

	has(t, got.out.String(), "Before building: ", "bazel", "  rtly toolchain install\n")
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
