package main

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
)

const (
	noLicenceFile = "there is no LICENSE file"
	noOrigin      = "there is no origin remote"
)

func TestDryRunWarnsWithoutALicenceFileOrARemote(t *testing.T) {
	t.Chdir(t.TempDir())
	put(t, "src/lib.rt", "x\n")
	mustRun(t, "init", "--name", "github.com/acme/lib", "--description", "A library",
		"--license", "MIT", "--toolchain", "sha256:"+strings.Repeat("a", 64))

	code, out, errText := runCLI(t, cmdPublish, flagDryRun)
	if !strings.Contains(out+errText, noLicenceFile) || !strings.Contains(out+errText, noOrigin) ||
		!strings.Contains(out, "Dry run: nothing was sent.") || code != exitOK {
		t.Fatal(code, out, errText)
	}

	put(t, "LICENSE", "MIT License\n")
	git(t, "init", "-q")
	git(t, "remote", "add", "origin", "https://github.com/acme/lib.git")

	_, out, errText = runCLI(t, cmdPublish, flagDryRun)
	if strings.Contains(out+errText, noLicenceFile) || strings.Contains(out+errText, noOrigin) {
		t.Fatal(out, errText)
	}
}

func TestRemoveKeepsTheRegistriesThatNewWrote(t *testing.T) {
	t.Chdir(t.TempDir())

	written := "try-import %workspace%/.rtly/bazelrc\r\n" + strings.ReplaceAll(
		bazel.TestOutput+strings.Join(bazel.RegistryLines(), "\n")+"\n", "\n", "\r\n")
	put(t, bazelRC, written)

	err := dropEmptyRegistries()
	if err != nil || readText(t, bazelRC) != written {
		t.Fatalf("%v %q", err, readText(t, bazelRC))
	}
}
