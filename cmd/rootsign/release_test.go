package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/release"
)

const (
	testTag  = "v1.2.3"
	testSums = "%s  rtly_linux_amd64.tar.gz\n"
)

func sums() []byte { return []byte(fmt.Sprintf(testSums, strings.Repeat("a", 64))) }

type fakeGH struct {
	calls    []string
	uploaded []byte
}

func (f *fakeGH) run(_ context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args[1])

	if args[1] == "upload" {
		data, err := os.ReadFile(args[3])
		f.uploaded = data

		return nil, err //nolint:wrapcheck // test fake
	}

	return sums(), nil
}

func signingWith(t *testing.T, fake *fakeGH) (*signing, keyPair) {
	t.Helper()

	pair := writeKeyPair(t, t.TempDir())
	store := vault{load: func() ([]byte, error) { return readFile(pair.path) }, save: nil}

	return &signing{store: store, run: fake.run, out: new(bytes.Buffer), builtin: pair.pub}, pair
}

func TestReleaseSignsUploadsThenPublishes(t *testing.T) {
	t.Parallel()

	fake := &fakeGH{calls: nil, uploaded: nil}
	sign, pair := signingWith(t, fake)

	err := sign.release(t.Context(), []string{testTag})
	if err != nil || !slices.Equal(fake.calls, []string{"download", "upload", "edit"}) {
		t.Fatalf("%v %v", err, fake.calls)
	}

	_, err = release.Verify([]hybrid.PublicKey{pair.pub}, sums(), fake.uploaded)
	if err != nil {
		t.Fatal(err)
	}
}

func TestReleaseKeepsTheDraftWithAKeyThatIsNotTheRoot(t *testing.T) {
	t.Parallel()

	fake := &fakeGH{calls: nil, uploaded: nil}
	sign, _ := signingWith(t, fake)
	sign.builtin = writeKeyPair(t, t.TempDir()).pub

	err := sign.release(t.Context(), []string{testTag})
	if !errors.Is(err, errNotRoot) || !slices.Equal(fake.calls, []string{"download"}) {
		t.Fatalf("%v %v", err, fake.calls)
	}
}

func TestReleaseNeedsOneVersionTag(t *testing.T) {
	t.Parallel()

	fake := &fakeGH{calls: nil, uploaded: nil}
	sign, _ := signingWith(t, fake)

	for _, args := range [][]string{nil, {"1.2.3"}, {testTag, "v1.2.4"}, {"--help-me"}} {
		err := sign.release(t.Context(), args)
		if err == nil || len(fake.calls) != 0 {
			t.Fatalf("%v: %v %v", args, err, fake.calls)
		}
	}
}
