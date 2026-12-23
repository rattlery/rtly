package fetch_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
)

func importedHub(t *testing.T, kind, publisher string) *fetchtest.Hub {
	t.Helper()

	return fetchtest.NewImported(t, "acme", "lib", map[string]fetchtest.Release{
		v100: {Time: time.Time{}, Claims: "", Data: fetchtest.Tar(t)},
	}, kind, publisher)
}

func TestImportedEntryIsAcceptedAndMarked(t *testing.T) {
	t.Parallel()

	for _, hub := range []*fetchtest.Hub{
		importedHub(t, "import", `"import:github:42"`),
		importedHub(t, "publish", `"import:github:42"`),
	} {
		dir := t.TempDir()

		res, err := hub.Client().Add(context.Background(), dir, acmeLib)
		if err != nil {
			t.Fatal(err)
		}

		if !res.Imported || res.Tier != fetch.TierImported {
			t.Fatalf("want imported, got %+v", res)
		}

		file, err := lock.Read(dir)
		if err != nil || file.Packages[0].Publisher != "import:github:42" {
			t.Fatalf("lock %+v %v", file, err)
		}
	}
}

func TestPublisherIsRecordedInLock(t *testing.T) {
	t.Parallel()

	hub := importedHub(t, "", `{"github":"someone"}`)
	dir := t.TempDir()

	res, err := hub.Client().Add(context.Background(), dir, acmeLib)
	if err != nil || res.Imported {
		t.Fatalf("%+v %v", res, err)
	}

	file, err := lock.Read(dir)
	if err != nil || file.Packages[0].Publisher != "github:someone" {
		t.Fatalf("lock %+v %v", file, err)
	}
}

func TestMinTierRefusesLowerTier(t *testing.T) {
	t.Parallel()

	hub := importedHub(t, "import", `"import:github:42"`)
	dir := t.TempDir()

	err := os.WriteFile(filepath.Join(dir, "rtly.toml"), []byte("min_tier = \"signed\"\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	_, err = hub.Client().Add(context.Background(), dir, acmeLib)
	if err == nil || fetch.ExitCode(err) != fetch.ExitRefused ||
		!strings.Contains(err.Error(), "below the lowest tier you accept (signed)") {
		t.Fatalf("got %v", err)
	}

	_, statErr := os.Stat(filepath.Join(dir, lock.FileName))
	if statErr == nil {
		t.Fatal("lock was written")
	}
}

func TestMinTierAcceptsEqualAndLegacyTier(t *testing.T) {
	t.Parallel()

	hub := importedHub(t, "", `{"github":"someone"}`)
	dir := t.TempDir()

	err := os.WriteFile(filepath.Join(dir, "rtly.toml"), []byte("min_tier = \"signed\"\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	_, err = hub.Client().Add(context.Background(), dir, acmeLib)
	if err != nil {
		t.Fatal(err)
	}
}

func TestMinTierUnknownNameIsRefused(t *testing.T) {
	t.Parallel()

	hub := importedHub(t, "", "")
	dir := t.TempDir()

	err := os.WriteFile(filepath.Join(dir, "rtly.toml"), []byte("min_tier = \"gold\"\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	_, err = hub.Client().Add(context.Background(), dir, acmeLib)
	if err == nil || fetch.ExitCode(err) != fetch.ExitUsage {
		t.Fatalf("got %v", err)
	}
}

func waitsForWitness(err error) bool {
	return strings.Contains(err.Error(), "waiting for witness") &&
		fetch.ExitCode(err) == fetch.ExitNetwork && errors.Is(err, fetch.ErrUnwitnessed)
}

func TestWitnessedCheckpointServesWhileWitnessIsDown(t *testing.T) {
	wit := newWitness(t, "w.test/one")
	t.Setenv("RTLY_WITNESS_KEYS", wit.vkey())

	hub := importedHub(t, "", "")
	hub.Mutate = cosign(wit)
	dir := t.TempDir()

	_, err := hub.Client().Add(context.Background(), dir, acmeLib)
	if err != nil {
		t.Fatal(err)
	}

	err = os.RemoveAll(filepath.Join(dir, ".rtly", "pkgs"))
	if err != nil {
		t.Fatal(err)
	}

	hub.Mutate = nil

	_, err = hub.Client().Add(context.Background(), dir, acmeLib+"@1.0.0")
	if err != nil {
		t.Fatalf("already witnessed version must install: %v", err)
	}

	hub.Grow(t)

	spec, err := fetch.ParseSpec(acmeLib)
	if err != nil {
		t.Fatal(err)
	}

	_, err = hub.Client().CheckLog(context.Background(), dir, &fetch.Want{
		Spec: spec, Version: "1.0.1", SHA256: "", Size: -1, Index: hub.Index + 1,
	})
	if err == nil || !waitsForWitness(err) {
		t.Fatalf("a newer version must wait for the witness: %v", err)
	}

	_, err = hub.Client().Add(context.Background(), t.TempDir(), acmeLib)
	if err == nil || !strings.Contains(err.Error(), "1 required") {
		t.Fatalf("a fresh folder has no witnessed checkpoint: %v", err)
	}
}
