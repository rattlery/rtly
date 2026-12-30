package initman

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	gitlabTestBase = "https://rattlery.dev/ci/gitlab/test-"
	gitlabTestJob  = "rtly-test"
	action0100     = "0000000000000000000000000000000000000000 # v0.10.0"
)

const githubTestWorkflow = `name: test{{name}}
on:
  push:
    branches: ["**"]
  pull_request:
permissions:
  contents: read
jobs:
  test:
    if: github.event_name == 'pull_request' || github.ref_name == github.event.repository.default_branch
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
      - uses: rattlery/action@` + action0100 + `
        with:
          version: {{version}}{{path}}
          test: true` + freeDisk + `
`

// The job's own tokens go before the package's setup commands run.
const gitlabTestPipeline = `rtly-test{{job}}:
  image: buildpack-deps:noble
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
  script:{{cd}}
` + gitlabTools + `    - git remote set-url origin "$CI_PROJECT_URL.git"
    - unset CI_JOB_TOKEN CI_JOB_JWT CI_REPOSITORY_URL
    - unset CI_REGISTRY_PASSWORD CI_DEPLOY_PASSWORD CI_DEPENDENCY_PROXY_PASSWORD
    - rtly test
`

// TestCI is what WriteTestCI did: the file it wrote, or what to add to a file it left alone.
type TestCI struct{ File, Add string }

// GitLabTestTemplate is the test job the hub serves for a release, in the exact bytes a project pins.
func GitLabTestTemplate(release string) string {
	head, _, _ := strings.Cut(gitlabInputs, "    prefix:")
	_, tags, _ := strings.Cut(gitlabInputs, "such as my-lib-.\n")

	return strings.Replace(head, "default: publish", "default: "+gitlabTestJob, 1) + tags +
		strings.NewReplacer(
			"rtly-test{{job}}:",
			`"$[[ inputs.job ]]":`,
			"  image: buildpack-deps:noble\n",
			"  stage: $[[ inputs.stage ]]\n  image: $[[ inputs.image ]]\n  tags: $[[ inputs.tags ]]\n",
			"{{cd}}",
			"\n    - cd \"$[[ inputs.folder ]]\"",
			"{{version}}",
			"v"+release,
		).Replace(gitlabTestPipeline)
}

func testJobName(where place) string {
	if where.sub == "" {
		return gitlabTestJob
	}

	return gitlabTestJob + "-" + where.slug
}

func gitlabTestItem(release string, where place, stage string) string {
	inputs := ""

	if job := testJobName(where); job != gitlabTestJob {
		inputs += "\n      job: " + job
	}

	if stage != "" {
		inputs += "\n      stage: " + stage
	}

	if where.sub != "" {
		inputs += "\n      folder: " + strconv.Quote(where.sub)
	}

	if inputs != "" {
		inputs = "\n    inputs:" + inputs
	}

	remote, integrity := pinOf(gitlabTestBase, release, GitLabTestTemplate(release))

	return "  - " + remote + "\n    " + integrity + inputs + "\n"
}

func hasTestInclude(text string, where place) bool {
	for _, item := range strings.Split(text, "- remote: "+gitlabTestBase)[1:] {
		item, _, _ = strings.Cut(item, "- remote:")
		job := gitlabTestJob

		for line := range strings.Lines(item) {
			if name, found := strings.CutPrefix(strings.TrimSpace(line), "job: "); found {
				job = name
			}
		}

		if job == testJobName(where) {
			return true
		}
	}

	return false
}

// WriteTestCI adds the test pipeline where there is none, and never changes a file.
func WriteTestCI(dir, host, release string) (TestCI, error) {
	var done TestCI

	where := placeOf(dir)

	if host == hostGitLab {
		raw, err := os.ReadFile(filepath.Join(where.root, ".gitlab-ci.yml"))
		if err != nil {
			return done, fmt.Errorf("read .gitlab-ci.yml: %w", err)
		}

		if !hasTestInclude(string(raw), where) {
			done.Add = "include:\n" + gitlabTestItem(release, where, lastStage(string(raw)))
		}

		return done, nil
	}

	name, path, file := "", "", "rtly-test.yml"
	if where.sub != "" {
		name = " " + where.slug
		path = "\n          path: " + strconv.Quote(where.sub)
		file = "rtly-test-" + where.slug + ".yml"
	}

	rel := filepath.Join(".github", "workflows", file)
	full := filepath.Join(where.root, rel)

	if where.sub != "" {
		rel = filepath.Join(strings.Repeat("../", strings.Count(where.sub, "/")+1), rel)
	}

	err := os.MkdirAll(filepath.Dir(full), ciDirMode)
	if err != nil {
		return done, fmt.Errorf("write %s: %w", rel, err)
	}

	err = createCI(full, strings.NewReplacer(
		"{{name}}", name, "{{path}}", path, "{{version}}", "v"+release,
	).Replace(githubTestWorkflow))

	switch {
	case errors.Is(err, os.ErrExist):
	case err != nil:
		return done, fmt.Errorf("write %s: %w", rel, err)
	default:
		done.File = rel
	}

	return done, nil
}
