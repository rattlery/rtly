package initman

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	gitlabTestJob = "rtly-test"
	action0100    = "0000000000000000000000000000000000000000 # v0.10.0"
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

// The job's own tokens go before the package's setup commands run. It stands in the file itself,
// so nothing the hub lacks can stop a pipeline that also publishes.
const gitlabTestPipeline = `rtly-test{{job}}:
  image: buildpack-deps:noble{{stage}}
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
  script:{{cd}}
` + gitlabTools + `    - git remote set-url origin "$CI_PROJECT_URL.git"
    - unset CI_JOB_TOKEN CI_JOB_JWT CI_REPOSITORY_URL
    - unset CI_REGISTRY_PASSWORD CI_DEPLOY_PASSWORD CI_DEPENDENCY_PROXY_PASSWORD
    - rtly test
`

// TestCI is what WriteTestCI did: the file it wrote, the job to add to a file it left alone,
// or the file that already runs the tests.
type TestCI struct{ File, Add, Had string }

// testPlace is the folder of the Bazel module that holds dir: its tests run from there.
func testPlace(dir string) place {
	where := placeOf(dir)

	for sub := where.sub; ; sub = path.Dir(sub) {
		if sub == "." {
			sub = ""
		}

		folder := filepath.Join(where.root, filepath.FromSlash(sub))

		_, err := os.Stat(filepath.Join(folder, "MODULE.bazel"))
		if err == nil {
			return placeOf(folder)
		}

		if sub == "" {
			return where
		}
	}
}

func gitlabTestText(release string, where place, stage string) string {
	if stage != "" {
		stage = "\n  stage: " + stage
	}

	return fit(strings.NewReplacer(
		"{{stage}}", stage, "{{version}}", "v"+release,
	).Replace(gitlabTestPipeline), where)
}

// WriteTestCI adds the test run where there is none, and never changes a file.
func WriteTestCI(dir, host, release string) (TestCI, error) {
	var done TestCI

	where := testPlace(dir)

	if host == hostGitLab {
		raw, err := os.ReadFile(filepath.Join(where.root, gitlabFile))
		if err != nil {
			return done, fmt.Errorf("read .gitlab-ci.yml: %w", err)
		}

		text := strings.ReplaceAll(string(raw), "\r\n", "\n")
		job := gitlabTestJob

		if where.sub != "" {
			job += "-" + where.slug
		}

		if jobOf(text, job+":") != "" {
			done.Had = gitlabFile
		} else {
			done.Add = gitlabTestText(release, where, lastStage(text))
		}

		return done, nil
	}

	return writeTestWorkflow(where, placeOf(dir).sub, release)
}

// writeTestWorkflow gives the file's path from the folder from.
func writeTestWorkflow(where place, from, release string) (TestCI, error) {
	var done TestCI

	name, folder, file := "", "", "rtly-test.yml"
	if where.sub != "" {
		name = " " + where.slug
		folder = "\n          path: " + strconv.Quote(where.sub)
		file = "rtly-test-" + where.slug + ".yml"
	}

	rel := filepath.Join(".github", "workflows", file)
	full := filepath.Join(where.root, rel)

	if from != "" {
		rel = filepath.Join(strings.Repeat("../", strings.Count(from, "/")+1), rel)
	}

	err := os.MkdirAll(filepath.Dir(full), ciDirMode)
	if err != nil {
		return done, fmt.Errorf("write %s: %w", rel, err)
	}

	err = createCI(full, strings.NewReplacer(
		"{{name}}", name, "{{path}}", folder, "{{version}}", "v"+release,
	).Replace(githubTestWorkflow))

	switch {
	case errors.Is(err, os.ErrExist):
		done.Had = rel
	case err != nil:
		return done, fmt.Errorf("write %s: %w", rel, err)
	default:
		done.File = rel
	}

	return done, nil
}
