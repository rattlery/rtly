package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/pack"
)

const takenVersion = "0.1.0"

// bumpProject is a project at version, with MODULE.bazel at module, and a hub holding 0.1.0.
func bumpProject(t *testing.T, version, module string) (*fetchtest.Hub, *strings.Builder, env) {
	t.Helper()
	t.Chdir(t.TempDir())
	put(t, pack.ManifestFile, manifestText(t, libName, version))
	put(t, "README.md", "# A library\n")

	if module != "" {
		put(t, moduleFile, "module(name = \"lib\", version = \""+module+"\")\n")
	}

	live := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		takenVersion: {Time: time.Now(), Claims: provedClaims, Data: fetchtest.Tar(t)},
	})
	out := &strings.Builder{}

	return live, out, env{
		stdin: strings.NewReader(""), stdout: out, errlog: log.New(io.Discard, "", 0),
		progress: nil, client: &hub.Client{Base: live.Server.URL, HTTP: nil}, canPublish: false,
	}
}

func prepareHere(deps env) error {
	_, err := prepare(context.Background(), deps, &publishOpts{
		dir: ".", confirm: "", bundle: nil, yes: true, inCI: false, dryRun: false,
	})

	return withFix(err, publishRun{
		ci: false, gitlab: false, archive: false, signed: false, elsewhere: !deps.canPublish,
	})
}

func TestPublishStopsAtATakenVersionBeforeTheBuild(t *testing.T) { //nolint:paralleltest // t.Chdir
	for module, fix := range map[string]string{
		"":            "Fix: run rtly bump patch (to 0.1.1), then rtly init --ci",
		packedVersion: "Fix: run rtly init, then run rtly init --ci",
		takenVersion:  "Fix: run rtly bump patch (to 0.1.1), then rtly init --ci",
	} {
		_, out, deps := bumpProject(t, takenVersion, module)

		err := prepareHere(deps)
		if err == nil || !strings.Contains(err.Error(), "is already published with other files") ||
			!strings.Contains(err.Error(), fix) {
			t.Fatalf("%q: %v", module, err)
		}

		bumped := strings.Contains(out.String(), "you bumped MODULE.bazel to 0.2.0")
		if bumped != (module == "0.2.0") {
			t.Errorf("%q: %s", module, out)
		}
	}
}

func TestPublishGoesOnWithoutHubOrNewFiles(t *testing.T) { //nolint:paralleltest // t.Chdir
	_, _, deps := bumpProject(t, takenVersion, "")
	deps.client.Base = deadAddress

	err := prepareHere(deps)
	if err != nil && strings.Contains(err.Error(), "already published") {
		t.Fatal(err)
	}

	packed, err := pack.Pack(".")
	if err != nil {
		t.Fatal(err)
	}

	live := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		takenVersion: {Time: time.Now(), Claims: provedClaims, Data: unzipped(t, packed.Archive)},
	})
	deps.client.Base = live.Server.URL

	err = prepareHere(deps)
	if err != nil && strings.Contains(err.Error(), "already published") {
		t.Fatal(err)
	}
}

func zipped(t *testing.T, data []byte) []byte {
	t.Helper()

	var out bytes.Buffer

	zip := gzip.NewWriter(&out)

	_, err := zip.Write(data)

	err = errors.Join(err, zip.Close())
	if err != nil {
		t.Fatal(err)
	}

	return out.Bytes()
}

func unzipped(t *testing.T, data []byte) []byte {
	t.Helper()

	zip, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	out, err := io.ReadAll(zip)
	if err != nil {
		t.Fatal(err)
	}

	return out
}

func TestPublishSaysTheVersionsThatDisagree(t *testing.T) { //nolint:paralleltest // t.Chdir
	_, out, deps := bumpProject(t, "0.0.9", "0.0.8")

	err := prepareHere(deps)
	if err != nil && strings.Contains(err.Error(), "already published") {
		t.Fatal(err)
	}

	for _, want := range []string{
		"MODULE.bazel says 0.0.8 but rattlery.json says 0.0.9, and 0.0.9 is what gets published: " +
			"to publish 0.0.8 instead, run rtly init.",
		"Warning: 0.0.9 is older than 0.1.0, which is already on the hub.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in %s", want, out)
		}
	}
}

func TestDryRunSaysTheBumpThatRattleryJSONLacks(t *testing.T) {
	live, _, _ := bumpProject(t, takenVersion, "0.2.0")
	t.Setenv("RTLY_HUB", live.Server.URL)

	code, out, errOut := runCLI(t, cmdPublish, flagDryRun)
	if code != exitOK || !strings.Contains(out, "you bumped MODULE.bazel to 0.2.0") ||
		!strings.Contains(out, "publish would stop here: the hub refused (409)") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
}

func TestDryRunAndDoctorNameTheMissingManifestFirst(t *testing.T) { //nolint:paralleltest // t.Chdir
	dryProject(t)

	_, out, errOut := runCLIIn(windowsHost(), t, cmdPublish, flagDryRun)
	if strings.Contains(out, "rattlery.json") ||
		strings.Count(errOut, "no rattlery.json") != 1 ||
		!strings.Contains(errOut, "Fix: after rtly init, run rtly publish --dry-run again") {
		t.Errorf("dry run: %q %q", out, errOut)
	}

	_, out, _ = runCLIIn(windowsHost(), t, cmdDoctor, flagPublish)
	if !strings.HasPrefix(out, "WARN  project   no rattlery.json here: run rtly init first\n") {
		t.Errorf("doctor: %q", out)
	}
}
