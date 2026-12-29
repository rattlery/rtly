package initman_test

import (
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
		if err != nil || !strings.Contains(read(t, filepath.Join(dir, rel)), "v9.9.0") {
			t.Fatalf("%s: not updated: %v", host, err)
		}

		leavesForeignFileAlone(t, host, dir, rel)
	}
}

func TestCIFromBeforeTheNewTagCheckIsUpdated(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	rel, err := initman.WriteCI(dir, githubHost, "9.8.7")
	if err != nil {
		t.Fatal(err)
	}

	fresh := read(t, filepath.Join(dir, rel))
	head, rest, found := strings.Cut(fresh, `version="$(tr`)
	_, tail, tagged := strings.Cut(rest, `tag="${REF#`)

	if !found || !tagged {
		t.Fatal(fresh)
	}

	old := head +
		`version="$(sed -n 's/.*"version":"\([^"]*\)".*/\1/p' rattlery.json)"` + "\n          " +
		`tag="${REF#` + tail
	old = strings.Replace(old, `from rattlery.json"`,
		`from rattlery.json: it is not in canonical form"`, 1)
	old = strings.Replace(old, tagNext, `"`, 1)
	put(t, dir, rel, looseFilter(withoutFreeDisk(old)))

	_, err = initman.WriteCI(dir, githubHost, "9.8.7")
	if err != nil || read(t, filepath.Join(dir, rel)) != fresh {
		t.Fatalf("not updated: %v", err)
	}
}

func leavesForeignFileAlone(t *testing.T, host, dir, rel string) {
	t.Helper()

	mine := releasedGitHub + "# mine\n"
	want := "rattlery-publish.yml:\n\nname: publish"

	if host == gitlabHost {
		mine = "publish:\n  script: [make]\n"
		want = "job: rattlery-publish\n"
	}

	put(t, dir, rel, mine)

	_, err := initman.WriteCI(dir, host, "9.9.0")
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

	_, err = initman.WriteCI(dir, "gitlab", "9.9.0")
	got := read(t, path)

	if err != nil || !strings.Contains(got, "v9.9.0") ||
		!strings.Contains(got, "\n\ntest:\n  script: [make test]\n") {
		t.Errorf("%v\n%s", err, got)
	}
}
