package main

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func ownBin(t *testing.T) context.Context {
	t.Helper()

	_, ctx := installSetup(t, "")
	rtlyIn(ctx, t, exitOK, cmdNew, ownApp, flagBin)
	t.Chdir(ownApp)

	return labelled(ctx, t, nil, "//:"+ownApp)
}

func TestBuildAndRunSayAFolderIsMissing(t *testing.T) { //nolint:paralleltest // t.Chdir
	ctx := ownBin(t)

	for _, word := range []string{"nosuch", "github.com/acme/widgets", "onlyprogram"} {
		has(t, rtlyIn(ctx, t, exitUsage, cmdBuild, word),
			"no folder "+word, "rtly build --bin <name>")
	}

	has(t, rtlyIn(ctx, t, exitUsage, cmdRun, "./nosuch"), "no folder ./nosuch")
}

func TestBuildTakesOffline(t *testing.T) { //nolint:paralleltest // t.Chdir
	has(t, rtlyIn(ownBin(t), t, exitOK, cmdBuild, flagOffline), "Built ")
}

func TestRunOfAWordInAProjectNamesTheDashes(t *testing.T) { //nolint:paralleltest // t.Chdir
	has(t, rtlyIn(ownBin(t), t, exitUsage, cmdRun, "world"), "rtly run -- world")
}

func TestShortNameHintRepeatsWhatWasTyped(t *testing.T) { //nolint:paralleltest // t.Chdir
	replyHub(t, `{"packages":[{"owner":"github.com/rattlery","name":"hex"}],"total":1}`)

	const full = "github.com/rattlery/hex"

	for typed, want := range map[string][]string{
		"key require " + full:                                 {cmdKey, "require", shortName},
		"override " + full + " ../hex":                        {cmdOverride, shortName, "../hex"},
		"yank " + full + "@1.0.0 --reason \"" + spaced + "\"": {cmdYank, "hex@1.0.0", flagReason, spaced},
		"info " + full + "@1.2.0":                             {cmdInfo, "hex@1.2.0"},
	} {
		code, out, errText := runCLI(t, want...)
		if code != exitUsage || !strings.Contains(out+errText, "Run: rtly "+typed+"\n") {
			t.Error(typed, code, out, errText)
		}
	}
}

func TestTheRatingsLineComesOnce(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := offLogHub(t)
	served.AddPackage(t, "acme", "other",
		map[string][]byte{ver100: fetchtest.TarManifest(t, "other\n", `{"deps":[]}`)})

	const line = "rtly help trust explains these ratings."

	added := mustRun(t, cmdAdd, "github.com/acme/leaf2", "github.com/acme/other")
	if strings.Count(added, line) != 1 {
		t.Error(added)
	}

	err := os.RemoveAll(packagesDir)
	if err != nil {
		t.Fatal(err)
	}

	fetched := mustRun(t, cmdFetch)
	if strings.Count(fetched, line) != 1 {
		t.Error(fetched)
	}
}
