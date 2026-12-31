package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/release"
)

const (
	testTag   = "v1.2.3"
	testAsset = "rtly_linux_amd64.tar.gz"
	testForm  = "rtly.rb"
	checked   = "verify"
)

func archives() []string {
	return []string{
		"rtly_darwin_arm64.tar.gz", "rtly_darwin_amd64.tar.gz", testAsset,
		"rtly_linux_arm64.tar.gz", "rtly_windows_amd64.zip",
		"rtly_windows_arm64.zip",
	}
}

func extras() []string {
	return []string{
		"rtly_linux_amd64.mcpb", "rtly_linux_arm64.mcpb",
		"rtly_darwin_arm64.mcpb", "rtly_darwin_amd64.mcpb", "rtly_windows_amd64.mcpb",
		"rtly_windows_arm64.mcpb",
	}
}

func sums() []byte {
	sum := sha256.Sum256([]byte("archive"))

	lines := make([]byte, 0, len(archives())*100)
	for _, name := range archives() {
		lines = append(lines, hex.EncodeToString(sum[:])+"  "+name+"\n"...)
	}

	return lines
}

type fakeGH struct {
	draft      map[string]string
	unattested string
	latest     string
	calls      []string
	edited     []string
	verified   []string
	uploaded   []byte
	tagRoot    []byte
}

func draft() *fakeGH {
	fake := &fakeGH{
		draft: map[string]string{
			sumsName: string(sums()),
			testForm: "formula",
		},
		unattested: "",
		latest:     "",
		calls:      nil,
		edited:     nil,
		verified:   nil,
		uploaded:   nil,
		tagRoot:    rootAt(1),
	}
	for _, name := range archives() {
		fake.draft[name] = "archive"
	}

	for _, name := range extras() {
		fake.draft[name] = "extra"
	}

	return fake
}

func rootAt(version int) []byte {
	return []byte(`{"version":` + strconv.Itoa(version) + "}\n")
}

func (f *fakeGH) download(dir string) error {
	for name, data := range f.draft {
		err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600)
		if err != nil {
			return err //nolint:wrapcheck // test fake
		}
	}

	return nil
}

func (f *fakeGH) run(_ context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args[1])

	switch args[1] {
	case "download":
		return nil, f.download(args[len(args)-1])
	case checked:
		name := filepath.Base(args[2])
		if name == f.unattested || !slices.Contains(args, "refs/tags/"+testTag) {
			return nil, errors.New("no attestation") //nolint:err113 // test fake
		}

		f.verified = append(f.verified, name)
	case "upload":
		data, err := os.ReadFile(args[3])
		f.uploaded = data

		return nil, err //nolint:wrapcheck // test fake
	case "list":
		return []byte(f.latest), nil
	case "edit":
		f.edited = args
	default:
		if strings.Contains(args[1], rootPath+"?ref="+testTag) {
			return f.tagRoot, nil
		}
	}

	return nil, nil
}

func signingWith(t *testing.T, fake *fakeGH) (*signing, keyPair) {
	t.Helper()

	pair := writeKeyPair(t, t.TempDir())
	store := vault{load: func() ([]byte, error) { return readFile(pair.path) }, save: nil}

	return &signing{
		store: store, run: fake.run, out: new(bytes.Buffer), builtin: pair.pub,
		served: func(context.Context) ([]byte, error) { return rootAt(1), nil },
	}, pair
}

func TestReleaseSignsUploadsThenPublishes(t *testing.T) {
	t.Parallel()

	fake := draft()
	sign, pair := signingWith(t, fake)

	err := sign.release(t.Context(), []string{testTag})

	want := append(
		[]string{"download"},
		slices.Repeat([]string{checked}, len(archives())+2+len(extras()))...)
	want = append(
		want,
		"repos/"+releaseRepo+"/contents/"+rootPath+"?ref="+testTag,
		"upload",
		"list",
		"edit",
	)

	verified := append(append(archives(), extras()...), sumsName, testForm)

	slices.Sort(verified)

	slices.Sort(fake.verified)

	if err != nil || !slices.Equal(fake.calls, want) ||
		!slices.Equal(fake.verified, verified) {
		t.Fatalf("%v %v %v", err, fake.calls, fake.verified)
	}

	_, err = release.Verify([]hybrid.PublicKey{pair.pub}, testTag, sums(), fake.uploaded)
	if err != nil {
		t.Fatal(err)
	}
}

func TestReleaseSignsNothingTheWorkflowDidNotBuild(t *testing.T) {
	t.Parallel()

	for name, change := range map[string]func(*fakeGH){
		"an unattested formula":  func(f *fakeGH) { f.unattested = testForm },
		"an unattested archive":  func(f *fakeGH) { f.unattested = testAsset },
		"an archive not as said": func(f *fakeGH) { f.draft[testAsset] = "swapped" },
		"a listed file missing":  func(f *fakeGH) { delete(f.draft, testAsset) },
		"no Intel Mac archive":   func(f *fakeGH) { delete(f.draft, "rtly_darwin_amd64.tar.gz") },
		"no Intel Mac bundle":    func(f *fakeGH) { delete(f.draft, "rtly_darwin_amd64.mcpb") },
		"no Windows arm64 zip":   func(f *fakeGH) { delete(f.draft, "rtly_windows_arm64.zip") },
		"no arm64 bundle":        func(f *fakeGH) { delete(f.draft, "rtly_windows_arm64.mcpb") },
	} {
		fake := draft()
		change(fake)

		sign, _ := signingWith(t, fake)

		err := sign.release(t.Context(), []string{testTag})
		if err == nil || slices.Contains(fake.calls, "upload") ||
			slices.Contains(fake.calls, "edit") {
			t.Errorf("%s: %v %v", name, err, fake.calls)
		}
	}
}

func TestReleaseRefusesADraftThatLacksAFile(t *testing.T) {
	t.Parallel()

	for _, name := range append(archives(), sumsName, testForm) {
		fake := draft()
		delete(fake.draft, name)

		sign, _ := signingWith(t, fake)

		err := sign.release(t.Context(), []string{testTag})
		if !errors.Is(err, errIncomplete) || slices.Contains(fake.calls, "upload") {
			t.Errorf("%s: %v %v", name, err, fake.calls)
		}
	}
}

func TestReleaseBelowTheLatestDoesNotBecomeLatest(t *testing.T) {
	t.Parallel()

	for latest, older := range map[string]bool{"v9.0.0\n": true, "v1.2.2\n": false, "": false} {
		fake := draft()
		fake.latest = latest

		sign, _ := signingWith(t, fake)

		err := sign.release(t.Context(), []string{testTag})
		if err != nil || slices.Contains(fake.edited, "--latest=false") != older {
			t.Errorf("%q: %v %v", latest, err, fake.edited)
		}
	}
}

func TestReleaseRefusesATagWhoseRootFileIsNotTheServedOne(t *testing.T) {
	t.Parallel()

	for version, advised := range map[int]string{
		2: "serve the new file first",
		0: "tag a new release",
	} {
		fake := draft()
		fake.tagRoot = rootAt(version)

		sign, _ := signingWith(t, fake)

		err := sign.release(t.Context(), []string{testTag})
		if !errors.Is(err, errNotServed) || !strings.Contains(err.Error(), advised) ||
			slices.Contains(fake.calls, "upload") {
			t.Errorf("%d: %v %v", version, err, fake.calls)
		}
	}
}

func TestANewRootFileNeedsAHigherVersion(t *testing.T) {
	t.Parallel()

	for version, ok := range map[int]bool{1: false, 2: false, 3: true} {
		err := above(version, rootAt(1), rootAt(2))
		if (err == nil) != ok || !ok && !errors.Is(err, errNotAbove) {
			t.Errorf("%d: %v", version, err)
		}
	}
}

func TestReleaseKeepsTheDraftWithAKeyThatIsNotTheRoot(t *testing.T) {
	t.Parallel()

	fake := draft()
	sign, _ := signingWith(t, fake)
	sign.builtin = writeKeyPair(t, t.TempDir()).pub

	err := sign.release(t.Context(), []string{testTag})
	if !errors.Is(err, errNotRoot) || slices.Contains(fake.calls, "upload") {
		t.Fatalf("%v %v", err, fake.calls)
	}
}

func TestReleaseNeedsOneVersionTag(t *testing.T) {
	t.Parallel()

	fake := draft()
	sign, _ := signingWith(t, fake)

	for _, args := range [][]string{nil, {"1.2.3"}, {testTag, "v1.2.4"}, {"--help-me"}} {
		err := sign.release(t.Context(), args)
		if err == nil || len(fake.calls) != 0 {
			t.Fatalf("%v: %v %v", args, err, fake.calls)
		}
	}
}
