package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/release"
)

const tag = "v1.2.3"

const good = `class Rtly < Formula
  homepage "https://rattlery.dev"
  on_linux do
      url "https://github.com/rattlery/rtly/releases/download/v1.2.3/rtly_linux_amd64.tar.gz"
      sha256 "HASH"
  end
` + "end\n"

func hash() string { return strings.Repeat("a", 64) }

type fakeGH struct {
	assets  map[string][]byte
	failing string
	holding string
	calls   []string
}

func (f *fakeGH) run(_ context.Context, args ...string) ([]byte, error) {
	call := strings.Join(args, " ")
	f.calls = append(f.calls, call)

	switch {
	case f.failing != "" && strings.Contains(call, f.failing):
		return nil, errors.New("already exists") //nolint:err113 // test fake
	case args[0] == "release":
		return f.assets[args[6]], nil
	case strings.HasSuffix(call, ".tree[].path"):
		return []byte("Formula/rtly.rb\nnix/release.json\n"), nil
	case strings.HasSuffix(call, ".content"):
		return []byte(base64.StdEncoding.EncodeToString([]byte(f.holding)) + "\n"), nil
	case args[0] == "pr" && args[1] == "list":
		return nil, nil
	}

	return []byte("abc\n"), nil
}

func published(t *testing.T, formula string) (*fakeGH, []hybrid.PublicKey) {
	t.Helper()

	_, signer, err := hybrid.Generate()
	if err != nil {
		t.Fatal(err)
	}

	sums := []byte(hash() + "  rtly_linux_amd64.tar.gz\n" + hash() + "  rtly_windows_amd64.zip\n" +
		hash() + "  rtly_windows_arm64.zip\n")

	sig, err := release.Sign(signer, tag, sums)
	if err != nil {
		t.Fatal(err)
	}

	return &fakeGH{
		assets: map[string][]byte{
			"checksums.txt": sums, "checksums.txt.sig": sig,
			"rtly.rb": []byte(strings.ReplaceAll(formula, "HASH", hash())),
		},
		failing: "", holding: "old", calls: nil,
	}, []hybrid.PublicKey{signer.Public()}
}

func written(t *testing.T, calls []string, path string) string {
	t.Helper()

	for _, call := range calls {
		_, rest, found := strings.Cut(call, "/contents/"+path+" ")
		if !found || !strings.Contains(call, "PUT") {
			continue
		}

		_, content, _ := strings.Cut(rest, "content=")
		content, _, _ = strings.Cut(content, " ")

		text, err := base64.StdEncoding.DecodeString(content)
		if err != nil {
			t.Fatal(err)
		}

		return string(text)
	}

	t.Fatalf("%s was not written: %q", path, calls)

	return ""
}

// CI installs this file with Scoop, so it has to be what the generator writes.
func TestScoopManifestMatchesTheOneCIInstalls(t *testing.T) {
	t.Parallel()

	got, err := scoopManifest("v0.20.1", release.Sums{
		windows: "94f17a1c643187d88a742fc772a4bec0b4e335104af59a3371633e570981980e",
	})
	if err != nil {
		t.Fatal(err)
	}

	want, err := os.ReadFile("testdata/rtly.json")
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(got, want) {
		t.Fatalf("%s", got)
	}
}

func TestUpdatePointsScoopAndNixAtTheSignedFiles(t *testing.T) {
	t.Parallel()

	fake, keys := published(t, good)

	err := update(t.Context(), []string{tag}, fake.run, keys)
	if err != nil {
		t.Fatal(err)
	}

	url := "https://github.com/rattlery/rtly/releases/download/v1.2.3/rtly_windows_amd64.zip"

	scoop := written(t, fake.calls, "bucket/rtly.json")

	armURL := strings.Replace(url, "amd64", "arm64", 1)
	for _, want := range []string{
		`"version": "1.2.3"`, `"64bit"`, url, `"arm64"`, armURL, hash(), `"bin": "rtly.exe"`,
	} {
		if !strings.Contains(scoop, want) {
			t.Errorf("scoop lacks %s: %s", want, scoop)
		}
	}

	nix := written(t, fake.calls, "nix/release.json")
	if !strings.Contains(nix, `"x86_64-linux"`) || strings.Contains(nix, "darwin") {
		t.Errorf("nix: %s", nix)
	}

	last := "pr merge nix-1.2.3 --repo rattlery/rtly --auto --squash"
	if fake.calls[len(fake.calls)-1] != last {
		t.Errorf("%q", fake.calls)
	}
}

func TestUpdatePutsTheSignedFormulaOnABranchAndMergesIt(t *testing.T) {
	t.Parallel()

	fake, keys := published(t, good)
	err := update(t.Context(), []string{tag}, fake.run, keys)

	want := "content=" + base64.StdEncoding.EncodeToString(fake.assets["rtly.rb"])
	put := slices.IndexFunc(
		fake.calls,
		func(call string) bool { return strings.Contains(call, want) },
	)
	last := "pr merge rtly-1.2.3 --repo rattlery/homebrew-tap --auto --squash"

	if err != nil || put < 0 || !strings.Contains(fake.calls[put], "branch=rtly-1.2.3") ||
		!slices.Contains(fake.calls, last) {
		t.Fatalf("%v %q", err, fake.calls)
	}
}

func TestUpdateSurvivesABranchFromAnEarlierRun(t *testing.T) {
	t.Parallel()

	fake, keys := published(t, good)
	fake.failing = "ref=refs/heads/rtly-1.2.3"

	err := update(t.Context(), []string{tag}, fake.run, keys)
	moved := slices.ContainsFunc(fake.calls, func(call string) bool {
		return strings.Contains(call, "PATCH repos/rattlery/homebrew-tap/git/refs/heads/rtly-1.2.3")
	})

	if err != nil || !moved {
		t.Fatalf("%v %q", err, fake.calls)
	}
}

func TestUpdateOpensNothingForAFormulaTheSignatureDoesNotCover(t *testing.T) {
	t.Parallel()

	writes := func(call string) bool { return !strings.HasPrefix(call, "release download") }

	for name, formula := range map[string]string{
		"another host":     strings.Replace(good, "github.com/rattlery", "example.com/rattlery", 1),
		"another release":  strings.Replace(good, "download/v1.2.3", "download/v1.2.2", 1),
		"another hash":     strings.Replace(good, "HASH", strings.Repeat("b", 64), 1),
		"an unlisted file": strings.Replace(good, "linux_amd64", "linux_arm64", 1),
		"a second source":  good + "  url(\"https://example.com/x\")\n",
		"no download":      "class Rtly < Formula\nend\n",
	} {
		fake, keys := published(t, formula)

		err := update(t.Context(), []string{tag}, fake.run, keys)
		if !errors.Is(err, errFormula) || slices.ContainsFunc(fake.calls, writes) {
			t.Errorf("%s: %v %q", name, err, fake.calls)
		}
	}

	fake, _ := published(t, good)
	_, others := published(t, good)

	err := update(t.Context(), []string{tag}, fake.run, others)
	if !errors.Is(err, release.ErrInvalid) || slices.ContainsFunc(fake.calls, writes) {
		t.Errorf("another key: %v %q", err, fake.calls)
	}
}

func TestUpdateNeverReplacesAHigherVersion(t *testing.T) {
	t.Parallel()

	fake, keys := published(t, good)
	fake.holding = "class Rtly < Formula\n  version \"9.0.0\"\nend\n"

	err := update(t.Context(), []string{tag}, fake.run, keys)
	wrote := slices.ContainsFunc(fake.calls, func(call string) bool {
		return strings.Contains(call, "PUT") || strings.Contains(call, "git/ref") ||
			strings.HasPrefix(call, "pr ")
	})

	if err != nil || wrote {
		t.Fatalf("%v %q", err, fake.calls)
	}
}

func TestUpdateRefusesATagThatIsNotAVersion(t *testing.T) {
	t.Parallel()

	err := update(t.Context(), []string{"main"}, nil, nil)
	if !errors.Is(err, errUsage) {
		t.Fatalf("%v", err)
	}
}
