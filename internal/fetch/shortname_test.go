package fetch_test

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"golang.org/x/mod/semver"
)

func TestShortNamesAreReadUntil015(t *testing.T) {
	t.Parallel()

	const hex = "github.com/rattlery/hex"

	for typed, want := range map[string]string{
		"rattlery/hex":       hex,
		hex:                  hex,
		"gitlab.com/a/b/hex": "gitlab.com/a/b/hex",
		"hex":                "hex",
	} {
		if got := fetch.FullName(typed); got != want {
			t.Errorf("FullName(%q) = %q, want %q", typed, got, want)
		}
	}

	tags, err := exec.CommandContext(t.Context(), "git", "tag", "--list", "v*").Output()
	if err != nil {
		t.Fatal(err)
	}

	for tag := range strings.FieldsSeq(string(tags)) {
		if semver.Compare(tag, "v0.15.0") >= 0 {
			t.Fatalf("%s is tagged: delete FullOwner, FullName and typed short names", tag)
		}
	}
}
