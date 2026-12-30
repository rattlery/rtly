package initman_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
)

// The hub's test pins the same hash for the file it serves.
func TestGitLabTemplateIsWhatTheHubServes(t *testing.T) {
	t.Parallel()

	sum := sha256.Sum256([]byte(initman.GitLabTemplate("0.13.1")))

	const pinned = "8ad11fd4ed0102a2da7dcfd067fc52705f68c4239f571382a4b865cd4089dbe7"

	got := hex.EncodeToString(sum[:])
	if got != pinned {
		t.Errorf("template hash %s", got)
	}

	dir := t.TempDir()

	rel, err := initman.WriteCI(dir, gitlabHost, "0.13.1")
	if err != nil {
		t.Fatal(err)
	}

	want := "include:\n  - remote: https://rattlery.dev/ci/gitlab/publish-v0.13.1.yml\n" +
		"    integrity: sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "\n"

	tests := "  - remote: https://rattlery.dev/ci/gitlab/test-v0.13.1.yml\n"
	if got := read(t, filepath.Join(dir, rel)); !strings.HasPrefix(got, want+tests) {
		t.Errorf("got:\n%s", got)
	}
}

func TestExistingStagesGetTheLastOne(t *testing.T) {
	t.Parallel()

	for file, stage := range map[string]string{
		"stages:\n  - build\n  # later\n  - deploy # last\n\nbuild:\n  script: [make]\n": "deploy",
		"stages: [build, release]\n": "release",
		"build:\n  script: [make]\n": "",
	} {
		dir := t.TempDir()
		put(t, dir, ".gitlab-ci.yml", file)

		_, err := initman.WriteCI(dir, gitlabHost, "9.8.7")
		if !errors.Is(err, initman.ErrCIAddJob) {
			t.Fatalf("%q: %v", file, err)
		}

		if stage == "" && strings.Contains(err.Error(), "stage:") ||
			stage != "" && !strings.Contains(err.Error(), "inputs:\n      stage: "+stage+"\n") {
			t.Errorf("%q: %v", file, err)
		}
	}
}

func TestOlderLongJobIsOfferedAsAnInclude(t *testing.T) {
	t.Parallel()

	template := initman.GitLabTemplate("9.8.7")
	_, job, _ := strings.Cut(template, "---\n")
	job = strings.NewReplacer(
		`"$[[ inputs.job ]]":`, "publish:",
		"  stage: $[[ inputs.stage ]]\n", "",
		"$[[ inputs.image ]]", "buildpack-deps:noble",
		"  tags: $[[ inputs.tags ]]\n", "",
		"\n    - cd \"$[[ inputs.folder ]]\"", "",
		"$[[ inputs.prefix ]]", "",
	).Replace(job)

	for _, before := range []string{"", "test:\n  script: [make]\n\n"} {
		dir := t.TempDir()
		path := filepath.Join(dir, ".gitlab-ci.yml")
		put(t, dir, ".gitlab-ci.yml", before+job)

		_, err := initman.WriteCI(dir, gitlabHost, "9.9.0")
		if got := read(t, path); err != nil || !strings.HasPrefix(got, before+"include:\n") ||
			strings.Contains(got, "rtly publish") {
			t.Errorf("%v\n%s", err, got)
		}
	}

	dir := t.TempDir()
	put(t, dir, ".gitlab-ci.yml", "include:\n  - local: a.yml\n\n"+job)

	_, err := initman.WriteCI(dir, gitlabHost, "9.9.0")
	if !errors.Is(err, initman.ErrCIReplaceJob) {
		t.Errorf("with another include: %v", err)
	}
}

func TestUpdatedIncludeKeepsTheUsersInputs(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, ".gitlab-ci.yml")

	_, err := initman.WriteCI(dir, gitlabHost, "9.8.7")
	if err != nil {
		t.Fatal(err)
	}

	tests := "  - remote: https://rattlery.dev/ci/gitlab/test-"
	mine := "    inputs:\n      tags: [mine]\n"
	put(t, dir, ".gitlab-ci.yml", strings.Replace(read(t, path), tests, mine+tests, 1))

	_, err = initman.WriteCI(dir, gitlabHost, "9.9.0")
	got := read(t, path)

	if err != nil || !strings.Contains(got, "publish-v9.9.0.yml") ||
		!strings.Contains(got, mine+tests+"v9.8.7.yml") ||
		strings.Count(got, "integrity:") != 2 {
		t.Errorf("%v\n%s", err, got)
	}
}
