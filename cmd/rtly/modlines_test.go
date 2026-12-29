package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
)

//nolint:gocritic // nonamedreturns forbids the names it asks for
func twoLeaves(t *testing.T) (*fetchtest.Hub, string) {
	t.Helper()

	served := fetchtest.NewWith(t, "acme", "leaf", releasesOf(map[string][]byte{
		ver100: fetchtest.TarManifest(t, "module a\n", "{}"), ver110: newerLeaf(t),
	}))
	served.AddReleases(t, libName, releasesOf(map[string][]byte{ver100: depTar(t, ver100)}))
	runHub(t, served)
	writeFile(t, moduleFile, appModule)
	mustRun(t, cmdAdd, libName)

	file, err := lock.Read(".")
	if err != nil {
		t.Fatal(err)
	}

	row, _ := file.Find(leafName)

	return served, row.ModuleName()
}

func newerLeaf(t *testing.T) []byte {
	t.Helper()

	return fetchtest.TarManifest(t, "module b\n", "{}")
}

func askLine(t *testing.T, name, version string) string {
	t.Helper()

	file, err := lock.Read(".")
	if err != nil {
		t.Fatal(err)
	}

	row, _ := file.Find(name)
	old := fmt.Sprintf("bazel_dep(name = %q, version = %q)", row.ModuleName(), row.Version)
	line := fmt.Sprintf("bazel_dep(name = %q, version = %q)", row.ModuleName(), version)
	text := read(t, moduleFile)

	if strings.Contains(text, old) {
		writeFile(t, moduleFile, strings.Replace(text, old, line, 1))
	} else {
		writeFile(t, moduleFile, text+line+"\n")
	}

	return line
}

func TestLockTakesANewerLine(t *testing.T) { //nolint:paralleltest // t.Chdir
	twoLeaves(t)

	line := askLine(t, leafName, ver110)

	check := mustRun(t, cmdLock, flagCheck)
	has(t, check, "asks for "+leafName+" "+ver110+" and rtly.lock has "+ver100,
		"to take "+ver110+" into rtly.lock")

	out := mustRun(t, cmdLock)
	has(t, out, leafName+": "+ver100+" -> "+ver110+", from MODULE.bazel")
	leafIs(t, ver110)
	has(t, read(t, moduleFile), line)

	has(t, mustRun(t, cmdLock), "rtly.lock is up to date.")
	leafIs(t, ver110)
	has(t, read(t, moduleFile), line)
}

func TestLockKeepsALineItCannotTake(t *testing.T) { //nolint:paralleltest // t.Chdir
	twoLeaves(t)

	line := askLine(t, leafName, "1.9.0")

	out := mustRun(t, cmdLock)
	has(t, out, "asks for "+leafName+" 1.9.0 and rtly.lock has "+ver100, "The line stays",
		`set it to "1.0.0" and run rtly lock`)
	leafIs(t, ver100)
	has(t, read(t, moduleFile), line)
}

func TestLockRaisesAnOlderLine(t *testing.T) { //nolint:paralleltest // t.Chdir
	twoLeaves(t)
	askLine(t, leafName, "0.9.0")

	out := mustRun(t, cmdLock)
	has(t, out, "MODULE.bazel asked for "+leafName+" 0.9.0 and now asks for "+ver100+".")
	lacks(t, out, "now asks for "+leafName)
	leafIs(t, ver100)
}

func TestLockLeavesAnOverriddenModule(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, form := range []string{ //nolint:paralleltest // t.Chdir
		"single_version_override(module_name = %q, version = \"1.1.0\")\n",
		"multiple_version_override(module_name = %q, versions = [\"1.0.0\", \"1.1.0\"])\n",
		"archive_override(module_name = %q, urls = [\"https://example.com/leaf.tar.gz\"])\n",
		"git_override(module_name = %q, remote = \"https://example.com/leaf.git\", commit = \"abc\")\n",
		"local_path_override(module_name = %q, path = \"../leaf\")\n",
	} {
		kind, _, _ := strings.Cut(form, "(")
		t.Run(kind, func(t *testing.T) {
			_, module := twoLeaves(t)

			askLine(t, leafName, ver110)
			writeFile(t, moduleFile, read(t, moduleFile)+fmt.Sprintf(form, module))
			want := read(t, moduleFile)

			lacks(t, mustRun(t, cmdLock, flagCheck), "asks for "+leafName)
			mustRun(t, cmdLock)
			leafIs(t, ver100)

			if got := read(t, moduleFile); got != want {
				t.Errorf("MODULE.bazel changed:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestUpdateSaysTheLineItLowers(t *testing.T) { //nolint:paralleltest // t.Chdir
	served, _ := twoLeaves(t)

	askLine(t, leafName, "1.5.0")
	served.AddReleases(t, libName, releasesOf(map[string][]byte{
		ver100: depTar(t, ver100), ver110: depTar(t, ver100),
	}))

	out := mustRun(t, cmdUpdate)
	has(t, out, "MODULE.bazel asked for "+leafName+" 1.5.0 and now asks for "+ver100+".")
	lacks(t, out, "asked for "+libName)
}

func TestLockTakesANewerDirectLineInRange(t *testing.T) { //nolint:paralleltest // t.Chdir
	served, _ := twoLeaves(t)
	served.AddReleases(t, libName, releasesOf(map[string][]byte{
		ver100: depTar(t, ver100), ver110: depTar(t, ver100),
	}))

	line := askLine(t, libName, ver110)

	out := mustRun(t, cmdLock)
	has(t, out, libName+": "+ver100+" -> "+ver110+", from MODULE.bazel")
	has(t, read(t, moduleFile), line)

	if got := lockedAt(t, libName); got != ver110 {
		t.Fatal(got)
	}
}

func TestLockFailsOnALogThatChanged(t *testing.T) { //nolint:paralleltest // t.Chdir
	served, _ := twoLeaves(t)

	askLine(t, leafName, ver110)
	module, locked := read(t, moduleFile), read(t, lock.FileName)

	served.Rewrite(t)

	code, out, errText := runCLI(t, cmdLock)
	if code != exitVerify {
		t.Fatal(code, out, errText)
	}

	lacks(t, out, "up to date")
	lacks(t, out, "The line stays")

	if read(t, moduleFile) != module || read(t, lock.FileName) != locked {
		t.Fatal("the project changed", out)
	}
}

func TestCtrlCEndsALockThatTakesALine(t *testing.T) { //nolint:paralleltest // t.Chdir
	served, _ := twoLeaves(t)

	askLine(t, leafName, ver110)

	ctx, stop := context.WithCancel(context.Background())
	defer stop()

	sum := sha256.Sum256(newerLeaf(t))
	inner := served.Server.Config.Handler
	served.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			if strings.HasSuffix(req.URL.Path, hex.EncodeToString(sum[:])) {
				stop()
				<-req.Context().Done()

				return
			}

			inner.ServeHTTP(resp, req)
		},
	)

	code, out, errText := runCLIIn(ctx, t, cmdLock)
	if code == exitOK || ctx.Err() == nil {
		t.Fatal(code, out, errText)
	}

	lacks(t, out, "up to date")
	lacks(t, out, "The line stays")
	leafIs(t, ver100)
}

func TestLockWarnsAboutWhatANewerLineBrings(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := fetchtest.NewWith(t, "acme", "leaf", map[string]fetchtest.Release{
		ver100: {
			Time:   time.Time{},
			Claims: provedClaims,
			Data:   fetchtest.TarManifest(t, "module a\n", "{}"),
		},
		ver110: {Time: time.Time{}, Claims: assumedClaims, Data: newerLeaf(t)},
	})
	served.AddReleases(t, libName, releasesOf(map[string][]byte{ver100: depTar(t, ver100)}))
	runHub(t, served)
	writeFile(t, moduleFile, appModule)
	mustRun(t, cmdAdd, libName)
	served.Yank(leafName, ver110)
	askLine(t, leafName, ver110)

	has(t, mustRun(t, cmdLock),
		leafName+": "+ver100+" -> "+ver110+", from MODULE.bazel",
		"Warning: "+leafName+" "+ver110+" weakens a contract (1 change)",
		"Warning: "+leafName+" "+ver110+" is yanked")
}

func TestALineThatCannotBeTakenNamesTheWayBack(t *testing.T) { //nolint:paralleltest // t.Chdir
	twoLeaves(t)

	line := askLine(t, libName, "1.9.0")
	back := strings.Replace(line, "1.9.0", ver100, 1)

	has(t, mustRun(t, cmdLock), "The line stays")
	has(t, mustRun(t, cmdLock, flagCheck), "set the line back to "+back)

	code, out, errText := runCLI(t, cmdVerify)
	if code != exitVerify {
		t.Fatal(code, out, errText)
	}

	has(t, out+errText, "set it back to "+back)

	writeFile(t, moduleFile, strings.Replace(read(t, moduleFile), line, back, 1))
	mustRun(t, cmdVerify)
}

func TestLockSaysTheRangeAnIndirectLineLeaves(t *testing.T) { //nolint:paralleltest // t.Chdir
	const oneName = "github.com/acme/one"

	said := func(args ...string) string {
		served := fetchtest.NewWith(t, "acme", "one", releasesOf(map[string][]byte{
			ver100: fetchtest.TarManifest(t, "module a\n", "{}"),
			ver200: fetchtest.TarManifest(t, "module c\n", "{}"),
		}))
		served.AddReleases(t, leafName, releasesOf(map[string][]byte{
			ver100: needing(t, oneName, ver100), ver110: needing(t, oneName, ver200),
		}))
		served.AddReleases(t, libName, releasesOf(map[string][]byte{ver100: depTar(t, ver100)}))
		runHub(t, served)
		writeFile(t, moduleFile, appModule)
		mustRun(t, cmdAdd, oneName+"@^1")
		mustRun(t, cmdAdd, libName)

		if args[0] == cmdLock {
			askLine(t, leafName, ver110)
		}

		out := mustRun(t, args...)

		for line := range strings.SplitSeq(out, "\n") {
			if strings.Contains(line, "needed in") {
				return line
			}
		}

		t.Fatal(args, out)

		return ""
	}

	added := said(cmdAdd, leafName+"@"+ver110)
	if locked := said(cmdLock); locked != added {
		t.Fatalf("lock says %q and add says %q", locked, added)
	}
}

func needing(t *testing.T, name, version string) []byte {
	t.Helper()

	return fetchtest.TarManifest(
		t, "module n"+version+"\n", `{"deps":[{"name":"`+name+`","version":"`+version+`"}]}`,
	)
}
