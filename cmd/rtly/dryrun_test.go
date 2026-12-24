package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/pack"
)

func dryProject(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("PATH", "")
	t.Setenv("RTLY_HUB", deadAddress)
	put(t, "README.md", "# A library\n\nA library of things.\n")
}

func TestDryRunNeedsNoLoginToolchainOrHub(t *testing.T) { //nolint:paralleltest // t.Chdir
	dryProject(t)
	put(t, "rattlery.json", manifestText(t, anyName, anyVersion))

	code, out, errOut := runCLI(t, cmdPublish, flagDryRun)
	if code != exitOK || !strings.Contains(out, "README.md") || !strings.Contains(out, anyName) ||
		!strings.Contains(out, "nothing was sent") || !strings.Contains(out, "Claims: none") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}

	code, out, errOut = runCLI(t, cmdPublish, flagDryRun, flagJSON)
	if code != exitOK || !strings.Contains(out, `"dry_run": true`) ||
		!strings.Contains(out, `"path": "README.md"`) {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
}

func TestDryRunListsFilesBesideItsProblems(t *testing.T) { //nolint:paralleltest // t.Chdir
	dryProject(t)

	code, out, errOut := runCLI(t, cmdPublish, flagDryRun)
	if code != exitRefused || !strings.Contains(out, "README.md") ||
		!strings.Contains(errOut, "run rtly init") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
}

func TestDryRunWarnsAboutThePlaceholderDescription(t *testing.T) { //nolint:paralleltest // t.Chdir
	dryProject(t)
	text := manifestText(t, anyName, anyVersion)
	put(t, "rattlery.json", strings.Replace(text, "Library", newDescription, 1))

	code, out, errOut := runCLI(t, cmdPublish, flagDryRun)
	if code != exitOK || !strings.Contains(out+errOut, "placeholder rtly new wrote") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
}

func TestLongDescriptionIsCutNotRefused(t *testing.T) { //nolint:paralleltest // t.Chdir
	dryProject(t)

	long := "Short one. " + strings.Repeat("word ", 60)
	text := manifestText(t, anyName, anyVersion)
	start := strings.Index(text, `"description":"`) + len(`"description":"`)
	end := start + strings.IndexByte(text[start:], '"')
	put(t, "rattlery.json", text[:start]+long+text[end:])

	code, out, errOut := runCLI(t, cmdPublish, flagDryRun)
	if code != exitOK || !strings.Contains(out, "Description: Short one.\n") ||
		strings.Count(out, pack.CutNote) != 1 {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}

	code, out, errOut = runCLI(t, cmdInit, flagDescription, long, flagToolchain, newestHash)
	if code != exitOK || !strings.Contains(out, "description Short one.\n") ||
		strings.Count(out, pack.CutNote) != 1 {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
}

func TestInitNamesTheFlagAndTheFolder(t *testing.T) { //nolint:paralleltest // t.Chdir
	dryProject(t)

	code, _, errOut := runCLI(t, cmdInit, "nosuchdir")
	if code != exitUsage || !strings.Contains(errOut, "there is no folder nosuchdir") {
		t.Fatalf("code %d, err %q", code, errOut)
	}

	code, out, errOut := runCLI(
		t,
		cmdInit,
		"--name",
		"GitHub.com/Acme/Fresh",
		flagDescription,
		"",
		flagLicense,
		"Foo",
		flagToolchain,
		newestHash,
	)
	if code == exitOK || !strings.Contains(errOut, "--license is not valid") ||
		!strings.Contains(
			out,
			"became github.com/acme/fresh",
		) || !strings.Contains(out, "--description is empty") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
}

func TestInitCITwiceSucceedsAndNamesTheTag(t *testing.T) { //nolint:paralleltest // t.Chdir
	toolchainHub(t)

	args := []string{
		cmdInit,
		flagCI,
		"--name",
		anyName,
		flagDescription,
		"A library.",
		flagLicense,
		newLicense,
	}
	for range 2 {
		code, out, errOut := runCLI(t, args...)
		if code != exitOK || !strings.Contains(out, "push the tag v0.1.0") {
			t.Fatalf("code %d, out %q, err %q", code, out, errOut)
		}
	}

	_, err := os.Stat(".github/workflows/rattlery.yml")
	if err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowUsesTheRtlyThatWroteIt(t *testing.T) { //nolint:paralleltest // t.Setenv
	releasesAt(t)

	const own123 = "1.2.3"

	for own, want := range map[string]string{own123: own123, "v" + own123: own123, "dev": "9.9.9"} {
		got, err := workflowRelease(context.Background(), own)
		if err != nil || got != want {
			t.Errorf("%s: %q, %v", own, got, err)
		}
	}
}

func TestInfoShowsYankAndImportInWords(t *testing.T) {
	t.Parallel()

	var out strings.Builder

	reply := new(infoReply)
	reply.Name, reply.Version, reply.Yanked = anyName, anyVersion, true
	reply.Publisher, reply.Origin = "github:import:github:1", "imported from "+anyName
	reply.Libraries = []hubLibrary{{Name: "", Proved: 1, Total: 1}}
	printInfo(&out, reply)

	got := out.String()
	if !strings.Contains(got, "\nYanked:") || !strings.Contains(got, "\n  1 of 1 proved") ||
		!strings.Contains(
			got,
			"Publisher: imported from",
		) || strings.Contains(got, "import:github") {
		t.Fatal(got)
	}
}

func TestDiffListsPublishedVersions(t *testing.T) {
	t.Parallel()

	hub := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Claims: `{"properties":[]}`, Data: fetchtest.Tar(t), Time: time.Time{}},
	})

	_, err := compare(context.Background(), hub.Client(),
		fetch.Spec{Owner: keyOwner, Name: "lib", Version: ""}, ver100, "9.9.9")
	if err == nil || !strings.Contains(err.Error(), "published: "+ver100) {
		t.Fatal(err)
	}
}
