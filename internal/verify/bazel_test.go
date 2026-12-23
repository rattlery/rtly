package verify_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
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

	err = bazel.Add(proj.dir, "acme/lib", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}

	err = verify.AllWith(context.Background(), proj.hub.Client(), proj.dir)
	if err != nil {
		t.Fatal(err)
	}
}

func TestAllWarnsAboutAnOverride(t *testing.T) {
	t.Parallel()

	proj := installed(t)
	text := "bazel_dep(name = \"rtly_acme_lib\", version = \"1.0.0\")\n" +
		"local_path_override(module_name = \"rtly_acme_lib\", path = \"../lib\")\n"

	err := os.WriteFile(filepath.Join(proj.dir, "MODULE.bazel"), []byte(text), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	var notes bytes.Buffer

	client := proj.hub.Client()
	client.Notes = &notes

	err = verify.AllWith(context.Background(), client, proj.dir)
	if err != nil || !strings.Contains(notes.String(), "local_path_override of rtly_acme_lib") {
		t.Fatalf("%v %q", err, notes.String())
	}
}
