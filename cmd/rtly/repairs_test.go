package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestALockThatCannotBeUsedNeverStopsPublish(t *testing.T) { //nolint:paralleltest // t.Chdir
	gone := "[[package]]\nname = \"github.com/acme/gone\"\nversion = \"1.0.0\"\nsha256 = \"sha256:" +
		strings.Repeat(
			"a",
			64,
		) + "\"\nindex = 4\ndirect = true\n"

	locks := map[string]string{"gone": gone, "malformed": "<<<<<<< HEAD\n"}
	for name, text := range locks { //nolint:paralleltest // t.Chdir
		t.Run(name, func(t *testing.T) {
			dryProject(t)
			put(t, "rattlery.json", manifestText(t, anyName, anyVersion))
			put(t, "rtly.lock", text)

			code, out, errText := runCLI(t, cmdPublish, flagDryRun)
			if code != exitOK || !strings.Contains(out, "Warning: ") ||
				!strings.Contains(out, "rtly.lock") {
				t.Fatal(code, out, errText)
			}

			_, sent, errText := runCLI(t, cmdPublish)
			if strings.Contains(errText, "lock:") || !strings.Contains(sent, "Warning: ") {
				t.Fatal(sent, errText)
			}
		})
	}
}

func TestALinkOutOfTheProjectIsSaid(t *testing.T) { //nolint:paralleltest // t.Chdir
	const leaves = "is a link that leaves the project"

	oneHub(t)

	path := outside(t)
	put(t, path, "")
	link(t, path, "rtly.toml")

	code, out, errText := runCLI(t, cmdAdd, "github.com/acme/lib")
	if code != exitOK || !strings.Contains(errText, "rtly.toml "+leaves) ||
		!strings.Contains(errText, "thesis.txt") {
		t.Fatal(code, out, errText)
	}

	link(t, filepath.Dir(path), "vendor")

	code, out, errText = runCLI(t, cmdVendor)
	if code != exitOK || !strings.Contains(errText, "vendor/rtly "+leaves) {
		t.Fatal(code, out, errText)
	}
}

func TestALinkedWorkflowIsSaid(t *testing.T) { //nolint:paralleltest // t.Chdir
	hubProject(t)
	link(t, t.TempDir(), ".github")
	git(t, "init", "-q")
	git(t, "config", "remote.origin.url", "https://github.com/acme/gizmos.git")

	code, out, errText := runCLI(
		t,
		cmdInit,
		"--ci",
		"--name",
		"github.com/acme/gizmos",
		"--version",
		ver100,
		"--license",
		"MIT",
	)
	if code != exitOK ||
		!strings.Contains(out, ".github/workflows/rattlery.yml is a link that leaves") {
		t.Fatal(code, out, errText)
	}
}

func TestALinkThatStaysInTheProjectIsNotSaid(t *testing.T) { //nolint:paralleltest // t.Chdir
	oneHub(t)
	put(t, "conf/rtly.toml", "")
	link(t, filepath.Join("conf", "rtly.toml"), "rtly.toml")

	code, out, errText := runCLI(t, cmdAdd, "github.com/acme/lib")
	if code != exitOK || strings.Contains(out+errText, "leaves the project") {
		t.Fatal(code, out, errText)
	}
}

func git(t *testing.T, args ...string) string {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", args...) //nolint:gosec // a test

	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")

	out, err := cmd.Output()
	if err != nil {
		t.Fatal(args, err)
	}

	return strings.TrimSpace(string(out))
}

func TestInitCIRunsNoCommandFromTheGitConfig(t *testing.T) { //nolint:paralleltest // t.Chdir
	hubProject(t)
	git(t, "init", "-q")
	put(t, ".github/workflows/a.yml", "nothing\n")
	git(t, "add", "-A")
	commit := git(t, "commit-tree", "-m", "x", git(t, "write-tree"))
	git(t, "tag", "--no-sign", "v1.1.0", commit)

	blob := git(t, "rev-parse", "v1.1.0:.github/workflows/a.yml")
	object := filepath.Join(".git", "objects", blob[:2], blob[2:])

	err := os.Chmod(object, 0o600)
	if err == nil {
		err = os.Remove(object)
	}

	if err == nil {
		err = os.RemoveAll(".github")
	}

	if err != nil {
		t.Fatal(err)
	}

	for key, value := range map[string]string{
		"core.repositoryformatversion": "1",
		"extensions.partialClone":      "evil",
		"remote.evil.url":              "ssh://x/y",
		"remote.evil.promisor":         "true",
		"core.sshCommand":              "touch pwned.txt #",
		"remote.origin.url":            "https://github.com/acme/gizmos.git",
	} {
		git(t, "config", key, value)
	}

	code, out, errText := runCLI(
		t,
		cmdInit,
		"--ci",
		"--name",
		"github.com/acme/gizmos",
		"--version",
		ver110,
		"--license",
		"MIT",
	)

	_, err = os.Stat("pwned.txt")
	if err == nil || code != exitOK {
		t.Fatal(code, out, errText, err)
	}
}

func TestInfoTakesDependenciesFromTheRegistry(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := oneHub(t)
	served.Package = `{"name":"github.com/acme/lib","versions":[{"version":"1.0.0","size":40000000}]}`
	served.Modules = map[string]string{
		"rtly_github.com_acme_lib/1.0.0/MODULE.bazel": "module(name = \"rtly_github.com_acme_lib\", version = \"1.0.0\")\n" +
			"bazel_dep(name = \"rattle\")\nbazel_dep(name = \"rtly_github.com_acme_base\", version = \"2.0.0\")\n",
	}

	out := mustRun(t, "info", "github.com/acme/lib")
	if !strings.Contains(out, "Dependencies: github.com/acme/base@2.0.0\n") ||
		served.ArchiveHits.Load() != 0 {
		t.Fatal(served.ArchiveHits.Load(), out)
	}
}

func TestInitNamesBothFolders(t *testing.T) {
	t.Chdir(t.TempDir())

	code, _, errText := runCLI(t, cmdInit, "one", "two")
	if code != exitUsage ||
		!strings.Contains(errText, "init takes one folder, not both one and two") {
		t.Fatal(code, errText)
	}
}

func TestInitPointsAPackageNameAtItsFlag(t *testing.T) {
	t.Chdir(t.TempDir())

	for _, args := range [][]string{{sigName}, {sigName, "."}, {".", sigName}} {
		code, _, errText := runCLI(t, append([]string{cmdInit}, args...)...)
		if code != exitUsage || !strings.Contains(errText, "write --name github.com/acme/lib") {
			t.Fatal(args, code, errText)
		}
	}
}

func TestRefusedPublishEndsWithAFix(t *testing.T) {
	t.Chdir(t.TempDir())

	for _, args := range [][]string{
		{cmdPublish},
		{cmdPublish, flagDryRun},
		{cmdPublish, flagArchive, "nope.tar.gz", "--claims", "nope.json"},
	} {
		_, _, errText := runCLI(t, args...)
		lines := strings.Split(strings.TrimRight(errText, "\n"), "\n")

		if !strings.HasPrefix(lines[len(lines)-1], "Fix: ") {
			t.Error(args, errText)
		}
	}
}
