package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/release"
)

const tag = "v1.2.3"

func published(t *testing.T, files ...string) (runner, []hybrid.PublicKey) {
	t.Helper()

	_, signer, err := hybrid.Generate()
	if err != nil {
		t.Fatal(err)
	}

	line := strings.Repeat("a", 64) + "  "
	sums := []byte(line + strings.Join(files, "\n"+line) + "\n")

	sig, err := release.Sign(signer, tag, sums)
	if err != nil {
		t.Fatal(err)
	}

	assets := map[string][]byte{"checksums.txt": sums, "checksums.txt.sig": sig}
	run := func(_ context.Context, args ...string) ([]byte, error) { return assets[args[6]], nil }

	return run, []hybrid.PublicKey{signer.Public()}
}

func all() []string {
	return []string{
		"rtly_darwin_arm64.mcpb", "rtly_linux_amd64.mcpb",
		"rtly_linux_arm64.mcpb", "rtly_windows_amd64.mcpb", "rtly_darwin_amd64.mcpb",
		"rtly_windows_arm64.mcpb",
	}
}

func TestWriteTakesEveryHashFromTheSignedChecksums(t *testing.T) {
	t.Parallel()

	run, keys := published(t, all()...)
	folder := t.TempDir()

	err := write(t.Context(), []string{tag, folder}, run, keys, io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	local, err := os.ReadFile(filepath.Join(folder, "rtly.json")) //nolint:gosec // a test folder
	if err != nil || strings.Count(string(local), strings.Repeat("a", 64)) != len(all()) ||
		!strings.Contains(string(local), "/download/v1.2.3/rtly_windows_amd64.mcpb") {
		t.Fatalf("%v %s", err, local)
	}

	hosted, err := os.ReadFile(filepath.Join(folder, "hosted.json")) //nolint:gosec // a test folder
	if err != nil || !strings.Contains(string(hosted), `"name": "dev.rattlery/registry"`) ||
		!strings.Contains(string(local), `"name": "dev.rattlery/rtly"`) {
		t.Fatalf("%v %s %s", err, hosted, local)
	}
}

func TestWriteListsTheLinuxProgramFirst(t *testing.T) {
	t.Parallel()

	run, keys := published(t, all()...)
	folder := t.TempDir()

	err := write(t.Context(), []string{tag, folder}, run, keys, io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(filepath.Join(folder, "rtly.json")) //nolint:gosec // a test folder
	if err != nil {
		t.Fatal(err)
	}

	var local entry

	err = json.Unmarshal(raw, &local)
	if err != nil {
		t.Fatal(err)
	}

	if first := local.Packages[0].Identifier; !strings.HasSuffix(first, "/rtly_linux_amd64.mcpb") {
		t.Fatalf("first package is %s", first)
	}
}

func TestWriteRefusesWhatTheSignatureDoesNotCover(t *testing.T) {
	t.Parallel()

	run, keys := published(t, all()[1:]...)
	_, others := published(t, all()...)

	for name, refused := range map[string]struct {
		want error
		tag  string
		keys []hybrid.PublicKey
	}{
		"an unlisted bundle": {keys: keys, tag: tag, want: errUnlisted},
		"another key":        {keys: others, tag: tag, want: release.ErrInvalid},
		"not a version":      {keys: keys, tag: "main", want: errUsage},
	} {
		folder := t.TempDir()

		err := write(t.Context(), []string{refused.tag, folder}, run, refused.keys, io.Discard)
		left, readErr := os.ReadDir(folder)

		if !errors.Is(err, refused.want) || readErr != nil || len(left) != 0 {
			t.Errorf("%s: %v %v", name, err, left)
		}
	}
}
