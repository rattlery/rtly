package initman_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
)

func holds(t *testing.T, body string, want, unwanted []string) {
	t.Helper()

	for _, part := range want {
		if !strings.Contains(body, part) {
			t.Error(part, "is not in", body)
		}
	}

	for _, part := range unwanted {
		if strings.Contains(body, part) {
			t.Error(part, "is in", body)
		}
	}
}

func TestTheTestWorkflowIsAddedOnceAndNothingElseChanges(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	workflows := filepath.Join(root, ".github", "workflows")

	_, err := initman.WriteCI(root, "github", "0.23.0")
	if err != nil {
		t.Fatal(err)
	}

	publish := read(t, filepath.Join(workflows, "rattlery.yml"))

	done, err := initman.WriteTestCI(root, "github", "0.23.0")
	if err != nil || filepath.ToSlash(done.File) != ".github/workflows/rtly-test.yml" {
		t.Fatal(done, err)
	}

	body := read(t, filepath.Join(workflows, "rtly-test.yml"))

	holds(t, body, []string{
		"permissions:\n  contents: read\n", "persist-credentials: false", "# v0.10.0",
		"version: v0.23.0\n          test: true", "pull_request:",
	}, []string{"id-token", "secrets.", "rtly publish"})

	put(t, workflows, "rtly-test.yml", "mine\n")

	done, err = initman.WriteTestCI(root, "github", "0.24.0")
	if err != nil || done.File != "" ||
		read(t, filepath.Join(workflows, "rtly-test.yml")) != "mine\n" ||
		read(t, filepath.Join(workflows, "rattlery.yml")) != publish {
		t.Error(done, err)
	}
}

func TestAFolderGetsATestWorkflowOfItsOwn(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	sub := filepath.Join(root, "one")

	for _, dir := range []string{filepath.Join(root, ".git"), sub} {
		err := os.Mkdir(dir, 0o750)
		if err != nil {
			t.Fatal(err)
		}
	}

	done, err := initman.WriteTestCI(sub, "github", "0.23.0")
	if err != nil || filepath.ToSlash(done.File) != "../.github/workflows/rtly-test-one.yml" {
		t.Fatal(done, err)
	}

	body := read(t, filepath.Join(root, ".github", "workflows", "rtly-test-one.yml"))
	if !strings.Contains(body, "name: test one\n") || !strings.Contains(body, `path: "one"`) {
		t.Error(body)
	}
}

func TestGitLabGetsTheTestJobInANewFileAndAHintForAnOldOne(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	_, err := initman.WriteCI(root, "gitlab", "0.23.0")
	if err != nil {
		t.Fatal(err)
	}

	body := read(t, filepath.Join(root, ".gitlab-ci.yml"))

	done, err := initman.WriteTestCI(root, "gitlab", "0.23.0")
	if err != nil || done.File != "" || done.Add != "" ||
		!strings.Contains(body, "ci/gitlab/test-v0.23.0.yml") {
		t.Fatal(done, err, body)
	}

	put(t, root, ".gitlab-ci.yml", "stages: [build]\n")

	done, err = initman.WriteTestCI(root, "gitlab", "0.23.0")
	if err != nil || !strings.Contains(done.Add, "stage: build") ||
		read(t, filepath.Join(root, ".gitlab-ci.yml")) != "stages: [build]\n" {
		t.Error(done, err)
	}

	job := initman.GitLabTestTemplate("0.23.0")

	holds(t, job, []string{
		"default: rtly-test\n", `"$[[ inputs.job ]]":`, "- unset CI_JOB_TOKEN", "- rtly test\n",
	}, []string{"{{", "prefix", "id_tokens", "publish"})
}
