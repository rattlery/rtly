package claims_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

var errNoAVX2 = errors.New("no AVX2")

func TestMissingProgramsNamesBazelAndGccTogether(t *testing.T) {
	t.Parallel()

	dir := tree(t, map[string]string{"gcc/BUILD": lib1("gcc"), "gcc/src/lib.rt": "x"})
	none := func(string) (string, error) { return "", errors.ErrUnsupported }

	err := claims.MissingPrograms(dir, none)
	if !errors.Is(err, claims.ErrNoPrograms) || !strings.Contains(err.Error(), "bazel and gcc") ||
		!strings.Contains(err.Error(), "bazelisk/releases") {
		t.Errorf("got %v", err)
	}

	all := func(name string) (string, error) { return name, nil }

	err = claims.MissingPrograms(dir, all)
	if err != nil {
		t.Errorf("got %v", err)
	}
}

func TestPublishNeedsSaysWhatStopsAPublish(t *testing.T) {
	t.Parallel()

	none := func(string) (string, error) { return "", errors.ErrUnsupported }
	all := func(name string) (string, error) { return name, nil }
	bazel := tree(t, map[string]string{
		"rattlery.json": "{}", "gcc/BUILD": lib1("gcc"), "gcc/src/lib.rt": "x",
	})
	empty := t.TempDir()

	for _, test := range []struct {
		dir   string
		look  func(string) (string, error)
		cpu   error
		want  []string
		ready bool
	}{
		{bazel, all, nil, []string{"possible here", "bazel, gcc and a CPU with AVX2"}, true},
		{bazel, none, nil, []string{"would stop", "bazel and gcc", "Bazelisk"}, false},
		{bazel, all, errNoAVX2, []string{"would stop", "no AVX2"}, false},
		{empty, none, nil, []string{"no package", "rtly new", "Bazelisk"}, false},
		{empty, all, nil, []string{"rtly new", "all found"}, true},
	} {
		got, ready := claims.PublishNeeds(test.dir, test.look, test.cpu)
		if ready != test.ready {
			t.Errorf("ready %v: %q", ready, got)
		}

		for _, want := range test.want {
			if !strings.Contains(got, want) {
				t.Errorf("no %q in %q", want, got)
			}
		}
	}
}

func TestNoBazelSaysWhichToInstall(t *testing.T) {
	t.Parallel()

	got := claims.ErrNoBazel.Error()
	if !strings.Contains(got, "Bazelisk") || !strings.Contains(got, "bazelisk/releases") {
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
