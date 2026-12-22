package initman

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
)

const githubWorkflow = `name: publish
on:
  push:
    tags: ["v*"]
permissions: {}
jobs:
  publish:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      id-token: write
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
      - uses: rattlery/action@e01534c26fb705df985b062d651a2da6fdde45ff # v0.2.2
        with:
          version: v0.4.1
          publish: true
`

const gitlabPipeline = `publish:
  rules:
    - if: $CI_COMMIT_TAG =~ /^v/
  id_tokens:
    RATTLERY_ID_TOKEN:
      aud: api.rattlery.dev
  script:
    - base=https://github.com/rattlery/rtly/releases/download/v0.4.1
    - curl -fsSLO "$base/rtly_linux_amd64.tar.gz" -O "$base/checksums.txt"
    - grep " rtly_linux_amd64.tar.gz$" checksums.txt | sha256sum -c -
    - tar -xzf rtly_linux_amd64.tar.gz rtly
    - ./rtly publish --yes
`

func WriteCI(dir, host string) (string, error) {
	var rel, body string

	switch host {
	case hostGitHub:
		rel, body = filepath.Join(".github", "workflows", "rattlery.yml"), githubWorkflow
	case hostGitLab:
		rel, body = ".gitlab-ci.yml", gitlabPipeline
	default:
		return "", ErrNoHost
	}

	path := filepath.Join(dir, rel)

	err := os.MkdirAll(filepath.Dir(path), ciDirMode)
	if err != nil {
		return "", fmt.Errorf("write %s: %w", rel, err)
	}

	//nolint:gosec // the project folder
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if errors.Is(err, os.ErrExist) {
		return "", fmt.Errorf("%s %w", rel, ErrCIExists)
	}

	if err != nil {
		return "", fmt.Errorf("write %s: %w", rel, err)
	}

	_, err = file.WriteString(body)

	err = errors.Join(err, file.Close())
	if err != nil {
		return "", fmt.Errorf("write %s: %w", rel, err)
	}

	return rel, nil
}
