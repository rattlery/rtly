package initman_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
)

func TestSecondGitLabPackageGetsItsJobToPaste(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	first, second := filepath.Join(root, "one"), filepath.Join(root, "two")

	for _, dir := range []string{filepath.Join(root, ".git"), first, second} {
		err := os.Mkdir(dir, 0o750)
		if err != nil {
			t.Fatal(err)
		}
	}

	_, err := initman.WriteCI(first, "gitlab", "9.8.7")
	if err != nil {
		t.Fatal(err)
	}

	_, err = initman.WriteCI(second, "gitlab", "9.8.7")
	if !errors.Is(err, initman.ErrCIAddJob) || strings.Contains(err.Error(), "delete") {
		t.Fatalf("err = %v", err)
	}

	_, job, _ := strings.Cut(err.Error(), "\n\n")
	for _, part := range []string{"include:\n", "job: publish-two\n", `folder: "two"`} {
		if !strings.Contains(job, part) {
			t.Fatalf("job lacks %q:\n%s", part, job)
		}
	}

	path := filepath.Join(root, ".gitlab-ci.yml")

	raw, err := os.ReadFile(path) //nolint:gosec // a temp folder
	if err != nil {
		t.Fatal(err)
	}

	put(t, root, ".gitlab-ci.yml", string(raw)+strings.TrimPrefix(job, "include:\n"))

	_, err = initman.WriteCI(second, "gitlab", "9.8.7")
	if !errors.Is(err, initman.ErrCIHasJob) {
		t.Errorf("after pasting: %v", err)
	}
}
