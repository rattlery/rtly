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
	hostGitHub = "github"
	hostGitLab = "gitlab"
	ciDirMode  = 0o750
)

var (
	ErrNoHost = errors.New(
		"cannot tell GitHub from GitLab: the origin remote is not on github.com or gitlab.com. " +
			"Add one with git remote add origin <url>, then run rtly init --ci",
	)
	ErrCIExists = errors.New(
		"already exists, so it was left as it is: delete it and run rtly init --ci to write it again. " +
			"rattlery.json was saved",
	)
	ErrCIAddJob = errors.New(
		"already exists, so it was left as it is and rattlery.json was saved. Add this job to it",
	)
	ErrCIHasJob = errors.New("already has the job for this package, so nothing needs to change")
)

// tagScript stops a run whose tag and rattlery.json disagree, before the proof build.
const tagScript = `version="$(sed -n 's/.*"version":"\([^"]*\)".*/\1/p' rattlery.json)"
tag="${REF#{{tag}}}"
if [ -n "$REF" ] && [ "${tag#v}" != "$version" ]; then
  echo "tag $REF but rattlery.json says $version"
  exit 1
fi`

const githubWorkflow = `name: publish{{name}}
on:
  push:
    tags: ["{{tag}}v*", "{{tag}}[0-9]*"]
permissions: {}
jobs:
  publish:
    runs-on: ubuntu-latest{{defaults}}
    permissions:
      contents: read
      id-token: write
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
      - uses: rattlery/action@e01534c26fb705df985b062d651a2da6fdde45ff # v0.2.2
        with:
          version: {{version}}
      - name: Check the tag against rattlery.json
        if: github.ref_type == 'tag'
        env:
          REF: ${{ github.ref_name }}
        run: |
          {{check}}
      - name: Install the Rattle toolchain
        run: |
          rtly toolchain install
          echo "$HOME/.rattle/bin" >> "$GITHUB_PATH"
      - run: rtly publish --yes
`

const gitlabPipeline = `publish{{job}}:
  image: buildpack-deps:noble
  rules:
    - if: $CI_COMMIT_TAG =~ /^{{tag}}v?[0-9]/
  id_tokens:
    RATTLERY_ID_TOKEN:
      aud: api.rattlery.dev
  script:{{cd}}
    - |
      REF="$CI_COMMIT_TAG"
      {{check}}
    - tools="$(mktemp -d)"
    - base=https://github.com/rattlery/rtly/releases/download/{{version}}
    - curl -fsSL --output-dir "$tools" -O "$base/rtly_linux_amd64.tar.gz" -O "$base/checksums.txt"
    - (cd "$tools" && grep " rtly_linux_amd64.tar.gz$" checksums.txt | sha256sum -c -)
    - tar -xzf "$tools/rtly_linux_amd64.tar.gz" -C "$tools" rtly
    - curl -fsSLo "$tools/bazel" https://github.com/bazelbuild/bazelisk/releases/download/v1.31.0/bazelisk-linux-amd64
    - echo "37c6c243a5a0d2cb6a16a74012c108c47ae9eb5c0455251881e66e7f393a4ce1  $tools/bazel" | sha256sum -c -
    - chmod +x "$tools/bazel"
    - export PATH="$tools:$HOME/.rattle/bin:$PATH"
    - rtly toolchain install
    - rtly publish --yes
`

func withCheck(body string, indent int) string {
	script := strings.ReplaceAll(tagScript, "\n", "\n"+strings.Repeat(" ", indent))

	return strings.Replace(body, "{{check}}", script, 1)
}

// fit fills the parts that differ for a package below the repository root.
func fit(body string, at place) string {
	name, defaults, job, tag, cd := "", "", "", "", ""

	if at.sub != "" {
		name = " " + at.slug
		defaults = "\n    defaults:\n      run:\n        working-directory: " + strconv.Quote(
			at.sub,
		)
		job = "-" + at.slug
		tag = at.slug + "-"
		cd = "\n    - cd " + strconv.Quote(at.sub)
	}

	return strings.NewReplacer(
		"{{name}}", name, "{{defaults}}", defaults, "{{job}}", job, "{{tag}}", tag, "{{cd}}", cd,
	).Replace(body)
}

// A .gitlab-ci.yml holds every package's job, so deleting it would lose the others.
func addJob(path, rel, job string) error {
	raw, err := os.ReadFile(path) //nolint:gosec // the project folder
	if err != nil {
		return fmt.Errorf("read %s: %w", rel, err)
	}

	if strings.Contains(strings.ReplaceAll(string(raw), "\r\n", "\n"), job) {
		return fmt.Errorf("%s %w", rel, ErrCIHasJob)
	}

	return fmt.Errorf("%s %w:\n\n%s", rel, ErrCIAddJob, job)
}

// WriteCI writes the publish pipeline at the repository root and returns its path from dir.
func WriteCI(dir, host, release string) (string, error) {
	var rel, body string

	at := placeOf(dir)

	switch host {
	case hostGitHub:
		file := "rattlery.yml"
		if at.sub != "" {
			file = "rattlery-" + at.slug + ".yml"
		}

		rel, body = filepath.Join(".github", "workflows", file), withCheck(githubWorkflow, 10)
	case hostGitLab:
		rel, body = ".gitlab-ci.yml", withCheck(gitlabPipeline, 6)
	default:
		return "", ErrNoHost
	}

	body = strings.ReplaceAll(body, "{{version}}", "v"+release)
	path := filepath.Join(at.root, rel)

	if at.sub != "" {
		rel = filepath.Join(strings.Repeat("../", strings.Count(at.sub, "/")+1), rel)
	}

	err := os.MkdirAll(filepath.Dir(path), ciDirMode)
	if err != nil {
		return "", fmt.Errorf("write %s: %w", rel, err)
	}

	//nolint:gosec // the project folder
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if errors.Is(err, os.ErrExist) {
		if host == hostGitLab && at.sub != "" {
			return "", addJob(path, rel, fit(body, at))
		}

		return "", fmt.Errorf("%s %w", rel, ErrCIExists)
	}

	if err != nil {
		return "", fmt.Errorf("write %s: %w", rel, err)
	}

	_, err = file.WriteString(fit(body, at))

	err = errors.Join(err, file.Close())
	if err != nil {
		return "", fmt.Errorf("write %s: %w", rel, err)
	}

	return rel, nil
}
