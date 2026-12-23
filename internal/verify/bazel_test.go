package verify_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/verify"
)

func TestAllChecksBazelPins(t *testing.T) {
	t.Parallel()

	proj := installed(t)

	path := filepath.Join(proj.dir, "MODULE.bazel")

	err := os.WriteFile(path, []byte("module(name = \"app\")\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	err = verify.AllWith(context.Background(), proj.hub.Client(), proj.dir)
	if fetch.ExitCode(err) != fetch.ExitVerify {
		t.Fatalf("missing pin: %v", err)
	}

	err = bazel.Add(proj.dir, "github.com/acme/lib", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}

	err = verify.AllWith(context.Background(), proj.hub.Client(), proj.dir)
	if err != nil {
		t.Fatal(err)
	}
}

func TestAllStopsWhenTheRegistryNamesAnotherArchive(t *testing.T) {
	t.Parallel()

	proj := installed(t)

	err := os.WriteFile(
		filepath.Join(proj.dir, "MODULE.bazel"),
		[]byte("module(name = \"app\")\n"),
		0o600,
	)
	if err != nil {
		t.Fatal(err)
	}

	err = bazel.Add(proj.dir, "github.com/acme/lib", lockedVersion)
	if err != nil {
		t.Fatal(err)
	}

	file, err := lock.Read(proj.dir)
	if err != nil {
		t.Fatal(err)
	}

	sum, err := hex.DecodeString(strings.TrimPrefix(file.Packages[0].SHA256, "sha256:"))
	if err != nil {
		t.Fatal(err)
	}

	key := file.Packages[0].ModuleName() + "/" + lockedVersion + "/source.json"

	for integrity, want := range map[string]int{
		"sha256-" + base64.StdEncoding.EncodeToString(sum): 0,
		"sha256-AAAA": fetch.ExitVerify,
	} {
		proj.hub.Modules = map[string]string{key: `{"integrity":"` + integrity + `"}`}

		err = verify.AllWith(context.Background(), proj.hub.Client(), proj.dir)
		if (err == nil) != (want == 0) || err != nil && fetch.ExitCode(err) != want {
			t.Errorf("%s: %v", integrity, err)
		}
	}
}

const lockedVersion = "1.0.0"

func TestAllWarnsAboutADisputedVersion(t *testing.T) {
	t.Parallel()

	proj := installed(t)
	proj.hub.Package = `{"versions":[{"version":"1.0.0","disputed":"wrong claim"}]}`

	var notes bytes.Buffer

	client := proj.hub.Client()
	client.Notes = &notes

	err := verify.AllWith(context.Background(), client, proj.dir)
	if err != nil ||
		!strings.Contains(notes.String(), "github.com/acme/lib@1.0.0 is disputed: wrong claim") {
		t.Fatalf("%v %q", err, notes.String())
	}
}

func TestWarnSkippedNamesACommentedOutDep(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	text := "# bazel_dep(name = \"rtly_github.com_acme_lib\", version = \"1.0.0\")\n"

	err := os.WriteFile(filepath.Join(dir, "MODULE.bazel"), []byte(text), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer

	verify.WarnSkipped(&out, dir, lock.File{Packages: []lock.Package{
		{
			Name: "github.com/acme/lib", Version: lockedVersion, SHA256: "",
			Publisher: "", Index: 0, Direct: true,
		},
	}})

	want := "Warning: MODULE.bazel does not match rtly.lock: github.com/acme/lib has no bazel_dep"
	if !strings.Contains(out.String(), want) {
		t.Fatalf("%q", out.String())
	}
}

func TestAllWarnsAboutAnOverride(t *testing.T) {
	t.Parallel()

	proj := installed(t)
	text := "bazel_dep(name = \"rtly_github.com_acme_lib\", version = \"1.0.0\")\n" +
		"local_path_override(module_name = \"rtly_github.com_acme_lib\", path = \"../lib\")\n"

	err := os.WriteFile(filepath.Join(proj.dir, "MODULE.bazel"), []byte(text), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	var notes bytes.Buffer

	client := proj.hub.Client()
	client.Notes = &notes

	err = verify.AllWith(context.Background(), client, proj.dir)
	if err != nil ||
		!strings.Contains(notes.String(), "local_path_override of rtly_github.com_acme_lib") {
		t.Fatalf("%v %q", err, notes.String())
	}
}
