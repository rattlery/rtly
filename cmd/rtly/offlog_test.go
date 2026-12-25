package main

import (
	"os"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	offSaid     = " does not match the signed log: run rtly lock"
	offLeaf     = "github.com/acme/leaf"
	offLeafName = `name = "` + offLeaf + `"`
)

// offLogProject has two locked packages and returns the leaf's block of rtly.lock.
func offLogProject(t *testing.T) string {
	t.Helper()

	offLogHub(t)

	return offRow(t)
}

func offLogHub(t *testing.T) *fetchtest.Hub {
	t.Helper()

	archive := func(text string) []byte { return fetchtest.TarManifest(t, text, `{"deps":[]}`) }
	served := fetchtest.New(t, "acme", "lib", map[string][]byte{ver100: archive("lib\n")})
	runHub(t, served)

	leaf := map[string][]byte{ver100: archive("one\n"), "0.7.0": archive("seven\n")}
	served.AddPackage(t, "acme", "leaf", leaf)
	served.AddPackage(t, "acme", "leaf2", map[string][]byte{ver100: archive("two\n")})
	t.Chdir(t.TempDir())
	mustRun(t, cmdAdd, "github.com/acme/lib")
	mustRun(t, cmdAdd, offLeaf)

	return served
}

func offRow(t *testing.T) string {
	t.Helper()

	for block := range strings.SplitSeq(offLockNow(t), "\n\n") {
		if strings.Contains(block, offLeafName) {
			return block
		}
	}

	t.Fatal("no leaf row")

	return ""
}

func offLockNow(t *testing.T) string {
	t.Helper()

	data, err := os.ReadFile("rtly.lock")
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func wantRun(t *testing.T, code int, want string, args ...string) string {
	t.Helper()

	got, out, errText := runCLI(t, args...)
	if got != code || !strings.Contains(out+errText, want) {
		t.Fatalf("rtly %v: exit %d, want %d with %q:\n%s%s", args, got, code, want, out, errText)
	}

	return out + errText
}

func TestEditedHashIsNamedAndLockRepairsIt(t *testing.T) { //nolint:paralleltest // t.Chdir
	block := offLogProject(t)
	before := offLockNow(t)
	digitAt := strings.Index(before, block) + strings.Index(block, "sha256:") + len("sha256:")
	digit := "0"

	if before[digitAt] == '0' {
		digit = "1"
	}

	put(t, "rtly.lock", before[:digitAt]+digit+before[digitAt+1:])

	wantRun(t, 0, offSaid, cmdAdd, "github.com/acme/leaf2")
	wantRun(t, 3, offSaid, cmdFetch)
	wantRun(t, 3, offSaid, cmdVerify)

	checked := wantRun(t, 0, offSaid, cmdLock, flagCheck)
	if strings.Contains(checked, "up to date") {
		t.Fatal(checked)
	}

	wantRun(t, 0, "Repaired rtly.lock.", cmdLock)

	if !strings.Contains(offLockNow(t), block) {
		t.Fatal(offLockNow(t))
	}
}

func TestEditedVersionIsNamedAndLeavesNoKeptFolder(t *testing.T) { //nolint:paralleltest // t.Chdir
	block := offLogProject(t)
	edited := strings.Replace(block, `version = "1.0.0"`, `version = "0.7.0"`, 1)
	put(t, "rtly.lock", strings.Replace(offLockNow(t), block, edited, 1))

	wantRun(t, 0, offSaid, cmdAdd, "github.com/acme/leaf2")
	wantRun(t, 3, offSaid, cmdVerify)

	wantRun(t, 0, "since that row did not match the signed log", cmdFetch)

	put(t, "rtly.lock", strings.Replace(offLockNow(t), offRow(t), edited, 1))

	if out := wantRun(t, 0, "0.7.0 to 1.0.0", cmdAdd, offLeaf); strings.Contains(out, "kept") {
		t.Fatal(out)
	}
}

func TestAddNamesTheRowsGoneFromTheLock(t *testing.T) { //nolint:paralleltest // t.Chdir
	offLogProject(t)
	put(t, "rtly.lock", "")

	gone := offLeaf + " is in rtly.toml and not in rtly.lock: run rtly lock."

	out := wantRun(t, 0, gone, cmdAdd, "github.com/acme/leaf2")
	if !strings.Contains(out, "github.com/acme/lib is in rtly.toml") {
		t.Fatal(out)
	}

	wantRun(t, 0, "Added "+offLeaf, cmdLock)
}

func editLeaf(t *testing.T, change func(row *lock.Package)) {
	t.Helper()

	file, err := lock.Read(".")
	if err != nil {
		t.Fatal(err)
	}

	for i := range file.Packages {
		if file.Packages[i].Name == offLeaf {
			change(&file.Packages[i])
		}
	}

	writeFile(t, lock.FileName, string(file.Encode()))
}

func setVersion(version string) func(row *lock.Package) {
	return func(row *lock.Package) { row.Version = version }
}

func TestFetchAndLockAgreeOnAnEditedVersion(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, command := range []string{cmdFetch, cmdLock} { //nolint:paralleltest // t.Chdir
		t.Run(command, func(t *testing.T) {
			block := offLogProject(t)
			editLeaf(t, setVersion("0.7.0"))

			wantRun(t, 0, "so rtly.lock now has 1.0.0.", command)
			mustRun(t, cmdVerify)

			if offRow(t) != block {
				t.Fatal(offLockNow(t))
			}
		})
	}
}

func TestLockNamesTheVersionItWrote(t *testing.T) { //nolint:paralleltest // t.Chdir
	offLogProject(t)
	mustRun(t, cmdAdd, offLeaf+"@0.7.0")

	toml, err := os.ReadFile("rtly.toml")
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, "rtly.toml", strings.Replace(string(toml), "=0.7.0", "=1.0.0", 1))
	editLeaf(t, setVersion(ver100))

	out := wantRun(t, 0, "Repaired rtly.lock.", cmdLock)
	lacks(t, out, "now has 0.7.0")
	has(t, offRow(t), `version = "1.0.0"`)
	mustRun(t, cmdVerify)
}

func TestVerifyNamesLockWhenBazelPinsDiffer(t *testing.T) { //nolint:paralleltest // t.Chdir
	offLogProject(t)
	writeFile(t, "MODULE.bazel", appModule)
	mustRun(t, cmdAdd, offLeaf)

	module, err := os.ReadFile("MODULE.bazel")
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, "MODULE.bazel", strings.ReplaceAll(string(module), ver100, "0.7.0"))
	wantRun(t, 3, ": run rtly lock", cmdVerify)
	mustRun(t, cmdLock)
	mustRun(t, cmdVerify)
}

func TestUnpublishedVersionOfAMovedPackage(t *testing.T) {
	archive := func(text string) []byte { return fetchtest.TarManifest(t, text, "{}") }
	served := fetchtest.New(t, "acme", "lib", map[string][]byte{ver100: archive("l\n")})
	served.AddMoved(t, "acme/leaf", map[string][]byte{ver100: archive("a\n")})
	runHub(t, served)
	t.Chdir(t.TempDir())
	mustRun(t, cmdAdd, offLeaf)
	editLeaf(t, setVersion("8.8.8"))

	out := wantRun(t, 0, offSaid, cmdAdd, "github.com/acme/lib")
	lacks(t, out, "Run rtly lock later")

	out = wantRun(t, 0, offSaid, cmdLock, flagCheck)
	lacks(t, out, "up to date")
	wantRun(t, 0, "so rtly.lock now has 1.0.0.", cmdLock)
	mustRun(t, cmdVerify)
}

func TestLockRepairsAnEditedDependencyRow(t *testing.T) { //nolint:paralleltest // t.Chdir
	for name, edit := range map[string]func(row *lock.Package){ //nolint:paralleltest // t.Chdir
		"hash":          func(row *lock.Package) { row.SHA256 = "sha256:" + strings.Repeat("ab", 32) },
		"other version": setVersion(ver200),
		"unpublished":   setVersion("8.8.8"),
	} {
		t.Run(name, func(t *testing.T) {
			settleHub(t)
			mustRun(t, cmdAdd, libName+"@"+ver100)
			editLeaf(t, edit)

			mustRun(t, cmdLock)
			mustRun(t, cmdVerify)
		})
	}
}
