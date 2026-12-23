package initman_test

import (
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
)

func TestGitLabOriginGivesItsOwnName(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	for _, args := range [][]string{
		{"init", "-q"},
		{"remote", "add", "origin", "git@gitlab.com:Group/Sub/widgets.git"},
	} {
		cmd := exec.CommandContext( //nolint:gosec // fixed arguments
			t.Context(), "git", append([]string{"-C", dir}, args...)...)

		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}

	opts := &initman.Options{ //nolint:exhaustruct_v5 // inferred
		License: "MIT",
	}
	_ = initman.Infer(t.Context(), dir, opts) //nolint:errcheck // only the name matters here

	warnings := slices.DeleteFunc(slices.Clone(opts.Notes), func(note string) bool {
		return !strings.Contains(note, "cannot be published yet")
	})
	if opts.Name != "gitlab.com/group/sub/widgets" || len(warnings) != 0 {
		t.Fatalf("name %q, notes %q", opts.Name, opts.Notes)
	}

	if initman.Unpublishable("codeberg.org/group/widgets") == "" {
		t.Error("another host gives no warning")
	}

	if got := initman.HostName(t.Context(), dir, "group/tool"); got != "gitlab.com/group/tool" {
		t.Errorf("new writes %q", got)
	}
}
