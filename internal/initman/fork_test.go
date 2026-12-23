package initman_test

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
)

func TestInitSaysWhenTheNameBelongsToAnotherOwner(t *testing.T) {
	t.Parallel()

	dir := project(t)

	for _, args := range [][]string{{gitInit, "-q"}, {gitRemote, gitAdd, gitOrigin, "https://github.com/me/widgets"}} {
		//nolint:gosec // fixed git calls
		out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).
			CombinedOutput()
		if err != nil {
			t.Fatalf("git: %v: %s", err, out)
		}
	}

	for name, said := range map[string]bool{
		"github.com/upstream/widgets": true, "github.com/me/widgets": false,
	} {
		opts := options()
		opts.Name = name

		_ = initman.Infer(t.Context(), dir, opts) //nolint:errcheck // only the notes matter here

		if strings.Contains(
			strings.Join(opts.Notes, " "),
			"rtly init --name github.com/me/widgets",
		) != said {
			t.Errorf("%s: notes %q", name, opts.Notes)
		}
	}
}
