package fetch_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
)

func TestOfflineRestoreOnAFreshCloneReadsTheVendoredCheckpoint(t *testing.T) {
	t.Parallel()

	dir, client, pkg := addCached(t, t.TempDir())

	err := client.Vendor(context.Background(), dir, &pkg)
	if err == nil {
		err = client.VendorCheckpoint(context.Background(), dir, []lock.Package{pkg})
	}

	if err == nil {
		err = os.RemoveAll(filepath.Join(dir, ".rtly"))
	}

	if err != nil {
		t.Fatal(err)
	}

	client.CacheDir, client.Offline = "", true
	client.VendorDir = filepath.Join(dir, fetch.VendorPath)

	err = client.Restore(t.Context(), dir, &pkg)
	if err != nil {
		t.Fatal(err)
	}

	saved := filepath.Join(dir, fetch.VendorPath, "checkpoint")

	body, err := os.ReadFile(saved) //nolint:gosec // a test folder
	if err != nil {
		t.Fatal(err)
	}

	forged := strings.Replace(string(body), "\n3\n", "\n999\n", 1)

	err = os.WriteFile(saved, []byte(forged), 0o600) //nolint:gosec // a temp folder
	if err != nil || forged == string(body) {
		t.Fatalf("forge: %v %q", err, body)
	}

	err = client.Restore(t.Context(), dir, &pkg)
	if !errors.Is(err, fetch.ErrVerify) {
		t.Fatalf("a forged checkpoint must fail: %v", err)
	}
}

func TestDownloadWithoutACacheFolderSaysSo(t *testing.T) {
	t.Parallel()

	var warned bytes.Buffer

	client := newHub(t).Client()
	client.CacheDir, client.Warnings = "", &warned

	_, err := client.Add(context.Background(), t.TempDir(), acmeLib)
	if err != nil || !strings.Contains(warned.String(), "no cache folder") {
		t.Fatalf("%v %q", err, warned.String())
	}
}
