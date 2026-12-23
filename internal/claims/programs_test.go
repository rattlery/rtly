package claims_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func TestMissingProgramsNamesBazelAndGccTogether(t *testing.T) {
	t.Parallel()

	dir := tree(t, map[string]string{"gcc/BUILD": lib1("gcc"), "gcc/src/lib.rt": "x"})
	none := func(string) (string, error) { return "", errors.ErrUnsupported }

	err := claims.MissingPrograms(dir, none)
	if !errors.Is(err, claims.ErrNoPrograms) || !strings.Contains(err.Error(), "bazel and gcc") ||
		!strings.Contains(err.Error(), "releases/tag/9.3.1") {
		t.Errorf("got %v", err)
	}

	all := func(name string) (string, error) { return name, nil }

	err = claims.MissingPrograms(dir, all)
	if err != nil {
		t.Errorf("got %v", err)
	}
}

func TestNoBazelSaysWhichToInstall(t *testing.T) {
	t.Parallel()

	got := claims.ErrNoBazel.Error()
	if !strings.Contains(got, "Bazel 9.3.1") || !strings.Contains(got, "releases/tag/9.3.1") {
		t.Errorf("got %q", got)
	}
}

func TestDetectCallsNothingProvedBeforeTheBuild(t *testing.T) {
	t.Parallel()

	got := claims.Detect(
		tree(t, map[string]string{"solo/BUILD": lib1("solo"), "solo/src/lib.rt": "x"}),
	)
	if len(got) == 0 || !strings.HasSuffix(got[0], ", claimed once the Bazel build proves it") {
		t.Errorf("got %q", got)
	}
}

func TestDetectCountsTheLibrariesInsteadOfRefusingToPick(t *testing.T) {
	t.Parallel()

	got := claims.Detect(tree(t, map[string]string{
		"one/BUILD": lib1("one"), "one/src/lib.rt": "x",
		"two/BUILD": lib1("two"), "two/src/lib.rt": "x",
	}))
	if len(got) != 1 || !strings.HasPrefix(got[0], "2 libraries will be claimed") {
		t.Errorf("got %q", got)
	}
}
