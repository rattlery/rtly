package initman_test

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
)

func TestInitTidiesTheNameAndVersionAndSaysSo(t *testing.T) {
	t.Parallel()

	for url, want := range map[string]string{
		"https://github.com/acme/rules_x.rtl.git": "github.com/acme/rules-x-rtl",
		"git@github-work:acme/widgets":            "",
	} {
		dir := project(t)

		for _, args := range [][]string{{gitInit, "-q"}, {gitRemote, gitAdd, gitOrigin, url}} {
			//nolint:gosec // fixed git calls
			out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).
				CombinedOutput()
			if err != nil {
				t.Fatalf("git: %v: %s", err, out)
			}
		}

		opts := options()
		opts.Name, opts.Version = "", "v1.2.0"

		err := initman.Infer(t.Context(), dir, opts)
		if err != nil && !errors.Is(err, initman.ErrMissing) {
			t.Fatal(err)
		}

		if opts.Name != want || opts.Version != "1.2.0" ||
			strings.Contains(strings.Join(opts.Notes, " "), "--name") != (want == "") {
			t.Errorf("%s: name %q, version %q, notes %q", url, opts.Name, opts.Version, opts.Notes)
		}
	}
}
