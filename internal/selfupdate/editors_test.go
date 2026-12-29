package selfupdate_test

import (
	"errors"
	"testing"

	"github.com/rattlery/core/release"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/selfupdate"
)

func TestRunNeverTakesAnEditorsRelease(t *testing.T) {
	t.Parallel()

	rel := sign(t, "editors")

	sig, err := release.Editors.Sign(rel.signer, "v"+newest, rel.sums)
	if err != nil {
		t.Fatal(err)
	}

	rel.sig = sig

	got, err := update(t, rel, rel.signer.Public())
	if !errors.Is(err, fetch.ErrVerify) || got != untouched {
		t.Fatalf("%v %q", err, got)
	}

	if selfupdate.DefaultBase != "https://github.com/"+release.Rtly.Repo()+"/releases" {
		t.Error("self update looks outside rtly's repository:", selfupdate.DefaultBase)
	}
}
