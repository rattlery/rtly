package verify_test

import (
	"context"
	"os"
	"path/filepath"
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
