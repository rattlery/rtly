package initman_test

import (
	"os/exec"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
)

func TestGitLabSubgroupOrigin(t *testing.T) {
	t.Parallel()

	for remote, space := range map[string]string{
		"git@gitlab.com:Stdx/Libs/geometry.git":         "stdx/libs",
		"https://gitlab.com/stdx/libs/geometry":         "stdx/libs",
		"ssh://git@gitlab.com:22/stdx/geometry.git":     "stdx",
		"https://github.com/stdx/geometry.git":          "",
		"git@gitlab.example.com:stdx/libs/geometry.git": "",
	} {
		dir := t.TempDir()

		for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", remote}} {
			//nolint:gosec // fixed arguments in a temp folder
			out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).
				CombinedOutput()
			if err != nil {
				t.Fatalf("git: %v %s", err, out)
			}
		}

		if got := initman.GitLabSpace(t.Context(), dir); got != space {
			t.Errorf("%s: space %q, want %q", remote, got, space)
		}
	}
}
