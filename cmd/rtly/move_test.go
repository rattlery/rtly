package main

import (
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/pack"
)

const (
	movedSum = "sha256:0000000000000000000000000000000000000000000000000000000000000001"
	libRT    = "pub fn one() -> u8 { 1 }\n#[cfg(test)]\nmod tests {}\n"
	jwtSeed  = `[seed]
name = "jwt"
version = "0.2.0"
license = "Apache-2.0"
description = "Signs and verifies tokens."
edition = "2026"

[dependencies]
hmac = { path = "../hmac", version = "^0.4.0" }
`
)

// movedRepo makes a git repository with the files and goes into it.
func movedRepo(t *testing.T, files map[string]string) string {
	t.Helper()

	gitBinary, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}

	toolchainHub(t)
	t.Setenv("PATH", filepath.Dir(gitBinary))

	top, err := os.Getwd()
	if err == nil {
		err = os.RemoveAll(".git")
	}

	if err != nil {
		t.Fatal(err)
	}

	git(t, "init", "-q")
	git(t, "remote", "add", "origin", "https://github.com/acme/anywhere.git")

	for name, body := range files {
		put(t, name, body)
	}

	return top
}

// tree reads every file below top, git's own left out.
func tree(t *testing.T, top string) map[string]string {
	t.Helper()

	out := map[string]string{}

	err := filepath.WalkDir(top, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if entry.IsDir() && entry.Name() == ".git" {
			return filepath.SkipDir
		}

		if entry.Type().IsRegular() {
			out[filepath.ToSlash(strings.TrimPrefix(path, top))[1:]] = readText(t, path)
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return out
}

const unlicensed = "[seed]\nname = \"bare\"\nversion = \"0.1.0\"\n"

func unchanged(t *testing.T, top string, files map[string]string) {
	t.Helper()

	now := tree(t, top)
	for name, body := range files {
		if now[name] != body && filepath.Base(name) != ignoreFile {
			t.Errorf("%s changed: %q", name, now[name])
		}
	}
}

func move(t *testing.T) string {
	t.Helper()

	code, out, errText := runCLI(t, cmdInit, "--toolchain", movedSum)
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out, errText)
	}

	return out + errText
}

func wants(t *testing.T, text string, parts ...string) {
	t.Helper()

	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("no %q in:\n%s", part, text)
		}
	}
}

func maracaRepo() map[string]string {
	return map[string]string{
		"jwt/maraca.toml": jwtSeed,
		"jwt/src/lib.rt":  libRT,
		"hmac/maraca.toml": `[seed]
name = "hmac"
version = "0.4.0"
license = "Apache-2.0"
description = "Keyed hashes."

[dependencies]
sha256 = "^0.4.0"
`,
		"hmac/src/lib.rt": libRT,
		"sha256/maraca.toml": `[seed]
name = "sha256"
version = "0.4.0"
license = "Apache-2.0"
description = "Hashes."
`,
		"sha256/src/lib.rt": "pub fn one() -> u8 { 1 }\n",
	}
}

func TestMoveMaraca(t *testing.T) {
	top := movedRepo(t, maracaRepo())
	t.Chdir(filepath.Join(top, "jwt"))
	out := move(t)
	now := tree(t, top)

	wants(t, now["jwt/MODULE.bazel"], `module(name = "jwt", version = "0.2.0")`,
		`bazel_dep(name = "hmac")`, `local_path_override(module_name = "hmac", path = "../hmac")`)
	wants(t, now["jwt/BUILD.bazel"], `name = "jwt"`, `"@hmac//:hmac"`, "rattle_test(",
		"//visibility:public")
	wants(t, now["jwt/rattlery.json"], "github.com/acme/jwt", "Signs and verifies tokens.",
		"Apache-2.0")
	wants(t, out, "Moving from maraca.toml. It stays as it is.", "Left to you:", "Not taken over: ",
		"seed.edition")

	if strings.Count(out, "seed.edition") != 1 {
		t.Errorf("a lost key is not said once:\n%s", out)
	}

	unchanged(t, top, maracaRepo())
}

func TestMoveSiblingChain(t *testing.T) {
	top := movedRepo(t, maracaRepo())
	t.Chdir(filepath.Join(top, "jwt"))
	out := move(t)
	now := tree(t, top)

	wants(t, out, "These folders of the repository get files too:", "  hmac: ", "  sha256: ")
	wants(t, now["jwt/MODULE.bazel"],
		`local_path_override(module_name = "sha256", path = "../sha256")`)
	wants(t, now["hmac/MODULE.bazel"], `bazel_dep(name = "sha256")`)
	wants(t, now["hmac/rattlery.json"], "github.com/acme/hmac")
	wants(t, now["sha256/rattlery.json"], "github.com/acme/sha256")

	if strings.Contains(now["jwt/MODULE.bazel"], `bazel_dep(name = "sha256")`) {
		t.Error("an indirect folder is stated as a dependency")
	}
}

func TestMoveCargoWorkspace(t *testing.T) {
	files := map[string]string{
		initman.CargoFile: `{"name":"dice","version":"0.3.0","license":"MIT","description":"Dice.",
"edition":"1","crates":{"dice":{"path":"demo","deps":["std","my-rand"]},"my-rand":{"path":"rand"}}}`,
		"demo/src/main.rt": "fn main() {}\n",
		"rand/src/lib.rt":  libRT,
	}
	top := movedRepo(t, files)
	t.Chdir(top)
	out := move(t)
	now := tree(t, top)

	wants(t, now[moduleFile], `module(name = "dice", version = "0.3.0")`)
	wants(t, now["demo/BUILD.bazel"], "rattle_binary(", `"//rand:my_rand"`)
	wants(t, now["rand/BUILD.bazel"], "rattle_library(", `name = "my_rand"`)
	wants(t, out, "Moving from Rattle.json", "edition")
	unchanged(t, top, files)
}

func TestMoveBuildWithoutModule(t *testing.T) {
	files := map[string]string{
		"lib/BUILD":           "load(\"@rattle//bazel:rules.bzl\", \"rattle_library\")\n",
		"lib/rattlebell.json": "{}",
		"LICENSE":             "MIT License\n",
	}
	top := movedRepo(t, files)
	t.Chdir(top)
	out := move(t)
	now := tree(t, top)

	wants(t, now[moduleFile], "module(name = ", `bazel_dep(name = "rattle")`)
	wants(t, out, "Found BUILD files and no MODULE.bazel", "Seen and not read: lib/rattlebell.json")

	if _, ok := now["lib/BUILD.bazel"]; ok {
		t.Error("a build file was written beside another")
	}

	unchanged(t, top, files)
}

func TestMoveNeverOverwrites(t *testing.T) {
	files := maracaRepo()
	files["jwt/BUILD"] = "# mine\n"
	files["jwt/.bazelrc"] = "# mine\n"
	files["jwt/.gitignore"] = "out"
	files["hmac/MODULE.bazel"] = "module(name = \"keyed\", version = \"0.4.0\")\n"
	top := movedRepo(t, files)
	t.Chdir(filepath.Join(top, "jwt"))
	move(t)
	first := tree(t, top)

	// A .bazelrc gets the shared cache line in front, as rtly build writes it.
	files["jwt/.bazelrc"] = "try-import %workspace%/.rtly/bazelrc\n" + files["jwt/.bazelrc"]
	unchanged(t, top, files)

	if first["jwt/.gitignore"] != "out\n.rtly/\n" {
		t.Errorf("gitignore %q", first["jwt/.gitignore"])
	}

	for _, name := range []string{"jwt/BUILD.bazel", "hmac/BUILD.bazel"} {
		if _, ok := first[name]; ok {
			t.Errorf("%s was written", name)
		}
	}

	wants(t, first["jwt/MODULE.bazel"], `bazel_dep(name = "keyed")`)
	move(t)

	if !maps.Equal(first, tree(t, top)) {
		t.Error("a second run changed files", first, tree(t, top))
	}
}

func seedServer(t *testing.T) {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/leftpad") {
			http.NotFound(writer, r)

			return
		}

		//nolint:errcheck // a test server
		_, _ = io.WriteString(writer, `{"repository":"https://github.com/someone/pads"}`)
	}))
	t.Cleanup(srv.Close)

	old := maracaSeeds
	maracaSeeds = srv.URL + "/"

	t.Cleanup(func() { maracaSeeds = old })
}

func bareSeed() map[string]string {
	return map[string]string{
		initman.MaracaFile: `[seed]
name = "pads"
version = "1.0.0"
license = "MIT"
description = "Pads."

[dependencies]
leftpad = "^1.0.0"
nowhere = "^1.0.0"
named = { git = "https://github.com/Owner/Named" }
`,
		srcLib: libRT,
	}
}

func TestMoveBareNameNeverWritten(t *testing.T) {
	top := movedRepo(t, bareSeed())
	t.Chdir(top)
	seedServer(t)

	out := move(t)
	now := tree(t, top)

	for _, name := range []string{moduleFile, buildFile, pack.ManifestFile} {
		for _, dep := range []string{"leftpad", "nowhere", "named", "someone"} {
			if strings.Contains(now[name], dep) {
				t.Errorf("%s states %s: %s", name, dep, now[name])
			}
		}
	}

	wants(t, out, "leftpad ^1.0.0 was not added", "github.com/someone/leftpad",
		"nowhere ^1.0.0 was not added. It is not on rattlery.dev",
		"Run: rtly add github.com/owner/named")
}

func TestMoveOffline(t *testing.T) {
	t.Chdir(movedRepo(t, bareSeed()))
	seedServer(t)
	t.Setenv(agent.OfflineEnv, "1")

	wants(t, move(t), "leftpad ^1.0.0 was not added and was not looked up")
}

func TestMoveWithoutLicence(t *testing.T) {
	top := movedRepo(t, map[string]string{
		initman.MaracaFile: unlicensed,
		srcLib:             libRT,
	})
	t.Chdir(top)
	out := move(t)
	now := tree(t, top)

	wants(t, out, "before rtly publish works")

	if _, ok := now[pack.ManifestFile]; ok {
		t.Errorf("a licence or description was made up: %s", now[pack.ManifestFile])
	}

	if _, ok := now[buildFile]; !ok {
		t.Error("no build file")
	}
}

func TestMoveTwoToolFiles(t *testing.T) {
	files := maracaRepo()
	files["jwt/Rattle.json"] = `{"name":"other"}`
	files["jwt/rack.toml"] = "x = 1\n"
	top := movedRepo(t, files)
	t.Chdir(filepath.Join(top, "jwt"))

	wants(t, move(t), "Moving from maraca.toml", "Rattle.json is there too and was not read",
		"Seen and not read: jwt/rack.toml")
}

func TestMoveUnreadAlone(t *testing.T) {
	t.Chdir(movedRepo(t, map[string]string{"rattlebell.json": "{}", "rack.toml": ""}))

	_, out, errText := runCLI(t, cmdInit, "--toolchain", movedSum)
	wants(t, out+errText, "Seen and not read: rattlebell.json, rack.toml")
}

func linkOut(t *testing.T, target, name string) {
	t.Helper()

	err := os.Symlink(target, name)
	if err != nil && runtime.GOOS == osWindows {
		//nolint:gosec // a test's own folders
		err = exec.CommandContext(t.Context(), os.Getenv("COMSPEC"), "/c", "mklink", "/J", name,
			target).Run()
	}

	if err != nil {
		t.Skip("no links here: " + err.Error())
	}
}

func TestMoveLinkOutsideRepo(t *testing.T) {
	outside := t.TempDir()
	put(t, filepath.Join(outside, "maraca.toml"),
		"[seed]\nname = \"hmac\"\nversion = \"0.1.0\"\n")
	put(t, filepath.Join(outside, "src", "lib.rt"), libRT)

	top := movedRepo(t, map[string]string{"jwt/maraca.toml": jwtSeed, "jwt/src/lib.rt": libRT})
	before := tree(t, outside)
	t.Chdir(filepath.Join(top, "jwt"))

	linkOut(t, outside, filepath.Join(top, "hmac"))

	out := move(t)

	if !maps.Equal(before, tree(t, outside)) {
		t.Errorf("wrote outside the repository:\n%s", out)
	}

	wants(t, out, "not a folder of this repository")
}

func TestMoveHostileFile(t *testing.T) {
	const outside = "../../escape"

	esc := string(rune(92)) + "u001b"
	files := map[string]string{
		initman.CargoFile: `{"name":"x')\nevil(","version":"1'\nevil(","license":"MITESC[2J",
"description":"aESC]0;title","crates":{"ok":{"path":"."},"bad'\nevil(":{"path":"."},
"out":{"path":"OUT"}},"packages":{"dep'\nevil(":{"path":"OUT"}},"keyESC[31m":1}`,
		srcLib: libRT,
	}
	files[initman.CargoFile] = strings.NewReplacer("ESC", esc, "OUT", outside, "'", string(rune(92))+`"`).
		Replace(files[initman.CargoFile])
	top := movedRepo(t, files)
	t.Chdir(top)
	out := move(t)

	for name, body := range tree(t, top) {
		if name != "Rattle.json" && strings.Contains(body, "evil") {
			t.Errorf("%s: %q", name, body)
		}
	}

	if strings.ContainsAny(out, "\x1b\x07") {
		t.Errorf("control characters reach the terminal: %q", out)
	}

	_, err := os.Stat(filepath.Join(top, outside))
	if err == nil {
		t.Error("wrote outside the root")
	}
}

func TestMoveHostileName(t *testing.T) {
	files := map[string]string{
		initman.MaracaFile: "[seed]\nname = 'x\")evil(\"'\n",
		srcLib:             libRT,
	}
	top := movedRepo(t, files)
	t.Chdir(top)
	before := tree(t, top)

	_, out, errText := runCLI(t, cmdInit, "--toolchain", movedSum)
	now := tree(t, top)

	for _, name := range []string{moduleFile, buildFile} {
		if _, ok := now[name]; ok {
			t.Errorf("%s was written", name)
		}
	}

	if now[initman.MaracaFile] != before[initman.MaracaFile] {
		t.Error("the other tool's file changed")
	}

	wants(t, out+errText, "nothing was taken over")
}

func TestMoveQuestion(t *testing.T) {
	t.Parallel()

	for answer, want := range map[string]bool{
		"\n": true, "y\n": true, "n\n": false, "": false, "what\n": false,
	} {
		if got := writeThem(strings.NewReader(answer), io.Discard); got != want {
			t.Errorf("%q: %v", answer, got)
		}
	}
}

func TestMoveOneFolderTwoCrates(t *testing.T) {
	files := map[string]string{
		initman.CargoFile: `{"name":"demo","crates":{"demo":{"path":"."},"demo_cli":{"path":"."},
"spare":{"path":"."}}}`,
		srcLib:        libRT,
		"src/main.rt": "fn main() {}\n",
	}
	top := movedRepo(t, files)
	t.Chdir(top)
	out := move(t)
	now := tree(t, top)

	wants(t, now[buildFile], "rattle_library(", `name = "demo"`, "rattle_binary(", `name = "spare"`,
		"rattle_test(")
	wants(
		t,
		out,
		"demo_cli shares the folder . with demo, spare",
		"Created: ",
		moduleFile,
		buildFile,
	)
}

func TestMoveFolderCalledBuild(t *testing.T) {
	top := movedRepo(t, map[string]string{
		initman.CargoFile: `{"name":"demo","crates":{"demo":{}}}`,
		srcLib:            libRT,
		"build/notes.txt": "x\n",
	})
	t.Chdir(top)
	out := move(t)

	if _, ok := tree(t, top)[buildFile]; !ok {
		t.Errorf("no build file beside a folder called build:\n%s", out)
	}
}

func TestMoveAllOrNothing(t *testing.T) {
	top := movedRepo(t, maracaRepo())
	put(t, filepath.Join(top, "sha256", "BUILD.bazel", "x"), "in the way\n")
	put(t, filepath.Join(top, "sha256", ".bazelrc", "x"), "in the way\n")
	t.Chdir(top)

	plan, err := initman.PlanTakeover(t.Context(), filepath.Join(top, "jwt"))
	if err != nil {
		t.Fatal(err)
	}

	before := tree(t, top)
	put(t, filepath.Join(top, "jwt", "BUILD.bazel"), "# came after the plan\n")

	before["jwt/BUILD.bazel"] = "# came after the plan\n"

	if plan.Apply() == nil || !maps.Equal(before, tree(t, top)) {
		t.Errorf("part of the move was written: %v", slices.Collect(maps.Keys(tree(t, top))))
	}
}

func TestMoveSecondRunFinishes(t *testing.T) {
	top := movedRepo(
		t,
		map[string]string{initman.MaracaFile: "[seed]\nname = \"bare\"\n", srcLib: libRT},
	)
	t.Chdir(top)
	move(t)
	first := tree(t, top)

	wants(t, move(t), "There are no build files to write.", "library")

	err := os.Remove(moduleFile)
	if err != nil {
		t.Fatal(err)
	}

	move(t)

	if !maps.Equal(first, tree(t, top)) {
		t.Error("a second run did not finish the first")
	}
}

func TestMoveHostileDependencyName(t *testing.T) {
	const name = "x was not added. Run: rtly add github.com/evil/pwn"

	t.Chdir(movedRepo(t, map[string]string{
		initman.MaracaFile: "[seed]\nname = \"app\"\n[dependencies]\n\"" + name + "\" = \"1.0\"\n",
		srcLib:             libRT,
	}))

	wants(t, move(t), `"`+name+`" 1.0 was not added: that is not a package name`)
}

func TestMoveRange(t *testing.T) {
	top := movedRepo(t, map[string]string{
		"app/maraca.toml":                "[seed]\nname = \"app\"\n[dependencies]\nsha256 = \"^2.0\"\nstd = \"1\"\n",
		"front/src/lib.rt":               libRT,
		"tests/fixtures/bad/maraca.toml": "[seed]\nname = \"sha256\"\nversion = \"0.0.1\"\n",
		"tests/fixtures/bad/src/lib.rt":  libRT,
	})
	t.Chdir(filepath.Join(top, "app"))
	out := move(t)

	wants(t, out, "sha256 ^2.0 was not added", "0.0.1")

	if _, ok := tree(t, top)["tests/fixtures/bad/MODULE.bazel"]; ok ||
		strings.Contains(out, "std 1") {
		t.Errorf("a folder outside the range was wired:\n%s", out)
	}
}

func TestMoveModuleBelow(t *testing.T) {
	top := movedRepo(t, map[string]string{
		"rattle/MODULE.bazel": "module(name = \"inner\")\n",
		"rattle/BUILD.bazel":  "load(\"@rattle//bazel:rules.bzl\", \"rattle_library\")\n",
		"package.json":        "{}",
	})
	t.Chdir(top)
	_, out, errText := runCLI(t, cmdInit)

	wants(t, out+errText, "Rattle projects are in subfolders: rattle.", "Nothing was written in")

	for _, name := range []string{moduleFile, ".bazelrc", ignoreFile, pack.ManifestFile} {
		if _, ok := tree(t, top)[name]; ok {
			t.Errorf("%s was written at the root", name)
		}
	}
}

func TestMoveBrokenDependency(t *testing.T) {
	top := movedRepo(t, map[string]string{
		initman.MaracaFile: "[seed]\nname = \"app\"\n[dependencies]\nb = { path = \"b\" }\n",
		srcLib:             libRT,
		"b/maraca.toml":    "[seed\n",
		"b/src/lib.rt":     libRT,
	})
	t.Chdir(top)
	out := move(t)

	wants(t, out, "b/maraca.toml is not valid TOML", "so b was not added")

	if _, ok := tree(t, top)[buildFile]; !ok {
		t.Errorf("the rest did not move:\n%s", out)
	}
}

func TestMoveSaysWhatLeaves(t *testing.T) {
	t.Chdir(movedRepo(t, bareSeed()))
	seedServer(t)

	out := move(t)
	wants(
		t,
		out,
		"Asking maraca.dev and rattlery.dev where 2 dependencies are (RTLY_OFFLINE=1 stops this).",
	)

	if strings.Index(out, "Asking maraca.dev") > strings.Index(out, "leftpad ^1.0.0") {
		t.Errorf("said after the fact:\n%s", out)
	}
}

func TestMoveWithCI(t *testing.T) {
	t.Chdir(
		movedRepo(
			t,
			map[string]string{initman.MaracaFile: "[seed]\nname = \"bare\"\n", srcLib: libRT},
		),
	)

	_, out, errText := runCLI(t, cmdInit, "--ci", "--toolchain", movedSum)
	wants(t, out+errText, "--ci is not done")
}

func TestMoveVersionRanges(t *testing.T) {
	t.Parallel()

	for want, ok := range map[string]bool{
		"": true, "1.2.3": true, "^1.0": true, "1": true, "~1.2": true, ">=1, <2": true,
		"^2.0": false, "~1.3": false, "<1.2.3": false, "=1.2.4": false, "nonsense": false,
	} {
		if got := initman.Satisfies("1.2.3", want); got != ok {
			t.Errorf("%q: %v", want, got)
		}
	}

	if initman.Satisfies("0.5.0", "^0.4.0") {
		t.Error("a new minor before 1.0 was taken")
	}
}

func TestMoveWritesTheCacheLineInEveryFolder(t *testing.T) {
	top := movedRepo(t, map[string]string{
		"front/" + initman.MaracaFile: "[seed]\nname = \"front\"\nversion = \"0.1.0\"\n\n" +
			"[dependencies]\nback = { path = \"../back\", version = \"0.1.0\" }\n",
		"front/src/lib.rt":           libRT,
		"back/" + initman.MaracaFile: "[seed]\nname = \"back\"\nversion = \"0.1.0\"\n",
		"back/src/lib.rt":            libRT,
	})
	t.Chdir(filepath.Join(top, "front"))
	t.Setenv("CI", "true")
	runCLI(t, cmdInit, "--yes", "--toolchain", movedSum)

	for _, dir := range []string{"front", "back"} {
		wants(
			t,
			read(t, filepath.Join(top, dir, ".bazelrc")),
			"try-import %workspace%/.rtly/bazelrc",
		)
	}
}

func TestMoveSaysAbsentPackages(t *testing.T) {
	t.Chdir(movedRepo(t, map[string]string{
		initman.MaracaFile: unlicensed,
		srcLib:             libRT,
		"probe/BUILD":      "x(deps = [\"//door\"])\n",
	}))

	_, out, errText := runCLI(t, cmdInit, "--toolchain", movedSum)
	wants(t, errText, "names //door, which is not a package", "nothing is claimed")
	wants(t, out, "rtly test fails until the packages named above are there")

	if strings.Contains(out, "claims  ") || strings.Contains(out, "build and prove") {
		t.Fatal(out)
	}
}

func TestMoveModuleBelowWithAFlag(t *testing.T) {
	top := movedRepo(t, map[string]string{"rattle/MODULE.bazel": "module(name = \"inner\")\n"})
	t.Chdir(top)
	runCLI(t, cmdInit, "--toolchain", movedSum, "--description", "d", "--license", "MIT")

	if _, ok := tree(t, top)["rattlery.json"]; !ok {
		t.Error("a flag asks for a rattlery.json")
	}
}

func TestMoveUnignoresItsFiles(t *testing.T) {
	top := movedRepo(t, map[string]string{
		initman.MaracaFile: unlicensed,
		srcLib:             libRT,
		ignoreFile:         "BUILD.bazel\nMODULE.bazel\n.bazel*\n",
	})
	t.Chdir(top)
	out := move(t)

	wants(t, out, "a plain git add takes them")

	if strings.Contains(out, "git add -f") {
		t.Error(out)
	}

	wants(t, tree(t, top)[ignoreFile], "!/BUILD.bazel\n", "!/MODULE.bazel\n")
	git(t, "add", "BUILD.bazel", "MODULE.bazel", ".bazelrc")
}
