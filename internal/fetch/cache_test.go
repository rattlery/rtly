package fetch_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
)

func addCached(t *testing.T, cache string) (string, *fetch.Client, lock.Package) {
	t.Helper()

	hub := newHub(t)
	client := hub.Client()
	client.CacheDir = cache
	dir := t.TempDir()

	_, err := client.Add(context.Background(), dir, acmeLib)
	if err != nil {
		t.Fatal(err)
	}

	file, err := lock.Read(dir)
	if err != nil || len(file.Packages) != 1 {
		t.Fatalf("lock %v %v", file, err)
	}

	return dir, client, file.Packages[0]
}

func TestOfflineRestoresFromTheCache(t *testing.T) {
	t.Parallel()

	dir, client, pkg := addCached(t, t.TempDir())
	installed := filepath.Join(dir, ".rtly", "pkgs", "github.com", "acme", "lib", v100)

	err := os.RemoveAll(installed)
	if err != nil {
		t.Fatal(err)
	}

	client.Offline = true

	err = client.Restore(t.Context(), dir, &pkg)
	if err != nil {
		t.Fatal(err)
	}

	_, err = os.Stat(filepath.Join(installed, "lib.rattle"))
	if err != nil {
		t.Fatal(err)
	}
}

func TestOfflineWithoutArchiveFails(t *testing.T) {
	t.Parallel()

	dir, client, pkg := addCached(t, "")

	err := os.RemoveAll(filepath.Join(dir, ".rtly", "pkgs"))
	if err != nil {
		t.Fatal(err)
	}

	err = client.Restore(t.Context(), dir, &pkg)
	if !errors.Is(err, fetch.ErrNetwork) {
		t.Fatalf("want network error, got %v", err)
	}
}

func TestOfflineSaysWhatNoCheckpointCovers(t *testing.T) {
	t.Parallel()

	dir, client, pkg := addCached(t, t.TempDir())
	pkg.Index += 100

	var warned bytes.Buffer

	client.Warnings = &warned

	err := client.Restore(t.Context(), dir, &pkg)
	if err != nil || !strings.Contains(warned.String(), "not the log") {
		t.Fatalf("%v %q", err, warned.String())
	}
}

func TestOfflineFreshCloneUsesTheCachedCheckpoint(t *testing.T) {
	t.Parallel()

	dir, client, pkg := addCached(t, t.TempDir())

	err := os.RemoveAll(filepath.Join(dir, ".rtly"))
	if err != nil {
		t.Fatal(err)
	}

	var warned bytes.Buffer

	client.Warnings, client.Offline = &warned, true

	err = client.Restore(t.Context(), dir, &pkg)
	if err != nil || warned.Len() != 0 {
		t.Fatalf("%v %q", err, warned.String())
	}
}

func TestTheCachedCheckpointWarnsOfARollbackInANewProject(t *testing.T) {
	t.Parallel()

	cache := t.TempDir()
	_, client, _ := addCached(t, cache)

	saved, err := filepath.Glob(filepath.Join(cache, "log", "*"))
	if err != nil || len(saved) != 1 {
		t.Fatalf("%v %v", saved, err)
	}

	body, err := os.ReadFile(saved[0])
	if err != nil {
		t.Fatal(err)
	}

	newer := strings.Replace(string(body), "3", "999", 1)

	err = os.WriteFile(saved[0], []byte(newer), 0o600) //nolint:gosec // a temp folder
	if err != nil || newer == string(body) {
		t.Fatalf("%v %q", err, body)
	}

	var warned bytes.Buffer

	client.Warnings = &warned

	_, err = client.Add(context.Background(), t.TempDir(), acmeLib)
	if err != nil || !strings.Contains(warned.String(), "seen a newer log") {
		t.Fatalf("an older log than the cache has seen must warn: %v %q", err, warned.String())
	}

	kept, err := os.ReadFile(saved[0])
	if err != nil || string(kept) != newer {
		t.Fatalf("the newer checkpoint must stay: %v %q", err, kept)
	}
}

func TestAWithheldProofAgainstTheCacheIsAWarning(t *testing.T) {
	t.Parallel()

	hub := newHub(t)
	client := hub.Client()
	client.CacheDir = t.TempDir()

	_, err := client.Add(context.Background(), t.TempDir(), acmeLib)
	if err != nil {
		t.Fatal(err)
	}

	hub.Grow(t)

	inner := hub.Server.Config.Handler
	hub.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			if strings.Contains(req.URL.Path, "/consistency") ||
				strings.HasPrefix(req.URL.Path, "/log/tile/") {
				resp.WriteHeader(http.StatusServiceUnavailable)

				return
			}

			inner.ServeHTTP(resp, req)
		},
	)

	var warned bytes.Buffer

	client.Warnings = &warned

	for range 2 {
		_, err = client.Add(context.Background(), t.TempDir(), acmeLib)
		if err != nil {
			t.Fatal(err)
		}
	}

	if strings.Count(warned.String(), "gave no proof") != 1 {
		t.Fatalf("%q", warned.String())
	}
}

func TestOfflineRefusesTamperedCache(t *testing.T) {
	t.Parallel()

	cache := t.TempDir()
	dir, client, pkg := addCached(t, cache)

	err := os.WriteFile(filepath.Join(cache, pkg.SHA256[len("sha256:"):]), []byte("x"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	err = os.RemoveAll(filepath.Join(dir, ".rtly", "pkgs"))
	if err != nil {
		t.Fatal(err)
	}

	err = client.Restore(t.Context(), dir, &pkg)
	if !errors.Is(err, fetch.ErrNetwork) {
		t.Fatalf("want network error, got %v", err)
	}
}

func TestVendorFeedsOfflineRestore(t *testing.T) {
	t.Parallel()

	dir, client, pkg := addCached(t, t.TempDir())

	err := client.Vendor(context.Background(), dir, &pkg)
	if err != nil {
		t.Fatal(err)
	}

	err = os.RemoveAll(filepath.Join(dir, ".rtly", "pkgs"))
	if err != nil {
		t.Fatal(err)
	}

	client.CacheDir = ""
	client.VendorDir = filepath.Join(dir, fetch.VendorPath)
	client.Offline = true

	err = client.Restore(t.Context(), dir, &pkg)
	if err != nil {
		t.Fatal(err)
	}
}

func TestVendorFeedsAFreshClone(t *testing.T) {
	t.Parallel()

	dir, client, pkg := addCached(t, t.TempDir())

	err := client.Vendor(context.Background(), dir, &pkg)
	if err != nil {
		t.Fatal(err)
	}

	err = client.VendorCheckpoint(context.Background(), dir, []lock.Package{pkg})
	if err != nil {
		t.Fatal(err)
	}

	err = os.RemoveAll(filepath.Join(dir, ".rtly"))
	if err != nil {
		t.Fatal(err)
	}

	client.CacheDir = ""
	client.VendorDir = filepath.Join(dir, fetch.VendorPath)
	client.Offline = true

	err = client.Restore(t.Context(), dir, &pkg)
	if err != nil {
		t.Fatal(err)
	}
}
