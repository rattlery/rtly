package initman_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
)

const releasedGitHub = `name: publish
on:
  push:
    tags: ["v*"]
`

func read(t *testing.T, path string) string {
	t.Helper()

	raw, err := os.ReadFile(path) //nolint:gosec // a temp folder
	if err != nil {
		t.Fatal(err)
	}

	return string(raw)
}

func TestExistingCIIsUpdatedOnlyWhenRtlyWroteIt(t *testing.T) {
	t.Parallel()

	for _, host := range []string{githubHost, gitlabHost} {
		dir := t.TempDir()

		rel, err := initman.WriteCI(dir, host, "9.8.7")
		if err != nil {
			t.Fatal(err)
		}

		_, err = initman.WriteCI(dir, host, "9.9.0")
		if !errors.Is(err, initman.ErrCIOurs) || strings.Contains(err.Error(), "delete") {
			t.Fatalf("%s: %v", host, err)
		}

		_, err = initman.UpdateCI(dir, host, "9.9.0")
		if err != nil || !strings.Contains(read(t, filepath.Join(dir, rel)), "v9.9.0") {
			t.Fatalf("%s: not updated: %v", host, err)
		}

		leavesForeignFileAlone(t, host, dir, rel)
	}
}

func leavesForeignFileAlone(t *testing.T, host, dir, rel string) {
	t.Helper()

	mine := releasedGitHub + "# mine\n"
	want := "rattlery-publish.yml:\n\nname: publish"

	if host == gitlabHost {
		mine = "publish:\n  script: [make]\n"
		want = "\n\nrattlery-publish:\n"
	}

	put(t, dir, rel, mine)

	_, err := initman.UpdateCI(dir, host, "9.9.0")
	if err == nil || strings.Contains(err.Error(), "delete") ||
		read(t, filepath.Join(dir, rel)) != mine {
		t.Fatalf("%s: touched a file rtly did not write: %v", host, err)
	}

	if !strings.Contains(err.Error(), want) {
		t.Errorf("%s: %v", host, err)
	}
}

func TestUpdateCIKeepsTheOtherGitLabJobs(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	_, err := initman.WriteCI(dir, "gitlab", "9.8.7")
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, ".gitlab-ci.yml")
	put(t, dir, ".gitlab-ci.yml", read(t, path)+"\ntest:\n  script: [make test]\n")

	_, err = initman.UpdateCI(dir, "gitlab", "9.9.0")
	got := read(t, path)

	if err != nil || !strings.Contains(got, "v9.9.0") ||
		!strings.Contains(got, "\n\ntest:\n  script: [make test]\n") {
		t.Errorf("%v\n%s", err, got)
	}
}
