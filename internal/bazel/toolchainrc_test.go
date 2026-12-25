package bazel_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
)

const (
	userRC    = "user.bazelrc"
	firstLine = "common --override_module=rattle=/ws/one/rattle # rtly\n"
	diskLine  = "common --disk_cache=~/.cache/rtly/bazel-disk # rtly\n"
	workOne   = "/ws/one/rattle"
)

func ownHome(t *testing.T) string {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	return home
}

func writeRC(t *testing.T, dir, file, workspace string) bazel.ToolchainRC {
	t.Helper()

	got, err := bazel.WriteToolchainRC(dir, file, workspace)
	if err != nil {
		t.Fatal(err)
	}

	return got
}

//nolint:paralleltest // ownHome sets HOME
func TestToolchainRCKeepsEveryOtherByte(t *testing.T) {
	ownHome(t)

	for name, mine := range map[string]string{
		"lf":         "build --jobs=4\n# mine\n",
		"no newline": "build --jobs=4",
		"crlf":       "build --jobs=4\r\nbuild -c opt\r\n",
		"mixed":      "a\r\nb\n\n",
	} {
		dir := project(t, module, "")
		file := filepath.Join(dir, userRC)
		put(t, dir, userRC, mine)
		writeRC(t, dir, file, workOne)

		first := read(t, dir, userRC)
		writeRC(t, dir, file, workOne)

		if again := read(t, dir, userRC); again != first || !strings.HasPrefix(first, mine) {
			t.Fatalf("%s: %q then %q", name, first, again)
		}

		put(t, dir, userRC, first+"build --jobs=2\n")
		writeRC(t, dir, file, "/ws/two/rattle")

		got := read(t, dir, userRC)
		if strings.Contains(got, "/ws/one/") || strings.Count(got, "# rtly") != 2 ||
			!strings.HasPrefix(got, mine) || !strings.HasSuffix(got, "build --jobs=2\n") {
			t.Fatalf("%s: %q", name, got)
		}
	}
}

//nolint:paralleltest // ownHome sets HOME
func TestToolchainRCSaysWhichImportIsMissing(
	t *testing.T,
) {
	home := ownHome(t)
	dir := project(t, module, "")

	for file, want := range map[string]string{
		filepath.Join(dir, userRC):      "try-import %workspace%/user.bazelrc",
		filepath.Join(dir, ".bazelrc"):  "",
		filepath.Join(home, ".bazelrc"): "",
	} {
		if got := writeRC(t, dir, file, workOne); got.Import != want {
			t.Fatalf("%s: import %q", file, got.Import)
		}
	}

	put(t, dir, ".bazelrc", "try-import %workspace%/user.bazelrc\n")

	if got := writeRC(t, dir, filepath.Join(dir, userRC), workOne); got.Import != "" {
		t.Fatalf("import %q", got.Import)
	}
}

//nolint:paralleltest // ownHome sets HOME
func TestToolchainRCLeavesOutTheCacheOfAUserWithOne(
	t *testing.T,
) {
	home := ownHome(t)
	dir := project(t, module, "")
	global := filepath.Join(home, ".bazelrc")

	for range 2 {
		writeRC(t, dir, global, workOne)
	}

	if got := read(t, home, ".bazelrc"); got != firstLine+diskLine {
		t.Fatalf("rc %q", got)
	}

	put(t, dir, ".bazelrc", "build --disk_cache=/mine\n")

	got := writeRC(t, dir, global, workOne)
	if got.Cache || got.Lines != 1 || read(t, home, ".bazelrc") != firstLine {
		t.Fatalf("%+v %q", got, read(t, home, ".bazelrc"))
	}
}

//nolint:paralleltest // ownHome sets HOME
func TestToolchainRCRespectsACacheInAnImportedFile(
	t *testing.T,
) {
	ownHome(t)

	for name, link := range map[string]bool{"imported": false, "linked": true} {
		dir := project(t, module, "")
		text := "import %workspace%/ci.bazelrc\n"

		put(t, dir, "ci.bazelrc", "build --disk_cache=/mine\n")

		if link {
			away := project(t, "", text)

			err := os.Symlink(filepath.Join(away, ".bazelrc"), filepath.Join(dir, ".bazelrc"))
			if err != nil {
				t.Skip("no right to make links:", err)
			}
		} else {
			put(t, dir, ".bazelrc", text)
		}

		if got := writeRC(t, dir, filepath.Join(dir, userRC), workOne); got.Cache {
			t.Fatalf("%s: %+v", name, got)
		}
	}
}

//nolint:paralleltest // ownHome sets HOME
func TestToolchainRCReplacesTheFileWhole(t *testing.T) {
	ownHome(t)

	dir := project(t, module, "")
	put(t, dir, userRC, "build --jobs=4\n")

	err := os.Link(filepath.Join(dir, userRC), filepath.Join(dir, "kept"))
	if err != nil {
		t.Skip("no hard links:", err)
	}

	writeRC(t, dir, filepath.Join(dir, userRC), workOne)

	if got := read(t, dir, "kept"); got != "build --jobs=4\n" {
		t.Fatalf("written in place: %q", got)
	}
}

//nolint:paralleltest // ownHome sets HOME
func TestToolchainRCSeesAnImportThroughAnotherFile(
	t *testing.T,
) {
	ownHome(t)

	dir := project(t, module, "import %workspace%/ci.bazelrc\n")
	put(t, dir, "ci.bazelrc", "try-import %workspace%/user.bazelrc\n")

	if got := writeRC(t, dir, filepath.Join(dir, userRC), workOne); got.Import != "" {
		t.Fatalf("import %q", got.Import)
	}
}

//nolint:paralleltest // ownHome sets HOME
func TestToolchainRCStartsItsOwnLineAfterABackslash(
	t *testing.T,
) {
	ownHome(t)

	dir := project(t, module, "")
	file := filepath.Join(dir, userRC)
	put(t, dir, userRC, "build --jobs=4 \\\n")
	writeRC(t, dir, file, workOne)

	first := read(t, dir, userRC)
	writeRC(t, dir, file, workOne)

	if !strings.HasPrefix(first, "build --jobs=4 \\\n\ncommon ") || read(t, dir, userRC) != first {
		t.Fatalf("%q", first)
	}
}

//nolint:paralleltest // ownHome sets HOME
func TestToolchainRCQuotesAPathWithASpace(t *testing.T) {
	ownHome(t)

	dir := project(t, module, "")
	writeRC(t, dir, filepath.Join(dir, userRC), "/home/a b/rattle")

	if got := read(t, dir, userRC); !strings.HasPrefix(got,
		"common \"--override_module=rattle=/home/a b/rattle\" # rtly\n") {
		t.Fatalf("rc %q", got)
	}
}

//nolint:paralleltest // ownHome sets HOME
func TestToolchainRCNeverWritesThroughALinkOutOfTheProject(
	t *testing.T,
) {
	ownHome(t)

	dir := project(t, module, "")
	away := project(t, "", "")
	put(t, away, "target", "mine\n")

	for link, to := range map[string]string{userRC: filepath.Join(away, "target"), "sub": away} {
		err := os.Symlink(to, filepath.Join(dir, link))
		if err != nil {
			t.Skip("no right to make links:", err)
		}
	}

	for _, file := range []string{userRC, "sub/target"} {
		_, err := bazel.WriteToolchainRC(dir, filepath.Join(dir, file), workOne)
		if err == nil {
			t.Fatal("wrote through", file)
		}
	}

	if got := read(t, away, "target"); got != "mine\n" {
		t.Fatalf("target %q", got)
	}
}

//nolint:paralleltest // ownHome sets HOME
func TestToolchainRCFollowsTheHomeLinkOfTheUser(
	t *testing.T,
) {
	home := ownHome(t)
	away := project(t, "", "")
	put(t, away, "dotfile", "")

	err := os.Symlink(filepath.Join(away, "dotfile"), filepath.Join(home, ".bazelrc"))
	if err != nil {
		t.Skip("no right to make links:", err)
	}

	writeRC(t, home, filepath.Join(home, ".bazelrc"), workOne)

	if got := read(t, away, "dotfile"); got != firstLine+diskLine {
		t.Fatalf("rc %q", got)
	}
}
