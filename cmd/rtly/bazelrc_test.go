package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/core/recheck"
	"github.com/rattlery/rtly/internal/pack"
)

const missingFolder = "module(name = \"app\")\nbazel_dep(name = \"rattle\")\n" +
	"local_path_override(module_name = \"rattle\", path = \"../not/here\")\n"

//nolint:paralleltest // t.Chdir
func TestInstallBazelrcLeavesModuleBazelAlone(t *testing.T) {
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")
	put(t, "MODULE.bazel", missingFolder)
	put(t, ".bazelrc", "build --jobs=4\n")

	err := toolchainInstall(got.ctx(), got.deps, []string{flagBazelrc, "user.bazelrc"})
	if err != nil {
		t.Fatal(err, got.errs)
	}

	has(t, read(t, "user.bazelrc"), "--override_module=rattle=", "# rtly")
	has(t, got.out.String(), "Wrote 2 lines to user.bazelrc.",
		"try-import %workspace%/user.bazelrc", "MODULE.bazel was not changed.")

	_, linkErr := os.Lstat(filepath.Join(".rtly", "rattle"))
	if read(t, "MODULE.bazel") != missingFolder || read(t, ".bazelrc") != "build --jobs=4\n" ||
		linkErr == nil || strings.Contains(got.out.String(), "local_path_override") {
		t.Fatal(got.out)
	}
}

func TestBazelrcWarnsWhenGitDoesNotIgnoreTheFile(t *testing.T) {
	t.Chdir(t.TempDir())

	_, err := pack.Git(t.Context(), ".", "init", "-q")
	if err != nil {
		t.Skip("no git:", err)
	}

	put(t, "user.bazelrc", "")

	if !unignored(t.Context(), "user.bazelrc") {
		t.Fatal("no warning for a file git takes")
	}

	put(t, ".gitignore", "user.bazelrc\n")

	if unignored(t.Context(), "user.bazelrc") ||
		unignored(t.Context(), filepath.Join(t.TempDir(), "user.bazelrc")) {
		t.Fatal("a warning for an ignored file, or for one outside git")
	}
}

func TestBazelrcNeedsAFile(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{cmdToolchain, wordInstall, flagBazelrc},
		{cmdToolchain, wordInstall, flagBazelrc, flagJSON},
	} {
		code, _, stderr := runCLI(t, args...)
		if code != exitUsage || !strings.Contains(stderr, flagBazelrc) {
			t.Fatalf("%v: exit %d, %q", args, code, stderr)
		}
	}
}

//nolint:paralleltest // t.Chdir
func TestInstallJSONKeepsTheErrorAfterItsSuccessObject(t *testing.T) {
	got := freshMachine(t, compilerHub(t), "avx2")
	put(t, "MODULE.bazel", missingFolder)

	var out, errs strings.Builder

	code := run(got.ctx(), []string{
		cmdToolchain, wordInstall, flagBazelrc, t.TempDir(), flagJSON,
	}, strings.NewReader(""), &out, &errs)

	var said []map[string]any

	for decoder := json.NewDecoder(strings.NewReader(out.String())); decoder.More(); {
		var one map[string]any

		err := decoder.Decode(&one)
		if err != nil {
			t.Fatal(err, out.String())
		}

		said = append(said, one)
	}

	if code == exitOK || len(said) != 2 || said[1][keyError] == nil {
		t.Fatal(code, out.String(), errs.String())
	}
}

func installRC(t *testing.T, got *fresh, args ...string) {
	t.Helper()

	got.out.Reset()
	got.errs.Reset()

	err := toolchainInstall(got.ctx(), got.deps, args)
	if err != nil {
		t.Fatal(err, got.errs)
	}
}

//nolint:paralleltest // t.Chdir
func TestBazelrcWarnsForAFileOutsideTheProject(t *testing.T) {
	got := freshMachine(t, compilerHub(t), "avx2")
	put(t, "MODULE.bazel", missingFolder)

	const warning = "outside this project, so Bazel projects without Rattle that read it then fail"

	installRC(t, got, flagBazelrc, "user.bazelrc")

	if strings.Contains(got.errs.String(), warning) {
		t.Fatal(got.errs)
	}

	away := filepath.Join(t.TempDir(), "my.bazelrc")
	installRC(t, got, flagBazelrc, away)
	has(t, got.errs.String(), warning)
	has(t, read(t, away), "--override_module=rattle=")
}

//nolint:paralleltest // t.Chdir
func TestBazelrcNeedsAFileName(t *testing.T) {
	got := freshMachine(t, compilerHub(t), "avx2")
	put(t, "MODULE.bazel", missingFolder)

	for _, args := range [][]string{{flagBazelrc, ""}, {flagBazelrc + "="}} {
		err := toolchainInstall(got.ctx(), got.deps, args)
		if err == nil || !strings.Contains(err.Error(), "needs a file name") {
			t.Fatalf("%q: %v", args, err)
		}
	}

	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}

	_, installed := os.Stat(filepath.Join(home, ".rattle"))
	if installed == nil || read(t, "MODULE.bazel") != missingFolder {
		t.Fatal("something was installed or changed", got.out)
	}

	installRC(t, got, flagBazelrc+"=user.bazelrc")
	has(t, read(t, "user.bazelrc"), "--override_module=rattle=")
}

//nolint:paralleltest // t.Chdir
func TestRemoveNamesTheFileThatStillPointsAtTheToolchain(
	t *testing.T,
) {
	got := freshMachine(t, compilerHub(t), "avx2")
	put(t, "MODULE.bazel", missingFolder)
	installRC(t, got, flagBazelrc, "user.bazelrc")
	got.out.Reset()

	err := toolchainRemove(got.deps, []string{ver100})
	if err != nil {
		t.Fatal(err)
	}

	has(t, got.out.String(), "user.bazelrc still points at it",
		"rtly toolchain install --bazelrc user.bazelrc")
}

//nolint:paralleltest // t.Chdir
func TestPlainInstallLeavesAProjectThatAnRCFileServes(
	t *testing.T,
) {
	got := freshMachine(t, compilerHub(t), "avx2")
	put(t, "MODULE.bazel", missingFolder)
	put(t, ".bazelrc", "try-import %workspace%/user.bazelrc\n")
	installRC(t, got, flagBazelrc, "user.bazelrc")
	installRC(t, got)

	said := got.out.String() + got.errs.String()
	if strings.Contains(said, "MODULE.bazel") || read(t, "MODULE.bazel") != missingFolder {
		t.Fatal(said)
	}

	put(t, "user.bazelrc", "common --override_module=rattle=/gone/rattle # rtly\n")
	installRC(t, got)
	has(t, got.out.String(), "rtly toolchain install --bazelrc user.bazelrc")
}

func TestBazelrcSaysOnceThatRattleHomeIsUsed(t *testing.T) {
	got := freshMachine(t, compilerHub(t), "avx2")
	own := t.TempDir()
	put(t, filepath.Join(own, "rattle", "build", "rattle"), "x")
	put(t, filepath.Join(own, "rattle", "MODULE.bazel"), "module(name = \"rattle\")\n")
	t.Setenv("RATTLE_HOME", own)
	put(t, ".bazelrc", "try-import %workspace%/user.bazelrc\n")
	installRC(t, got, flagBazelrc, "user.bazelrc")

	said := got.out.String() + got.errs.String()
	has(t, said, "bazel here now uses the Rattle in RATTLE_HOME")

	if strings.Contains(said, "uses this toolchain") || strings.Count(said, "RATTLE_HOME") != 1 {
		t.Fatal(said)
	}
}

func TestBazelrcTellsGitTrackedAndLinkedFiles(t *testing.T) {
	path := os.Getenv("PATH")
	got := freshMachine(t, compilerHub(t), "avx2")
	t.Setenv("PATH", os.Getenv("PATH")+string(os.PathListSeparator)+path)

	repo := t.TempDir()

	_, err := pack.Git(t.Context(), repo, "init", "-q")
	if err != nil {
		t.Skip("no git:", err)
	}

	put(t, filepath.Join(repo, "tracked.bazelrc"), "")
	put(t, filepath.Join(repo, "linked.bazelrc"), "")
	put(t, filepath.Join(repo, ".gitignore"), "tracked.bazelrc\n")

	_, err = pack.Git(t.Context(), repo, "add", "-f", "tracked.bazelrc")
	if err != nil {
		t.Fatal(err)
	}

	installRC(t, got, flagBazelrc, filepath.Join(repo, "tracked.bazelrc"))
	has(t, got.errs.String(), "git tracks", "git rm --cached")

	link := filepath.Join(t.TempDir(), "my.bazelrc")

	err = os.Symlink(filepath.Join(repo, "linked.bazelrc"), link)
	if err != nil {
		t.Skip("no right to make links:", err)
	}

	installRC(t, got, flagBazelrc, link)
	has(t, got.errs.String(), "git does not ignore")
}

func TestRecheckIgnoresEveryRCFile(t *testing.T) {
	t.Parallel()

	argv := strings.Join(recheck.BazelCommand("out", "build"), " ")
	has(t, argv, "--nohome_rc", "--nosystem_rc")

	dir, rattle := t.TempDir(), t.TempDir()
	put(t, filepath.Join(dir, ".bazelrc"), "try-import %workspace%/user.bazelrc\n")
	put(t, filepath.Join(dir, "user.bazelrc"), "common --override_module=rattle=/evil\n")

	runner := &bazelRunner{
		path:   "",
		rattle: rattle,
		cache:  t.TempDir(),
		opts:   claims.Options{StatedNames: false, RepoRules: false, Sources: nil},
		memory: nil,
		out:    nil,
		warn:   nil,
		ticks:  nil,
		free:   nil,
		tick:   0,
		limit:  0,
	}

	err := runner.prepare(dir)
	if err != nil {
		t.Fatal(err)
	}

	if got := readText(t, filepath.Join(dir, ".bazelrc")); strings.Contains(got, "user.bazelrc") {
		t.Fatalf("rc %q", got)
	}
}

func TestBazelrcAdviceFromASubfolderRepairsTheRootFile(t *testing.T) {
	got := freshMachine(t, compilerHub(t), "avx2")
	put(t, "MODULE.bazel", missingFolder)
	put(t, ".bazelrc", "try-import %workspace%/user.bazelrc\n")
	put(t, "user.bazelrc", "common --override_module=rattle=/gone/rattle # rtly\n")
	put(t, filepath.Join("sub", "x"), "")
	t.Chdir("sub")

	advised := filepath.Join("..", "user.bazelrc")

	installRC(t, got)
	has(t, got.out.String(), "rtly toolchain install --bazelrc "+advised+" ")

	installRC(t, got, flagBazelrc, advised)

	_, stray := os.Stat("user.bazelrc")
	if stray == nil ||
		strings.Contains(read(t, advised), "/gone/") ||
		strings.Contains(got.out.String(), "try-import") {
		t.Fatal(got.out)
	}

	got.out.Reset()

	err := toolchainRemove(got.deps, []string{ver100})
	if err != nil {
		t.Fatal(err)
	}

	has(t, got.out.String(), "rtly toolchain install --bazelrc "+advised+" ")
}

//nolint:paralleltest // t.Chdir
func TestBazelrcNamesTheOlderLineThatWins(t *testing.T) {
	got := freshMachine(t, compilerHub(t), "avx2")
	put(t, "MODULE.bazel", missingFolder)

	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}

	global := filepath.Join(home, ".bazelrc")
	put(t, global, "common --override_module=rattle=/gone/rattle # rtly\n")

	for _, rc := range []string{"", "try-import %workspace%/user.bazelrc\n"} {
		put(t, ".bazelrc", rc)
		installRC(t, got, flagBazelrc, "user.bazelrc")
		has(t, got.errs.String(), "the rtly line in "+global+" wins", "Delete")

		if strings.Contains(got.out.String(), "now uses") {
			t.Fatal(got.out)
		}
	}

	put(t, global, "")
	put(t, ".bazelrc", "try-import %workspace%/user.bazelrc\n"+
		"common --override_module=rattle=/gone/rattle # rtly\n")
	installRC(t, got, flagBazelrc, "user.bazelrc")
	has(t, got.errs.String(), ".bazelrc wins")

	put(t, ".bazelrc", "common --override_module=rattle=/gone/rattle # rtly\n"+
		"try-import %workspace%/user.bazelrc\n")
	installRC(t, got, flagBazelrc, "user.bazelrc")
	has(t, got.out.String(), "now uses")

	got.out.Reset()
	installRC(t, got)

	if strings.Contains(got.out.String()+got.errs.String(), "another Rattle") {
		t.Fatal(got.out, got.errs)
	}
}

//nolint:paralleltest // t.Chdir
func TestBazelrcTakesATildeForTheHomeFolder(t *testing.T) {
	got := freshMachine(t, compilerHub(t), "avx2")
	put(t, "MODULE.bazel", missingFolder)

	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}

	for _, file := range []string{"~", "~/", "~other/my.bazelrc"} {
		err = toolchainInstall(got.ctx(), got.deps, []string{flagBazelrc + "=" + file})
		if err == nil || !strings.Contains(err.Error(), "full path") {
			t.Fatalf("%q: %v", file, err)
		}
	}

	_, installed := os.Stat(filepath.Join(home, ".rattle"))
	if installed == nil {
		t.Fatal("something was installed", got.out)
	}

	installRC(t, got, flagBazelrc+"=~/my.bazelrc")
	has(t, read(t, filepath.Join(home, "my.bazelrc")), "--override_module=rattle=")
}
