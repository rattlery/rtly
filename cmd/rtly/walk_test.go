package main

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/pack"
)

var saidStep = regexp.MustCompile(
	`git push origin v[\w.-]*\w|push the tag v[\w.-]*\w|rtly bump patch|--version \d[\d.]*`,
)

func commitAll(t *testing.T) {
	t.Helper()
	git(t, "add", "-A")
	git(t, "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "x")
}

func tagHere(t *testing.T, tag string) {
	t.Helper()
	git(t, "tag", "--no-sign", "-f", tag)
}

// saidNext is the step that init, the dry run and publish name, which has to be the same one.
func saidNext(t *testing.T, deps env, out *strings.Builder) string {
	t.Helper()

	err := prepareHere(deps)
	if err == nil {
		t.Fatal("publish ran on a machine that cannot")
	}

	man, ok := statedManifest(".")
	if !ok {
		t.Fatal("no version stated")
	}

	out.Reset()
	sayNext(context.Background(), deps, project{
		dir: ".", name: man.Name, version: man.Version, written: true,
	})

	initSaid := out.String()

	out.Reset()
	dryRunFindings(context.Background(), deps, pack.NewListing("."), nil,
		func([]byte) []string { return nil })

	said := []string{err.Error(), initSaid, out.String()}
	step := strings.TrimPrefix(saidStep.FindString(said[0]), "push the tag ")

	for _, one := range said {
		if got := strings.TrimPrefix(saidStep.FindString(one), "push the tag "); got != step {
			t.Fatalf("not one step: %q", said)
		}
	}

	return step
}

func statedVersion(t *testing.T) string {
	t.Helper()

	man, ok := statedManifest(".")
	if !ok {
		t.Fatal("no version stated")
	}

	return man.Version
}

type walkState struct {
	arrange func(t *testing.T)
	version string
}

func tagged(tag string) func(t *testing.T) {
	return func(t *testing.T) {
		t.Helper()
		commitAll(t)
		tagHere(t, tag)
	}
}

func walkStates() map[string]walkState {
	behind := func(t *testing.T) {
		t.Helper()
		tagged("v" + nextPatch)(t)
		commitAll(t)
	}
	beforeCI := func(t *testing.T) {
		t.Helper()
		git(t, "commit", "-q", "--allow-empty", "--no-gpg-sign", "-m", "x")
		tagHere(t, "v"+nextPatch)
	}
	beforeBump := func(t *testing.T) {
		t.Helper()
		commitAll(t)
		put(t, pack.ManifestFile, manifestText(t, libName, "0.1.2"))
		tagHere(t, "v0.1.2")
	}

	return map[string]walkState{
		"untagged":            {commitAll, nextPatch},
		"tagged, unpushed":    {tagged("v" + nextPatch), nextPatch},
		"tag behind":          {behind, nextPatch},
		"the hub holds it":    {commitAll, takenVersion},
		"a preview tag":       {tagged("v0.1.0-preview.1"), takenVersion},
		"a newer tag":         {tagged("v0.2.1"), takenVersion},
		"tag before the CI":   {beforeCI, nextPatch},
		"tag before the bump": {beforeBump, nextPatch},
	}
}

// walk does what each answer says until only a push is left.
func walk(t *testing.T, deps env, out *strings.Builder) {
	t.Helper()

	for range 3 {
		step := saidNext(t, deps, out)

		switch {
		case strings.HasPrefix(step, "git push origin "), strings.HasPrefix(step, "v"):
			return
		case step == "rtly bump patch":
			err := bumpCmd(t.Context(), deps, []string{"patch"})
			if err != nil {
				t.Fatal(err)
			}
		case strings.HasPrefix(step, "--version "):
			put(t, pack.ManifestFile,
				manifestText(t, "acme/other", strings.TrimPrefix(step, "--version ")))
		default:
			t.Fatalf("no step to take: %q", step)
		}

		commitAll(t)
		tagHere(t, "v"+statedVersion(t))
	}

	t.Fatal("still no push after three steps")
}

func TestDoingTheNextStepEndsAtAPush(t *testing.T) { //nolint:paralleltest // t.Chdir
	for name, one := range walkStates() { //nolint:paralleltest // t.Chdir
		t.Run(name, func(t *testing.T) {
			_, _, deps := bumpProject(t, one.version, "")
			out := &strings.Builder{}
			deps.stdout = out

			if strings.HasSuffix(name, " tag") {
				put(t, pack.ManifestFile, manifestText(t, "acme/other", one.version))
			}

			put(t, ".github/workflows/rattlery.yml", writtenCI)
			put(t, moduleFile, "module(name = \"lib\")\nbazel_dep(name = \"rattle\")\n")
			put(t, buildBazel, "load(\"@rattle//bazel:rules.bzl\", \"rattle_library\")\n"+
				"rattle_library(name = \"lib\")\n")
			put(t, srcLib, "x")
			git(t, "init", "-q")
			git(t, "config", "user.name", "t")
			git(t, "config", "user.email", "t@example.invalid")
			one.arrange(t)
			walk(t, deps, out)
		})
	}
}
