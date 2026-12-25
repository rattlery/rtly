package bazel_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
)

func tree(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := t.TempDir()

	for name, text := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))

		err := os.MkdirAll(filepath.Dir(full), 0o750)
		if err == nil {
			err = os.WriteFile(full, []byte(text), 0o600)
		}

		if err != nil {
			t.Fatal(err)
		}
	}

	return dir
}

func TestUsesReadsTheBuildFilesBazelBuilds(t *testing.T) {
	t.Parallel()

	const line = "deps = [\"@rtly_acme_lib//:lib\"]\n"

	dir := tree(t, map[string]string{
		moduleBazel:           "",
		".gitignore":          "local/\n",
		"BUILD.bazel":         line,
		"BUILD":               line,
		"local/BUILD":         line,
		"nested/MODULE.bazel": "",
		"nested/BUILD":        line,
		"vendor/x/BUILD":      line,
		"node_modules/BUILD":  line,
		"bazel-old/BUILD":     line,
		".cache/BUILD":        line,
	})

	//nolint:gosec // a test folder
	git := exec.CommandContext(t.Context(), "git", "-C", dir, "init", "-q")

	err := git.Run()
	if err != nil {
		t.Fatal(err)
	}

	uses := bazel.Uses(dir, "rtly_acme_lib")
	got := make([]string, 0, len(uses))

	for _, use := range uses {
		got = append(got, use.File)
	}

	if want := []string{"BUILD.bazel", "local/BUILD"}; !slices.Equal(got, want) {
		t.Error(got)
	}
}
