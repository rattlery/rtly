package verify_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/verify"
)

type project struct {
	hub *fetchtest.Hub
	dir string
}

func installed(t *testing.T) project {
	t.Helper()

	hub := fetchtest.New(t, "acme", "lib", map[string][]byte{"1.0.0": fetchtest.Tar(t)})
	dir := t.TempDir()

	_, err := hub.Client().Add(context.Background(), dir, "github.com/acme/lib")
	if err != nil {
		t.Fatal(err)
	}

	return project{hub: hub, dir: dir}
}

func TestAllPasses(t *testing.T) {
	t.Parallel()

	proj := installed(t)

	err := verify.AllWith(context.Background(), proj.hub.Client(), proj.dir)
	if err != nil {
		t.Fatal(err)
	}
}

func TestAllFailsOnMissingInstall(t *testing.T) {
	t.Parallel()

	proj := installed(t)

	err := os.RemoveAll(filepath.Join(proj.dir, ".rtly", "pkgs"))
	if err != nil {
		t.Fatal(err)
	}

	err = verify.AllWith(context.Background(), proj.hub.Client(), proj.dir)
	if fetch.ExitCode(err) != fetch.ExitNotInstalled {
		t.Fatalf("got %v", err)
	}
}

func TestAllFailsOnTamperedArchive(t *testing.T) {
	t.Parallel()

	proj := installed(t)
	proj.hub.Mutate = func(path string, body []byte) []byte {
		if strings.HasPrefix(path, "/a/") {
			return append(append([]byte{}, body...), 1)
		}

		return body
	}

	err := verify.AllWith(context.Background(), proj.hub.Client(), proj.dir)
	if fetch.ExitCode(err) != fetch.ExitVerify {
		t.Fatalf("got %v", err)
	}
}

func TestAllFailsOnTamperedLockHash(t *testing.T) {
	t.Parallel()

	proj := installed(t)

	file, err := lock.Read(proj.dir)
	if err != nil {
		t.Fatal(err)
	}

	file.Packages[0].SHA256 = "sha256:" + strings.Repeat("0", 64)

	err = lock.Write(proj.dir, file)
	if err != nil {
		t.Fatal(err)
	}

	err = verify.AllWith(context.Background(), proj.hub.Client(), proj.dir)
	if fetch.ExitCode(err) != fetch.ExitVerify ||
		!strings.Contains(err.Error(), "github.com/acme/lib@1.0.0") {
		t.Fatalf("got %v", err)
	}
}

func TestAllFailsOnTamperedInstall(t *testing.T) {
	t.Parallel()

	proj := installed(t)

	tree := filepath.Join(
		proj.dir,
		".rtly",
		"pkgs",
		"github.com",
		"acme",
		"lib",
		"1.0.0",
		"lib.rattle",
	)

	err := os.WriteFile(tree, []byte("tampered"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	err = verify.AllWith(context.Background(), proj.hub.Client(), proj.dir)
	if fetch.ExitCode(err) != fetch.ExitVerify || !strings.Contains(err.Error(), "differ") {
		t.Fatalf("got %v", err)
	}
}

func TestChangedNamesOnlyAlteredInstalls(t *testing.T) {
	t.Parallel()

	proj := installed(t)
	tree := filepath.Join(proj.dir, ".rtly", "pkgs", "github.com", "acme", "lib", "1.0.0")

	file, err := lock.Read(proj.dir)
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []bool{false, true} {
		if want {
			err = os.WriteFile(filepath.Join(tree, "lib.rattle"), []byte("tampered"), 0o600)
			if err != nil {
				t.Fatal(err)
			}
		}

		got, err := verify.Changed(context.Background(), proj.hub.Client(), &file.Packages[0], tree)
		if err != nil || got != want {
			t.Fatalf("got %t %v, want %t", got, err, want)
		}
	}
}
