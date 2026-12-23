package fetch_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
	installed := filepath.Join(dir, ".rtly", "pkgs", "acme", "lib", v100)

	err := os.RemoveAll(installed)
	if err != nil {
		t.Fatal(err)
	}

	client.Offline = true

	err = client.Restore(dir, &pkg)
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

	err = client.Restore(dir, &pkg)
	if !errors.Is(err, fetch.ErrNetwork) {
		t.Fatalf("want network error, got %v", err)
	}
}

func TestOfflineRefusesRowBeyondCheckpoint(t *testing.T) {
	t.Parallel()

	dir, client, pkg := addCached(t, t.TempDir())
	pkg.Index += 100

	err := client.Restore(dir, &pkg)
	if !errors.Is(err, fetch.ErrNetwork) {
		t.Fatalf("want network error, got %v", err)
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

	err = client.Restore(dir, &pkg)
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

	err = client.Restore(dir, &pkg)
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

	err = client.Restore(dir, &pkg)
	if err != nil {
		t.Fatal(err)
	}
}
