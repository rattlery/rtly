package initman

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/swap"
)

const (
	hostGitHub   = "github"
	hostGitLab   = "gitlab"
	gitlabFile   = ".gitlab-ci.yml"
	ciDirMode    = swap.DirPerm
	githubIndent = 10
	gitlabIndent = 6
	// Renovate rewrites this line. A pin that a released rtly wrote is also listed in ciexists.go.
	writtenAction = "b71e0b16e61c4781481e80cbc30384a0357dee67 # v0.10.2"
	// A publish runs in its own step, so the action cannot tell that this job proves.
	freeDisk = "\n          free-disk: true"
)

var (
	ErrNoHost = errors.New(
		"cannot tell GitHub from GitLab: the origin remote is not on github.com or gitlab.com. " +
			"A self-hosted GitLab cannot publish from CI: run rtly publish on your own machine. " +
			"With no origin yet, add one with git remote add origin <url>, then run rtly init --ci",
	)
	ErrCIAddJob = errors.New(
		"already exists, so it was left as it is and rattlery.json was saved. " +
			"Add this to it, under include: if it has one",
	)
	ErrCIReplaceJob = errors.New(
		"holds the publish job an older rtly wrote, so it was left as it is and rattlery.json " +
			"was saved. Remove that job and put this under include",
	)
	ErrCIAddFile = errors.New("already exists with other content, so it was left as it is and " +
		"rattlery.json was saved. If it does not publish this package, save this as")
	ErrCIOurs = errors.New("was written by rtly and can be updated in place: " +
		"run rtly init --ci --update-ci. rattlery.json was saved")
	ErrCINewer = errors.New("runs a newer rtly than this one, so it was left as it is and " +
		"rattlery.json was saved: run rtly self update, then rtly init --ci")
	ErrCIHasJob = errors.New(
		"is already up to date for this package, so nothing needs to change",
	)
	ErrCIPublishes = errors.New("already publishes this package and was left as it is")
)

// tagScript stops a run whose tag and rattlery.json disagree, before the proof build.
const tagScript = readVersion + `
tag="${REF#{{tag}}}"
if [ -n "$REF" ] && [ -z "$version" ]; then
  echo "` + unreadVersion + `"
  exit 1
fi
if [ -n "$REF" ] && [ "${tag#v}" != "$version" ]; then
  echo "tag $REF but rattlery.json says $version` + tagNext + `
  exit 1
fi`

const (
	// It drops the white space and the dependency entries, so any layout and key order reads.
	readVersion = `version="$(tr -d ' \t\r\n' <rattlery.json |
  sed 's/{[^{}]*"manifest":[^{}]*}//g' |
  sed -n 's/.*"version":"\([^"]*\)".*/\1/p')"`
	unreadVersion = "cannot read the version from rattlery.json"
	tagNext       = `. Nothing was published."
  echo "Delete this tag, run rtly bump <version>, commit and push the new tag."`
	// What rtly up to 0.14 wrote for the two, which its workflows still hold.
	oldSed           = `sed -n 's/.*"version":"\([^"]*\)".*/\1/p' `
	oldReadVersion   = `version="$(sed -n 's/.*"version":"\([^"]*\)".*/\1/p' rattlery.json)"`
	oldUnreadVersion = unreadVersion + ": it is not in canonical form"
)

// A looser root filter also takes the tags of a folder such as vector or 3d.
const (
	looseTags    = `tags: ["v*", "[0-9]*"]`
	rootTags     = `tags: ["v[0-9]+.[0-9]+.[0-9]+*", "[0-9]+.[0-9]+.[0-9]+*"]`
	threeNumbers = `v?[0-9]+\.[0-9]+\.[0-9]+/`
)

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
      - uses: rattlery/action@` + writtenAction + `
        with:
          version: {{version}}` + freeDisk + `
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

const gitlabTools = `    - tools="$(mktemp -d)"
    - base=https://github.com/rattlery/rtly/releases/download/{{version}}
    - curl -fsSL --output-dir "$tools" -O "$base/rtly_linux_amd64.tar.gz" -O "$base/checksums.txt"
    - (cd "$tools" && grep " rtly_linux_amd64.tar.gz$" checksums.txt | sha256sum -c -)
    - tar -xzf "$tools/rtly_linux_amd64.tar.gz" -C "$tools" rtly
    - curl -fsSLo "$tools/bazel" https://github.com/bazelbuild/bazelisk/releases/download/v1.31.0/bazelisk-linux-amd64
    - echo "37c6c243a5a0d2cb6a16a74012c108c47ae9eb5c0455251881e66e7f393a4ce1  $tools/bazel" | sha256sum -c -
    - chmod +x "$tools/bazel"
    - export PATH="$tools:$HOME/.rattle/bin:$PATH"
    - rtly toolchain install
`

const gitlabPipeline = `publish{{job}}:
  image: buildpack-deps:noble
  rules:
    - if: $CI_COMMIT_TAG =~ /^{{tag}}v?[0-9]+\.[0-9]+\.[0-9]+/
  id_tokens:
    RATTLERY_ID_TOKEN:
      aud: api.rattlery.dev
  script:{{cd}}
    - |
      REF="$CI_COMMIT_TAG"
      {{check}}
` + gitlabTools + `    - rtly publish --yes
`

func indented(script string, indent int) string {
	return strings.ReplaceAll(script, "\n", "\n"+strings.Repeat(" ", indent))
}

func withCheck(body string, indent int) string {
	return strings.Replace(body, "{{check}}", indented(tagScript, indent), 1)
}

// withoutFreeDisk turns what this rtly writes into what rtly 0.19 and 0.20 wrote.
func withoutFreeDisk(body string) string {
	return strings.Replace(body, freeDisk, "", 1)
}

// withShortTag turns what this rtly writes into what rtly up to 0.18 wrote.
func withShortTag(body string) string {
	for _, indent := range []int{githubIndent, gitlabIndent} {
		body = strings.Replace(body, indented(tagNext, indent), `"`, 1)
	}

	return strings.NewReplacer(
		rootTags, looseTags, threeNumbers, `v?[0-9]/`,
	).Replace(body)
}

// withOldCheck turns what this rtly writes into what rtly up to 0.14 wrote.
func withOldCheck(body string) string {
	for _, indent := range []int{githubIndent, gitlabIndent} {
		body = strings.Replace(body, indented(readVersion, indent), oldReadVersion, 1)
	}

	return withShortTag(strings.Replace(body, unreadVersion+`"`, oldUnreadVersion+`"`, 1))
}

// fit fills the parts that differ for a package below the repository root.
func fit(body string, where place) string {
	name, defaults, job, tag, enter := "", "", "", "", ""

	if where.sub != "" {
		name = " " + where.slug
		defaults = "\n    defaults:\n      run:\n        working-directory: " + strconv.Quote(
			where.sub,
		)
		job = "-" + where.slug
		tag = where.prefix()
		enter = "\n    - cd " + strconv.Quote(where.sub)
	}

	if where.sub == "" {
		body = strings.Replace(body, `tags: ["{{tag}}v*", "{{tag}}[0-9]*"]`, rootTags, 1)
	}

	return strings.NewReplacer(
		"{{name}}", name, "{{defaults}}", defaults, "{{job}}", job, "{{tag}}", tag, "{{cd}}", enter,
	).Replace(body)
}

// CITarget is the repository root and the workflow file in it that WriteCI writes.
type CITarget struct{ Root, File string }

type pipeline struct{ file, body string }

// CIFile says what WriteCI writes for dir.
func CIFile(dir, host string) (CITarget, error) {
	where := placeOf(dir)
	found, err := pipelineFor(where, host)

	return CITarget{Root: where.root, File: found.file}, err
}

func pipelineFor(where place, host string) (pipeline, error) {
	switch host {
	case hostGitHub:
		file := "rattlery.yml"
		if where.sub != "" {
			file = "rattlery-" + where.slug + ".yml"
		}

		return pipeline{
			filepath.Join(".github", "workflows", file),
			withCheck(githubWorkflow, githubIndent),
		}, nil
	case hostGitLab:
		return pipeline{gitlabFile, withCheck(gitlabPipeline, gitlabIndent)}, nil
	default:
		return pipeline{}, ErrNoHost
	}
}

// CITag is the tag that publishes dir once its pipeline is written, or empty without one.
func CITag(dir string) string {
	where := placeOf(dir)
	version := existing(dir).Version

	if version == "" || !publishesFromCI(where) {
		return ""
	}

	return TagPrefix(dir) + "v" + version
}

func publishesFromCI(where place) bool {
	found, err := pipelineFor(where, hostGitHub)
	if err != nil {
		return false
	}

	return strings.Contains(readCI(where, found.file), "rtly publish") || gitlabPublishes(where)
}

func readCI(where place, file string) string {
	raw, err := os.ReadFile(filepath.Join(where.root, file)) //nolint:gosec // the project folder
	if err != nil {
		return ""
	}

	return strings.ReplaceAll(string(raw), "\r\n", "\n")
}

func gitlabPublishes(where place) bool {
	job := ""
	if where.sub != "" {
		job = "-" + where.slug
	}

	text := readCI(where, gitlabFile)

	return strings.Contains(jobOf(text, "publish"+job+":"), "rtly publish") ||
		includeOf(text, job) != ""
}

type ciMode int

const (
	ciKeep ciMode = iota
	ciReplace
)

// WriteCI writes the publish pipeline at the repository root and returns its path from dir.
func WriteCI(dir, host, release string) (string, error) {
	return placeCI(dir, host, release, ciKeep)
}

// UpdateCI is WriteCI that also replaces pins in what rtly wrote that no release of it wrote.
func UpdateCI(dir, host, release string) (string, error) {
	return placeCI(dir, host, release, ciReplace)
}

func newGitLabFile(dir, release string, where place) string {
	job := gitlabJob
	if where.sub != "" {
		job += "-" + where.slug
	}

	publish := gitlabInclude(release, where, job, "")

	return publish + "\n" + gitlabTestText(release, testPlace(dir), "")
}

func placeCI(dir, host, release string, mode ciMode) (string, error) {
	where := placeOf(dir)

	found, err := pipelineFor(where, host)
	if err != nil {
		return "", err
	}

	rel, body := found.file, found.body

	body = strings.ReplaceAll(body, "{{version}}", "v"+release)
	path := filepath.Join(where.root, rel)

	if where.sub != "" {
		rel = filepath.Join(strings.Repeat("../", strings.Count(where.sub, "/")+1), rel)
	}

	err = os.MkdirAll(filepath.Dir(path), ciDirMode)
	if err != nil {
		return "", fmt.Errorf("write %s: %w", rel, err)
	}

	err = elsewhere(where, host, path)
	if err != nil {
		return "", err
	}

	body = fit(body, where)
	long := body

	if host == hostGitLab {
		body = newGitLabFile(dir, release, where)
	}

	err = createCI(path, body)
	if errors.Is(err, os.ErrExist) {
		if host == hostGitLab {
			err = existingGitLab(path, rel, release, long, where, mode)
		} else {
			err = existingCI(path, rel, body, mode)
		}

		if err != nil {
			return "", err
		}

		return rel, nil
	}

	if err != nil {
		return "", fmt.Errorf("write %s: %w", rel, err)
	}

	return rel, nil
}

func elsewhere(where place, host, file string) error {
	_, err := os.Stat(file)
	if host != hostGitHub || err == nil {
		return nil
	}

	if other := githubPublisher(where); other != "" {
		return fmt.Errorf("%s %w", other, ErrCIPublishes)
	}

	return nil
}

func createCI(path, text string) error {
	//nolint:gosec // the project folder
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if err != nil {
		return err //nolint:wrapcheck // the caller names the file
	}

	_, err = file.WriteString(text)

	return errors.Join(err, file.Close())
}
