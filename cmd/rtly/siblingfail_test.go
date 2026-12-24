package main

import (
	"bytes"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/pack"
)

const (
	siblingName = "github.com/acme/" + base
)

func siblingHub(t *testing.T, released map[string]string) *allHub {
	t.Helper()

	fake := &allHub{
		sent: 0, refused: 0, unlogged: 0, down: "", released: released,
		status: 0, lists: "",
	}
	allRepo(t, fake)

	return fake
}

func TestPublishStopsWhenASiblingCannotBeLookedUp(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := siblingHub(t, nil)
	fake.down = "/index/" + siblingName

	takeFromFolder(t, base)

	before := appManifest(t)

	for _, args := range [][]string{{flagYes, appDir}, {flagAll, flagYes}} {
		sent := fake.sent
		code, out := publishHere(t, args...)

		if code == exitOK || (len(args) == 2 && args[1] == appDir && fake.sent != sent) {
			t.Fatal(args, code, fake.sent, out)
		}

		said(t, out, "the dependency "+siblingName+"@1.0.0 could not be looked up")

		if appManifest(t) != before {
			t.Fatal(args, appManifest(t))
		}
	}
}

func TestPublishSaysToMoveAnIncludedSibling(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := siblingHub(t, nil)
	takeFromFolder(t, base)
	put(t, filepath.Join(appDir, "deps.MODULE.bazel"),
		"bazel_dep(name = \"zbase\")\n"+
			"local_path_override(module_name = \"zbase\", path = \"../zbase\")\n")
	put(t, filepath.Join(appDir, moduleFile),
		"module(name = \"app\")\ninclude(\"//:deps.MODULE.bazel\")\n")

	_, out := publishHere(t, flagAll)
	said(t, out, "from the included file into MODULE.bazel")

	if fake.sent != 0 {
		t.Fatal(fake.sent, out)
	}
}

//nolint:paralleltest // t.Chdir
func TestPublishAllRestoresTheManifestOfAFailedPackage(t *testing.T) {
	fake := siblingHub(t, nil)
	// zbase is uploaded first, app second.
	fake.refused = 2

	takeFromFolder(t, base)

	before := appManifest(t)

	code, out := publishHere(t, flagAll, flagYes)
	if code == exitOK || appManifest(t) != before {
		t.Fatal(code, out, appManifest(t))
	}

	said(t, out, allApp+" 1.0.0: failed")
}

func TestPublishSaysToPublishNoSiblingTwice(t *testing.T) { //nolint:paralleltest // t.Chdir
	older := strings.Replace(
		indexRow(siblingName, strings.Repeat("a", 64)), `"vers":"1.0.0"`, `"vers":"0.9.0"`, 1)

	for _, one := range []struct { //nolint:paralleltest // t.Chdir
		released map[string]string
		args     []string
	}{
		{released: nil, args: []string{flagAll}},
		{released: map[string]string{siblingName: older}, args: []string{flagDryRun, appDir}},
	} {
		t.Run(one.args[0], func(t *testing.T) {
			siblingHub(t, one.released)
			takeFromFolder(t, "other")

			_, out := publishHere(t, one.args...)
			said(t, out, "run rtly add "+siblingName+" here")

			if strings.Contains(out, "publish "+siblingName+" first") {
				t.Fatal(out)
			}
		})
	}
}

func TestPublishAllTrustsWhatItJustSent(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := siblingHub(t, map[string]string{})
	// The hub lists the upload at once, and no log it can show covers it yet.
	fake.lists = indexRow(siblingName, strings.Repeat("a", 64))

	takeFromFolder(t, base)

	code, out := publishHere(t, flagAll, flagYes)
	if code != exitOK || fake.sent != 3 || !strings.Contains(appManifest(t), siblingName) ||
		strings.Contains(out, "goes up without") {
		t.Fatal(code, fake.sent, out, appManifest(t))
	}
}

func TestPublishAllKeepsAnUnprovenUpload(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := siblingHub(t, nil)
	// zbase is uploaded first, app second, and only the log check of app fails.
	fake.unlogged = 2

	takeFromFolder(t, base)

	code, out := publishHere(t, flagAll, flagYes)
	if code == exitOK || !strings.Contains(appManifest(t), siblingName) {
		t.Fatal(code, out, appManifest(t))
	}
}

// editWhileAsked changes app/rattlery.json while the prompt is open, then says no.
type editWhileAsked struct {
	t    *testing.T
	done bool
}

func (e *editWhileAsked) Read(into []byte) (int, error) {
	if e.done {
		return 0, io.EOF
	}

	e.done = true
	put(e.t, filepath.Join(appDir, pack.ManifestFile),
		strings.Replace(appManifest(e.t), "MIT", "Apache-2.0", 1))

	return copy(into, "n\n"), nil
}

func TestAnEditMadeAtThePromptSurvives(t *testing.T) { //nolint:paralleltest // t.Chdir
	siblingHub(t, nil)
	takeFromFolder(t, base)

	var buf bytes.Buffer

	asked := &editWhileAsked{t: t, done: false}
	code := publishAsLinux(t.Context(), asked, &buf, &buf, flagAll)

	if code == exitOK || !asked.done || !strings.Contains(appManifest(t), "Apache-2.0") {
		t.Fatal(code, buf.String(), appManifest(t))
	}
}

func TestPublishStopsAtASiblingItCannotCheck(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := siblingHub(t, nil)
	fake.down, fake.status = "/index/"+siblingName, http.StatusForbidden

	takeFromFolder(t, base)

	code, out := publishHere(t, flagYes, appDir)
	if code == exitOK || fake.sent != 0 {
		t.Fatal(code, fake.sent, out)
	}

	said(t, out, "the dependency "+siblingName+"@1.0.0 could not be looked up", "403")
}

func TestPublishGoesOnWithoutAnIncompleteSibling(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := siblingHub(t, nil)
	takeFromFolder(t, base)
	put(t, filepath.Join(base, pack.ManifestFile), `{"name":"github.com/acme/zbase"}`)

	code, out := publishHere(t, flagYes, appDir)
	if code != exitOK || fake.sent != 1 {
		t.Fatal(code, fake.sent, out)
	}

	said(t, out, "goes up without the dependency in", base, pack.ManifestFile+" is wrong")
}

func TestPublishAllGoesOnWithoutAnIncompleteSibling(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := siblingHub(t, nil)
	takeFromFolder(t, base)
	put(t, filepath.Join(base, pack.ManifestFile), `{"name":"github.com/acme/zbase"}`)

	code, out := publishHere(t, flagAll, flagYes)
	// app and lone go up, zbase cannot.
	if code == exitOK || fake.sent != 2 {
		t.Fatal(code, fake.sent, out)
	}

	said(t, out, "goes up without the dependency in", "zbase: cannot publish")
}
