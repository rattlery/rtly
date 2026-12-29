package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/release"
)

const (
	productFlag = "-product"
	editorsName = string(release.Editors)
)

func editorsDraft() *fakeGH {
	fake := draft()
	fake.draft = map[string]string{}
	sum := sha256.Sum256([]byte("package"))
	names := release.Editors.Listed(testTag)
	lines := make([]string, len(names))

	for i, name := range names {
		fake.draft[name] = "package"
		lines[i] = hex.EncodeToString(sum[:]) + "  " + name + "\n"
	}

	fake.draft[sumsName] = strings.Join(lines, "")

	return fake
}

func TestReleaseSignsAnEditorsDraftAsEditorsOnly(t *testing.T) {
	t.Parallel()

	fake := editorsDraft()
	sign, pair := signingWith(t, fake)
	sign.served = func(context.Context) ([]byte, error) { return nil, errNotServed }

	err := sign.release(context.Background(), []string{productFlag, editorsName, testTag})
	if err != nil {
		t.Fatal(err)
	}

	sums := []byte(fake.draft[sumsName])
	keys := []hybrid.PublicKey{pair.pub}

	_, err = release.Editors.Verify(keys, testTag, sums, fake.uploaded)
	if err != nil {
		t.Error(err)
	}

	_, err = release.Rtly.Verify(keys, testTag, sums, fake.uploaded)
	if !errors.Is(err, release.ErrInvalid) {
		t.Error("the editors signature passes as rtly:", err)
	}

	if !slices.Contains(fake.edited, "rattlery/editors") ||
		slices.Contains(fake.edited, releaseRepo) {
		t.Error(fake.edited)
	}
}

func TestReleaseRefusesTheOtherProductsDraft(t *testing.T) {
	t.Parallel()

	for product, fake := range map[string]*fakeGH{editorsName: draft(), "rtly": editorsDraft()} {
		sign, _ := signingWith(t, fake)

		err := sign.release(context.Background(), []string{productFlag, product, testTag})
		if !errors.Is(err, errIncomplete) || fake.uploaded != nil {
			t.Error(product, err)
		}
	}
}

func TestReleaseRefusesChecksumsThatLeaveAPackageOut(t *testing.T) {
	t.Parallel()

	fake := editorsDraft()
	_, rest, _ := strings.Cut(fake.draft[sumsName], "\n")
	fake.draft[sumsName] = rest
	sign, _ := signingWith(t, fake)

	err := sign.release(context.Background(), []string{productFlag, editorsName, testTag})
	if !errors.Is(err, errIncomplete) || fake.uploaded != nil {
		t.Error(err)
	}
}

func TestReleaseKnowsNoOtherProduct(t *testing.T) {
	t.Parallel()

	fake := draft()
	sign, _ := signingWith(t, fake)

	err := sign.release(context.Background(), []string{productFlag, "seeds", testTag})
	if !errors.Is(err, errReleaseUsage) || len(fake.calls) != 0 {
		t.Error(err, fake.calls)
	}
}
