package main

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	ver200     = "2.0.0"
	verPre     = "3.0.0-rc.1"
	leafName   = "github.com/acme/leaf"
	majorName  = "github.com/acme/major"
	oldLeafSum = `{"advisories":[{"id":"RTLY-1","name":"github.com/acme/leaf","severity":"high",` +
		`"versions":["1.0.0","1.1.0"]}]}`
)

func releasesOf(archives map[string][]byte) map[string]fetchtest.Release {
	out := map[string]fetchtest.Release{}
	for version, data := range archives {
		out[version] = fetchtest.Release{Time: time.Time{}, Claims: provedClaims, Data: data}
	}

	return out
}

func settleHub(t *testing.T) *fetchtest.Hub {
	t.Helper()

	served := fetchtest.NewWith(t, "acme", "leaf", releasesOf(map[string][]byte{
		ver100: fetchtest.TarManifest(t, "module a\n", "{}"),
		ver110: fetchtest.TarManifest(t, "module b\n", "{}"),
		ver200: fetchtest.TarManifest(t, "module c\n", "{}"),
		verPre: fetchtest.TarManifest(t, "module d\n", "{}"),
	}))
	served.AddReleases(t, majorName, releasesOf(map[string][]byte{ver100: depTar(t, ver200)}))
	served.AddReleases(
		t,
		"github.com/acme/minor",
		releasesOf(map[string][]byte{ver100: depTar(t, ver110)}),
	)
	served.AddReleases(
		t,
		"github.com/acme/pre",
		releasesOf(map[string][]byte{ver100: depTar(t, verPre)}),
	)
	served.AddReleases(t, libName, releasesOf(map[string][]byte{
		ver100: depTar(t, ver100),
		ver110: fetchtest.TarManifest(
			t, "module newer\n", `{"deps":[{"name":"github.com/acme/leaf","version":"1.0.0"}]}`,
		),
	}))
	served.Advisories = noAdvisories
	runHub(t, served)
	writeFile(t, "MODULE.bazel", appModule)

	return served
}

func lockedAt(t *testing.T, name string) string {
	t.Helper()

	file, err := lock.Read(".")
	if err != nil {
		t.Fatal(err)
	}

	row, _ := file.Find(name)

	return row.Version
}

func leafIs(t *testing.T, want string) {
	t.Helper()

	if got := lockedAt(t, leafName); got != want {
		t.Fatalf("leaf is %q, want %q: %s", got, want, projectState(t))
	}
}

func freshClone(t *testing.T) {
	t.Helper()

	err := os.RemoveAll(".rtly")
	if err != nil {
		t.Fatal(err)
	}
}

func has(t *testing.T, text string, wants ...string) {
	t.Helper()

	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in %q", want, text)
		}
	}
}

func lacks(t *testing.T, text, unwanted string) {
	t.Helper()

	if strings.Contains(text, unwanted) {
		t.Errorf("%q in %q", unwanted, text)
	}
}

func TestEveryLockCommandWorksOnAFreshClone(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, item := range []struct { //nolint:paralleltest // t.Chdir
		lib  string
		leaf string
		args []string
	}{
		{ver100, ver200, []string{cmdFetch}},
		{ver100, ver200, []string{cmdFetch, flagLocked}},
		{ver100, ver200, []string{cmdLock}},
		{ver100, ver200, []string{cmdLock, flagCheck}},
		{ver100, ver200, []string{cmdVendor}},
		{ver100, ver200, []string{cmdList}},
		{ver100, ver200, []string{cmdTree}},
		{ver100, ver200, []string{cmdWhy, leafName}},
		{ver100, ver200, []string{cmdSBOM}},
		{ver100, ver200, []string{cmdLicenses}},
		{ver100, ver200, []string{cmdOutdated}},
		{ver100, ver200, []string{cmdAudit}},
		{ver100, ver200, []string{cmdAudit, flagFix}},
		{ver100, ver200, []string{cmdUpdate, flagDryRun}},
		{ver100, ver200, []string{cmdUpdate}},
		{ver110, ver200, []string{cmdUpdate, flagLatest}},
		{ver100, ver200, []string{cmdUpdate, leafName}},
		{ver100, ver200, []string{cmdAdd, "github.com/acme/minor"}},
		{"", ver200, []string{cmdRemove, libName}},
		{ver100, ver110, []string{cmdRemove, majorName}},
	} {
		t.Run(strings.Join(item.args, " "), func(t *testing.T) {
			settleHub(t)
			mustRun(t, cmdAdd, "github.com/acme/leaf@^1.0", lib100, majorName)
			leafIs(t, ver200)
			freshClone(t)

			mustRun(t, item.args...)
			leafIs(t, item.leaf)

			if got := lockedAt(t, libName); got != item.lib {
				t.Fatalf("lib is %q, want %q", got, item.lib)
			}

			mustRun(t, cmdFetch)
			mustRun(t, cmdFetch, flagLocked)
			mustRun(t, cmdVerify)
			freshClone(t)
			mustRun(t, cmdFetch, flagLocked)
		})
	}
}

func TestAFreshCloneFetchesOfflineFromVendor(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, "github.com/acme/leaf@^1.0", lib100, majorName)
	freshClone(t)

	mustRun(t, cmdFetch, flagOffline)
	leafIs(t, ver200)

	mustRun(t, cmdVendor)
	freshClone(t)
	mustRun(t, cmdFetch, flagOffline, flagLocked)
	mustRun(t, cmdLock, flagCheck)
	leafIs(t, ver200)
}

func TestVerifyOnAFreshCloneNamesFetch(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, majorName)
	freshClone(t)

	code, _, errText := runCLI(t, cmdVerify)
	if code == exitOK {
		t.Fatal(code)
	}

	has(t, errText, "is not installed: run rtly fetch")
}

func TestLockCheckSaysWhatOnlyFetchShows(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, "github.com/acme/leaf@^1.0", majorName)
	freshClone(t)
	has(t, mustRun(t, cmdLock, flagCheck), "github.com/acme/leaf 2.0.0 is above the range ^1.0")

	mustRun(t, cmdFetch)
	lacks(t, mustRun(t, cmdLock, flagCheck), "above the range")
}

func TestALiftOutlivesAnUpdateOfTheParent(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, args := range [][]string{{cmdUpdate}, {cmdUpdate, libName}, {cmdAdd, "github.com/acme/lib@" + ver110}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			served := settleHub(t)
			mustRun(t, cmdAdd, "github.com/acme/lib@^1.0.0")
			mustRun(t, cmdAdd, lib100)
			leafIs(t, ver100)
			writeFile(t, "rtly.toml", "dependencies = [\"github.com/acme/lib@^1.0.0\"]\n")

			served.Advisories = oldLeafSum
			out := mustRun(t, cmdAudit, flagFix)
			has(
				t,
				out,
				"Updated github.com/acme/leaf 1.0.0 to 2.0.0",
				"MODULE.bazel now asks for github.com/acme/leaf 2.0.0.",
			)
			leafIs(t, ver200)

			mustRun(t, args...)
			leafIs(t, ver200)
			has(
				t,
				projectState(t),
				"bazel_dep(name = \"rtly_github.com_acme_leaf\", version = \"2.0.0\")",
			)

			if got := lockedAt(t, libName); got != ver110 {
				t.Fatal(got)
			}

			mustRun(t, cmdAudit)
			freshClone(t)
			mustRun(t, cmdFetch, flagLocked)
		})
	}
}

func TestEveryMovedRowIsNamed(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, lib100)

	out := mustRun(t, cmdAdd, majorName, flagJSON)
	has(t, out, `"from": "1.0.0"`, `"to": "2.0.0"`, `"name": "github.com/acme/leaf"`)

	settleHub(t)
	mustRun(t, cmdAdd, "github.com/acme/leaf@^1.0", majorName)

	out = mustRun(t, cmdRemove, majorName)
	has(t, out, "Removed github.com/acme/major", "Downgraded github.com/acme/leaf 2.0.0 to 1.1.0")
	leafIs(t, ver110)
	mustRun(t, cmdLock, flagCheck)
}

func TestEveryMovedRowIsInTheJSON(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, "github.com/acme/leaf@^1.0", majorName)

	out := mustRun(t, cmdRemove, majorName, flagJSON)
	has(t, out, `"from": "2.0.0"`, `"to": "1.1.0"`)

	served := settleHub(t)
	mustRun(t, cmdAdd, "github.com/acme/lib@^1.0.0")

	served.Advisories = oldLeafSum
	out = mustRun(t, cmdAudit, flagFix, flagJSON)
	has(t, out, `"from": "1.0.0"`, `"to": "2.0.0"`)

	settleHub(t)
	mustRun(t, cmdAdd, lib100)
	writeFile(
		t,
		"rtly.toml",
		"dependencies = [\"github.com/acme/leaf@^2.0\", \"github.com/acme/lib@=1.0.0\"]\n",
	)

	has(t, mustRun(t, cmdLock, flagJSON), "Moved github.com/acme/leaf 1.0.0 to 2.0.0")
	mustRun(t, cmdLock, flagCheck)
}

func TestAPinAndBazelAgree(t *testing.T) { //nolint:paralleltest // t.Chdir
	const held = "single_version_override(module_name = \"rtly_github.com_acme_leaf\", version = "

	settleHub(t)
	mustRun(t, cmdAdd, "github.com/acme/leaf@="+ver100)
	lacks(t, projectState(t), held)

	out := mustRun(t, cmdAdd, majorName)
	has(
		t,
		out,
		"MODULE.bazel now has a single_version_override that keeps github.com/acme/leaf at 1.0.0, "+
			"since github.com/acme/major@1.0.0 asks for 2.0.0.",
	)
	leafIs(t, ver100)
	has(t, projectState(t), held+"\"1.0.0\")")

	out = mustRun(t, cmdVerify) + mustRun(t, cmdAudit) + mustRun(t, cmdFetch)
	lacks(t, out, "Warning")
	mustRun(t, cmdLock, flagCheck)

	mustRun(t, cmdAdd, "github.com/acme/leaf@="+ver110)
	has(t, projectState(t), held+"\"1.1.0\")")
	lacks(t, projectState(t), held+"\"1.0.0\")")

	writeFile(t, "MODULE.bazel", strings.Replace(
		readText(t, "MODULE.bazel"), held+"\"1.1.0\")\n", "", 1,
	))

	has(t, mustRun(t, cmdFetch), "MODULE.bazel lacks the single_version_override")
	has(t, mustRun(t, cmdVerify), "Bazel builds github.com/acme/leaf 2.0.0 and not 1.1.0")

	code, _, _ := runCLI(t, cmdLock, flagCheck)
	if code != exitRefused {
		t.Fatal(code)
	}

	mustRun(t, cmdLock)
	has(t, projectState(t), held+"\"1.1.0\")")

	mustRun(t, cmdRemove, majorName)
	lacks(t, projectState(t), held)
	leafIs(t, ver110)
	mustRun(t, cmdVerify)
}

func TestUpdateSaysWhatRtlyLockHolds(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, "github.com/acme/leaf@^1.0", "github.com/acme/pre")

	for _, args := range [][]string{
		{cmdUpdate}, {cmdUpdate, flagDryRun}, {cmdUpdate, flagLatest}, {cmdUpdate, leafName},
	} {
		out := mustRun(t, args...)
		has(
			t,
			out,
			"github.com/acme/leaf stays at 3.0.0-rc.1, since github.com/acme/pre@1.0.0 asks for 3.0.0-rc.1.",
		)
		lacks(t, out, "pdated github.com/acme/leaf")
		has(t, mustRun(t, append(slices.Clone(args), flagJSON)...), `"updated": []`)
		has(t, projectState(t), "github.com/acme/leaf@^1.0\"")
		leafIs(t, verPre)
	}
}

func TestAYankedPinStaysAndTheRestMoves(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := settleHub(t)
	mustRun(t, cmdAdd, "github.com/acme/leaf@="+ver100, "github.com/acme/lib@^1.0.0")
	writeFile(
		t,
		"rtly.toml",
		"dependencies = [\"github.com/acme/leaf@=1.0.0\", \"github.com/acme/lib@^1.0.0\"]\n",
	)
	mustRun(t, cmdAdd, lib100)
	writeFile(
		t,
		"rtly.toml",
		"dependencies = [\"github.com/acme/leaf@=1.0.0\", \"github.com/acme/lib@^1.0.0\"]\n",
	)

	served.Mutate = func(path string, body []byte) []byte {
		if path != "/index/github.com/acme/leaf" {
			return body
		}

		lines := strings.Split(string(body), "\n")
		for i, line := range lines {
			if strings.Contains(line, `"1.0.0"`) {
				lines[i] = strings.Replace(line, `"yanked":false`, `"yanked":true`, 1)
			}
		}

		return []byte(strings.Join(lines, "\n"))
	}

	out := mustRun(t, cmdUpdate)
	has(
		t,
		out,
		"Warning: every version of github.com/acme/leaf that fits =1.0.0 is yanked or missing. It stays at 1.0.0: "+
			"rtly update --latest github.com/acme/leaf takes 2.0.0.",
		"Updated github.com/acme/lib 1.0.0 to 1.1.0",
	)
	leafIs(t, ver100)

	freshClone(t)
	mustRun(t, cmdLock)
	mustRun(t, cmdAdd, leafName)
	leafIs(t, ver100)

	mustRun(t, cmdUpdate, flagLatest, leafName)
	leafIs(t, ver200)
	has(t, projectState(t), "github.com/acme/leaf@=2.0.0")
}

func TestRemoveTakesTheLiftedDepOutOfBazel(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, lib100)
	mustRun(t, cmdUpdate, leafName)
	has(t, projectState(t), "rtly_github.com_acme_leaf")
	mustRun(t, cmdRemove, libName)
	lacks(t, projectState(t), "rtly_github.com_acme_leaf")
}

func TestTheWarningNamesEveryLoser(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, "github.com/acme/leaf@^1.0")
	mustRun(t, cmdAdd, lib100)

	has(
		t,
		mustRun(t, cmdAdd, majorName),
		"Warning: github.com/acme/leaf is needed in different versions: "+
			"github.com/acme/lib@1.0.0 asks for 1.0.0, you ask for ^1.0 and github.com/acme/major@1.0.0 asks for 2.0.0. "+
			"rtly takes 2.0.0.",
	)
}

func TestAMixedLockIsSaidOnce(t *testing.T) { //nolint:paralleltest // t.Chdir
	const line = "rtly 0.11.0 and older cannot work on this rtly.lock"

	settleHub(t)
	lacks(t, mustRun(t, cmdAdd, lib100), line)
	has(t, mustRun(t, cmdAdd, "github.com/acme/minor"), line)
	lacks(t, mustRun(t, cmdAdd, majorName), line)
}

func TestALockFrom0110StaysByteForByte(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, lib100)
	writeFile(t, "rtly.toml", "dependencies = [\"github.com/acme/lib@=1.0.0\"]\n")

	file, err := lock.Parse([]byte(readText(t, lock.FileName)))
	if err != nil {
		t.Fatal(err)
	}

	before := string(file.Encode())
	writeFile(t, lock.FileName, before)

	for _, args := range [][]string{
		{cmdFetch},
		{cmdFetch, flagLocked},
		{cmdLock},
		{cmdLock, flagCheck},
		{cmdUpdate},
		{cmdAudit, flagFix},
		{cmdVendor},
		{cmdOutdated},
		{cmdAdd, lib100},
	} {
		freshClone(t)
		mustRun(t, args...)

		if after := readText(t, lock.FileName); after != before {
			t.Fatalf("%v: %s", args, after)
		}
	}
}
