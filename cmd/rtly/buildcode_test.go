package main

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	bazelFile  = "BUILD.bazel"
	libDeps    = "rattle_library(name = \"a\", deps = [\":x\"])\n"
	quietBuild = libDeps + "filegroup(name = \"x\")\n"
	runsTouch  = libDeps + "genrule(name = \"x\", outs = [\"x.txt\"], cmd = \"touch $@\")\n"
	runsScript = libDeps + "genrule(name = \"x\", srcs = [\"tools/gen.sh\"], outs = [\"x.txt\"], " +
		"cmd = \"sh $(location tools/gen.sh) > $@\")\n"
	scriptFile  = "tools/gen.sh"
	shimFile    = "src/shim.c"
	shimText    = "int f(void) { return 0; }\n"
	brokenFile  = "gen/BUILD"
	fullLib     = "github.com/acme/lib"
	alsoRuns    = "Warning: github.com/acme/lib 1.1.0 also runs a new command when you build"
	nowRuns     = "Warning: github.com/acme/lib 1.1.0 now runs a command when you build"
	changedRuns = "Warning: github.com/acme/lib 1.1.0 changed a command that runs when you build"
	readmeName  = "README.md"
)

func builtTar(t *testing.T, stated string, files map[string]string) []byte {
	t.Helper()

	return fetchtest.TarFiles(t, "module m\n", stated, files)
}

// movedLib serves lib 1.0.0 and 1.1.0 and adds the older one.
func movedLib(t *testing.T, older, newer map[string]string) (
	*fetchtest.Hub, *fetch.Client, lock.Package,
) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("RTLY_CACHE", t.TempDir())

	hub := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {
			Time:   time.Time{},
			Claims: provedClaims,
			Data:   builtTar(t, "name = \"x\"\n", older),
		},
		ver110: {
			Time:   time.Time{},
			Claims: provedClaims,
			Data:   builtTar(t, "name = \"x\"\n", newer),
		},
	})
	client := hub.Client()

	res, err := client.Add(context.Background(), ".", fullLib+"@1.0.0")
	if err != nil {
		t.Fatal(err)
	}

	return hub, client, res.Package
}

func updated(t *testing.T, client *fetch.Client, pkg *lock.Package, mode updateMode) string {
	t.Helper()

	out := new(bytes.Buffer)

	_, err := updateOne(context.Background(), textEnv(out, nil), client, pkg, mode)
	if err != nil {
		t.Fatal(err, out)
	}

	noPraise(t, out.String())

	return out.String()
}

func noPraise(t *testing.T, text string) {
	t.Helper()

	praise := regexp.MustCompile(`(?i)\b(safe|clean|secure|trusted|no risk)\b`)
	if found := praise.FindString(text); found != "" {
		t.Fatal(found, text)
	}
}

type buildRow struct {
	older, newer map[string]string
	want         []string
}

func movedRows() map[string]buildRow {
	return map[string]buildRow{
		"a second step": {
			older: map[string]string{bazelFile: runsTouch},
			newer: map[string]string{
				bazelFile: strings.Replace(runsTouch, `[":x"]`, `[":x", ":y"]`, 1) +
					"genrule(name = \"y\", outs = [\"y.txt\"], cmd = \"date > $@\")\n",
			},
			want: []string{alsoRuns + " (BUILD.bazel:3)."},
		},
		"the step is renamed": {
			want:  nil,
			older: map[string]string{bazelFile: runsTouch},
			newer: map[string]string{bazelFile: strings.NewReplacer(`":x"`, `":z"`,
				`name = "x"`, `name = "z"`).Replace(runsTouch)},
		},
		"the step moved to another file": {
			want:  nil,
			older: map[string]string{bazelFile: runsTouch},
			newer: map[string]string{
				bazelFile:   "rattle_library(name = \"a\", deps = [\"//gen:x\"])\n",
				"gen/BUILD": "genrule(name = \"x\", outs = [\"x.txt\"], cmd = \"touch $@\")\n",
			},
		},
	}
}

func buildRows() map[string]buildRow {
	script := map[string]string{bazelFile: runsScript, scriptFile: "echo one\n"}

	return map[string]buildRow{
		"24 same name, other command": {
			older: map[string]string{bazelFile: runsTouch},
			newer: map[string]string{
				bazelFile: strings.Replace(runsTouch, "touch $@", "date > $@", 1),
			},
			want: []string{changedRuns + " (BUILD.bazel:2)."},
		},
		"25 same command, edited script": {
			older: script,
			newer: map[string]string{bazelFile: runsScript, scriptFile: "echo two\n"},
			want:  []string{changedRuns},
		},
		"26 only the readme": {
			want:  nil,
			older: map[string]string{bazelFile: runsTouch, readmeName: "# a"},
			newer: map[string]string{bazelFile: runsTouch, readmeName: "# b"},
		},
		"27 the step moved down a line": {
			want:  nil,
			older: map[string]string{bazelFile: runsTouch},
			newer: map[string]string{bazelFile: "\n" + runsTouch},
		},
		"29 readable before": {
			older: map[string]string{brokenFile: "x = 1\n"},
			newer: map[string]string{brokenFile: "x = (\n"},
			want: []string{
				"Warning: rtly can no longer read gen/BUILD",
				"of github.com/acme/lib. It could in 1.0.0.",
			},
		},
		"30 moved into the library": {
			older: map[string]string{bazelFile: strings.Replace(runsTouch, libDeps,
				"rattle_library(name = \"a\")\n", 1)},
			newer: map[string]string{bazelFile: runsTouch},
			want:  []string{nowRuns + " (BUILD.bazel:2). 1.0.0 did not."},
		},
		"other code": {
			older: map[string]string{},
			newer: map[string]string{shimFile: shimText},
			want: []string{"Warning: github.com/acme/lib 1.1.0 now uses code that is not Rattle " +
				"(src/shim.c). 1.0.0 did not."},
		},
		"a step that goes": {
			want:  nil,
			older: map[string]string{bazelFile: runsTouch, shimFile: shimText},
			newer: map[string]string{bazelFile: quietBuild},
		},
	}
}

func TestUpdateSaysWhatBecameNewInTheBuild(t *testing.T) { //nolint:paralleltest // t.Chdir
	rows := buildRows()
	maps.Copy(rows, movedRows())

	for name, row := range rows { //nolint:paralleltest // t.Chdir
		t.Run(name, func(t *testing.T) {
			_, client, pkg := movedLib(t, row.older, row.newer)
			out := updated(t, client, &pkg, applyUpdate)

			if len(row.want) == 0 && (strings.Contains(out, "when you build") ||
				strings.Contains(out, "not Rattle") || strings.Contains(out, "read")) {
				t.Fatal(out)
			}

			has(t, out, row.want...)

			if name == "a second step" &&
				(strings.Contains(out, "did not") || strings.Contains(out, "changed a command")) {
				t.Fatal(out)
			}
		})
	}
}

// appGainsLeaf adds app 1.0.0, then releases 1.1.0, which needs a package that runs a command.
func appGainsLeaf(t *testing.T) {
	t.Helper()

	app := fetchtest.Release{Time: time.Time{}, Claims: provedClaims, Data: builtTar(t, "{}", nil)}
	served := fetchtest.NewWith(t, "acme", "app", map[string]fetchtest.Release{ver100: app})
	served.AddPackage(t, "acme", "leaf", map[string][]byte{
		ver100: builtTar(t, "{}", map[string]string{bazelFile: runsTouch}),
	})
	runHub(t, served)
	writeFile(t, "MODULE.bazel", appModule)
	mustRun(t, cmdAdd, "github.com/acme/app")
	served.AddReleases(t, "github.com/acme/app", map[string]fetchtest.Release{
		ver100: app,
		ver110: {
			Time:   time.Time{},
			Claims: provedClaims,
			Data: builtTar(
				t,
				`{"deps":[{"name":"github.com/acme/leaf","version":"1.0.0"}]}`,
				nil,
			),
		},
	})
}

func TestUpdateSaysWhatADependencyRuns(t *testing.T) { //nolint:paralleltest // t.Chdir
	appGainsLeaf(t)

	out := mustRun(t, cmdUpdate, "github.com/acme/app")
	has(t, out, "Warning: github.com/acme/app 1.1.0 now needs github.com/acme/leaf, "+
		"which runs commands when you build.")
	noPraise(t, out)

	appGainsLeaf(t)
	has(t, mustRun(t, cmdUpdate, "--json", "github.com/acme/app"), `"build_code"`, "BUILD.bazel")
}

func TestPreviewSaysItHasNoEarlierCopy(t *testing.T) {
	hub, client, pkg := movedLib(t, map[string]string{shimFile: shimText},
		map[string]string{bazelFile: runsTouch})
	reading(t, hub, core.BuildRules)

	err := os.RemoveAll(installDir(".", fullLib, ver100))
	if err != nil {
		t.Fatal(err)
	}

	sent, sum := hub.Mutate, strings.TrimPrefix(pkg.SHA256, "sha256:")
	hub.Mutate = func(path string, body []byte) []byte {
		if strings.Contains(path, sum) {
			return []byte("gone")
		}

		return sent(path, body)
	}

	t.Setenv("RTLY_CACHE", t.TempDir())

	out := updated(t, client, &pkg, previewUpdate)
	has(t, out, "No earlier copy of github.com/acme/lib 1.0.0 to compare build commands with.")

	if pkg.Version != ver110 || strings.Contains(out, "now runs") {
		t.Fatal(pkg.Version, out)
	}
}

// reading makes the hub send its reading of lib 1.1.0.
func reading(t *testing.T, hub *fetchtest.Hub, rules int) {
	t.Helper()

	hit := core.Hit{
		File: bazelFile, Line: 2, What: "genrule", Where: core.InLibrary, Step: "x", Hash: "h",
		Tags: nil,
	}

	raw, err := json.Marshal(core.Code{
		Commands: []core.Hit{hit}, Foreign: nil, Unread: nil, Rules: rules,
		MoreCommands: 0, MoreForeign: 0, MoreUnread: 0, Partial: false,
	})
	if err != nil {
		t.Fatal(err)
	}

	hub.Mutate = func(path string, body []byte) []byte {
		if !strings.HasSuffix(path, "/lib/"+ver110) || !bytes.HasPrefix(body, []byte("{")) {
			return body
		}

		return []byte(`{"build_code":` + string(raw) + "," + string(body[1:]))
	}
}

func TestPreviewKeepsToOneSetOfRules(t *testing.T) { //nolint:paralleltest // t.Chdir
	for rules, warns := range map[int]bool{
		core.BuildRules: true, core.BuildRules + 1: false, core.BuildRules - 1: false,
	} {
		hub, client, pkg := movedLib(t, nil, map[string]string{bazelFile: runsTouch})
		reading(t, hub, rules)

		out := new(bytes.Buffer)
		reply := replyWriter{Writer: out, reply: map[string]any{}}
		deps := textEnv(out, nil)
		deps.stdout = reply

		_, err := updateOne(context.Background(), deps, client, &pkg, previewUpdate)
		if err != nil {
			t.Fatal(err)
		}

		rows, err := json.Marshal(reply.reply)
		if err != nil {
			t.Fatal(err)
		}

		has(t, string(rows), `"build_code_compared":`+strconv.FormatBool(warns))

		if strings.Contains(out.String(), nowRuns) != warns ||
			strings.Contains(out.String(), "compare") {
			t.Fatal(rules, out)
		}
	}
}

func TestAddAndInfoSayWhatAPackageRuns(t *testing.T) { //nolint:paralleltest // t.Chdir
	hostile := strings.Replace(runsTouch, `name = "x", outs`,
		`name = "\x1b[31m<b>`+strings.Repeat("y", 300)+`", outs`, 1)
	hostile = strings.Replace(hostile, `[":x"]`, `glob(["**"])`, 1)
	served := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Time: time.Time{}, Claims: provedClaims, Data: builtTar(t, "{}", map[string]string{
			bazelFile: hostile, shimFile: shimText, brokenFile: "x = (\n",
		})},
	})
	runHub(t, served)
	writeFile(t, "MODULE.bazel", appModule)

	has(
		t,
		mustRun(t, cmdAdd, "--dry-run", fullLib),
		"github.com/acme/lib runs commands when you build",
	)

	before := mustRun(t, cmdInfo, fullLib)
	added := mustRun(t, cmdAdd, fullLib)
	after := mustRun(t, cmdInfo, fullLib)
	asJSON := mustRun(t, cmdInfo, "--json", fullLib)

	has(t, added,
		"github.com/acme/lib runs commands when you build: BUILD.bazel:2.",
		"github.com/acme/lib uses code that is not Rattle: src/shim.c.",
		"rtly could not read all build files of github.com/acme/lib: gen/BUILD")

	for _, out := range []string{before, after} {
		has(
			t,
			out,
			"Runs commands when you build: 1 place",
			"BUILD.bazel:2  build step",
			"Uses code that is not Rattle: 1 place",
			"src/shim.c  C source",
			"Could not read: 1 place",
		)
		noPraise(t, out)
	}

	has(t, asJSON, `"build_code"`, `"commands"`, `"rules": `+strconv.Itoa(core.BuildRules))

	for _, out := range []string{added, before, asJSON} {
		if strings.Contains(out, "\x1b") || strings.Contains(out, "u001b") ||
			strings.Contains(out, strings.Repeat("y", 100)) {
			t.Fatal(out)
		}
	}
}

func TestInfoSaysWhenItFindsNothing(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Time: time.Time{}, Claims: provedClaims, Data: builtTar(t, "{}", nil)},
	})
	runHub(t, served)
	writeFile(t, "MODULE.bazel", appModule)
	mustRun(t, cmdAdd, fullLib)

	out := mustRun(t, cmdInfo, fullLib)
	has(t, out, "Build: we found no build commands and no code in other languages")
	noPraise(t, out)
}

func TestInfoDownloadsNoArchiveToReadTheBuild(t *testing.T) {
	hub, _, pkg := movedLib(t, nil, map[string]string{bazelFile: runsTouch})
	runHub(t, hub)
	t.Setenv("RTLY_CACHE", t.TempDir())

	sent, sum := hub.Mutate, strings.TrimPrefix(pkg.SHA256, "sha256:")
	fetched := 0
	hub.Mutate = func(path string, body []byte) []byte {
		if strings.Contains(path, sum) {
			fetched++
		}

		if sent != nil {
			return sent(path, body)
		}

		return body
	}

	if out := mustRun(t, cmdInfo, fullLib+"@"+ver100); strings.Contains(out, "Build") {
		t.Fatal(out)
	}

	if fetched != 0 {
		t.Fatal("info fetched the archive")
	}

	reading(t, hub, core.BuildRules)
	has(t, mustRun(t, cmdInfo, fullLib+"@"+ver110), "Runs commands when you build: 1 place")
}

func TestFailOnWeakerDoesNotCountBuildLines(t *testing.T) { //nolint:paralleltest // t.Chdir
	older := fetchtest.Release{
		Time:   time.Time{},
		Claims: provedClaims,
		Data:   builtTar(t, "{}", nil),
	}
	served := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{ver100: older})
	runHub(t, served)
	writeFile(t, "MODULE.bazel", appModule)
	mustRun(t, cmdAdd, fullLib)
	served.AddReleases(t, fullLib, map[string]fetchtest.Release{
		ver100: older,
		ver110: {
			Time:   time.Time{},
			Claims: provedClaims,
			Data:   builtTar(t, "{}", map[string]string{bazelFile: runsTouch}),
		},
	})

	has(t, mustRun(t, cmdUpdate, "--fail-on-weaker"), nowRuns)
}

func TestAddDoesNotReadALargePackage(t *testing.T) { //nolint:paralleltest // t.Chdir
	before := largePackage
	largePackage = 8

	t.Cleanup(func() { largePackage = before })

	served := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Time: time.Time{}, Claims: provedClaims, Data: builtTar(t, "{}", map[string]string{
			bazelFile: runsTouch,
		})},
	})
	runHub(t, served)
	writeFile(t, "MODULE.bazel", appModule)

	out := mustRun(t, cmdAdd, fullLib)
	has(t, out, "github.com/acme/lib is large, so add did not read what it runs when you build. "+
		"rtly info github.com/acme/lib says it.")

	if strings.Contains(out, "runs commands when you build:") {
		t.Fatal(out)
	}

	has(t, mustRun(t, cmdInfo, fullLib), "Runs commands when you build: 1 place")
}

func TestInfoAsksTheHubFirst(t *testing.T) { //nolint:paralleltest // t.Chdir
	hub, _, _ := movedLib(t, map[string]string{
		bazelFile: "rattle_library(name = \"a\")\n", "extra/x.c": "int x;\n",
	}, map[string]string{bazelFile: quietBuild})
	runHub(t, hub)
	writeFile(t, "MODULE.bazel", appModule)
	mustRun(t, cmdAdd, fullLib+"@"+ver100)

	has(t, mustRun(t, cmdInfo, fullLib+"@"+ver100), "Files no library needs: 1 (C source)")

	mustRun(t, cmdAdd, fullLib+"@"+ver110)
	reading(t, hub, core.BuildRules)
	has(t, mustRun(t, cmdInfo, fullLib+"@"+ver110), "Runs commands when you build: 1 place")
}
