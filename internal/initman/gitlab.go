package initman

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
)

const (
	gitlabBase = "https://rattlery.dev/ci/gitlab/publish-"
	gitlabJob  = "publish"
)

const gitlabInputs = `spec:
  inputs:
    job:
      default: publish
      description: The name of the job.
    stage:
      default: test
      description: The stage the job runs in.
    image:
      default: buildpack-deps:noble
      description: The image the job runs on. It needs curl, tar and sha256sum.
    folder:
      default: .
      description: The folder that holds rattlery.json.
    prefix:
      default: ""
      description: What a tag starts with before the version, such as my-lib-.
    tags:
      type: array
      default: []
      description: The tags that pick a runner.
---
`

// GitLabTemplate is the job template the hub serves for a release. A project pins its hash,
// so the hub's copy must be these exact bytes.
func GitLabTemplate(release string) string {
	body := gitlabInputs + strings.NewReplacer(
		"publish{{job}}:", `"$[[ inputs.job ]]":`,
		"  image: buildpack-deps:noble\n",
		"  stage: $[[ inputs.stage ]]\n  image: $[[ inputs.image ]]\n  tags: $[[ inputs.tags ]]\n",
		"{{tag}}", "$[[ inputs.prefix ]]",
		"{{cd}}", "\n    - cd \"$[[ inputs.folder ]]\"",
		"{{version}}", "v"+release,
	).Replace(withCheck(gitlabPipeline, gitlabIndent))
	if !newer(release, lastOldCheck) {
		return withOldCheck(body)
	}

	if !newer(release, lastShortTag) {
		return withShortTag(body)
	}

	return body
}

//nolint:gocritic,revive // nonamedreturns forbids the names it asks for
func pinOf(base, release, template string) (string, string) {
	sum := sha256.Sum256([]byte(template))

	return "remote: " + base + "v" + release + ".yml",
		"integrity: sha256-" + base64.StdEncoding.EncodeToString(sum[:])
}

func gitlabInclude(release string, where place, job, stage string) string {
	remote, integrity := pinOf(gitlabBase, release, GitLabTemplate(release))
	inputs := ""

	if job != gitlabJob {
		inputs += "\n      job: " + job
	}

	if stage != "" {
		inputs += "\n      stage: " + stage
	}

	if where.sub != "" {
		inputs += "\n      folder: " + strconv.Quote(where.sub)
	}

	if where.prefix() != "" {
		inputs += "\n      prefix: " + where.prefix()
	}

	if inputs != "" {
		inputs = "\n    inputs:" + inputs
	}

	return "include:\n  - " + remote + "\n    " + integrity + inputs + "\n"
}

// stagesOf reads the top-level stages list, written as a block or on one line.
func stagesOf(text string) []string {
	var stages []string

	inside := false

	for line := range strings.Lines(text) {
		line, _, _ = strings.Cut(strings.TrimRight(line, "\n"), " #")
		item := strings.TrimSpace(line)

		if rest, found := strings.CutPrefix(line, "stages:"); found {
			flow := strings.Trim(strings.TrimSpace(rest), "[]")
			if flow != "" {
				return strings.Split(flow, ",")
			}

			inside = true

			continue
		}

		name, listed := strings.CutPrefix(item, "- ")

		switch {
		case !inside || item == "" || strings.HasPrefix(item, "#"):
		case listed:
			stages = append(stages, name)
		default:
			return stages
		}
	}

	return stages
}

// lastStage is the last stage a pipeline file lists, or empty when it lists none.
func lastStage(text string) string {
	for _, stage := range slices.Backward(stagesOf(text)) {
		if stage = strings.TrimSpace(stage); stage != ".post" && stage != "" {
			return stage
		}
	}

	return ""
}

func depth(line string) int {
	return len(line) - len(strings.TrimLeft(line, " "))
}

// includeOf cuts out the list item that includes our template for the package with this job suffix.
func includeOf(text, suffix string) string {
	lines := slices.Collect(strings.Lines(text))

	for index, line := range lines {
		if !strings.HasPrefix(strings.TrimSpace(line), "- remote: "+gitlabBase) {
			continue
		}

		end, job := index+1, gitlabJob

		for ; end < len(lines) && depth(lines[end]) > depth(line); end++ {
			if name, found := strings.CutPrefix(strings.TrimSpace(lines[end]), "job: "); found {
				job = name
			}
		}

		if job == gitlabJob+suffix || job == "rattlery-"+gitlabJob+suffix {
			return strings.Join(lines[index:end], "")
		}
	}

	return ""
}

// repin moves an include to another release and keeps the inputs the user set.
func repin(item, release string) string {
	remote, integrity := pinOf(gitlabBase, release, GitLabTemplate(release))
	lines := slices.Collect(strings.Lines(item))
	lead, _, _ := strings.Cut(lines[0], "- ")

	next := []string{lead + "- " + remote + "\n", lead + "  " + integrity + "\n"}

	for _, line := range lines[1:] {
		if !strings.HasPrefix(strings.TrimSpace(line), "integrity:") {
			next = append(next, line)
		}
	}

	return strings.Join(next, "")
}

// longJob is the job of this name that an older rtly may have written, whole file included.
//
//nolint:gocritic,revive // nonamedreturns forbids the names it asks for
func longJob(text, long string, where place, name string) (string, string) {
	job := jobOf(text, name+":")
	if where.sub == "" && wroteIt(text, long) {
		return text, job
	}

	return job, job
}

// changeFor is the part of an existing pipeline file to replace and what replaces it,
// or the reason to leave the file to its owner.
//
//nolint:gocritic,revive // nonamedreturns forbids the names it asks for
func changeFor(text, rel, release, long string, where place) (string, string, error) {
	suffix := ""
	if where.sub != "" {
		suffix = "-" + where.slug
	}

	if old := includeOf(text, suffix); old != "" {
		next := repin(old, release)
		if strings.TrimRight(next, "\n") == strings.TrimRight(old, "\n") {
			return "", "", fmt.Errorf("%s %w", rel, ErrCIHasJob)
		}

		return old, next, nil
	}

	name := gitlabJob + suffix
	old, job := longJob(text, long, where, name)

	ours := old != "" && wroteIt(old, long)
	if !ours && job != "" {
		name = "rattlery-" + name
	}

	next := gitlabInclude(release, where, name, lastStage(text))

	switch {
	case !ours:
		return "", "", fmt.Errorf("%s %w:\n\n%s", rel, ErrCIAddJob, next)
	case strings.Contains("\n"+strings.Replace(text, old, "", 1), "\ninclude:"):
		return "", "", fmt.Errorf("%s %w:\n\n%s", rel, ErrCIReplaceJob, next)
	default:
		return old, next, nil
	}
}

// existingGitLab moves our include or our older long job to this release, or says what to add.
func existingGitLab(path, rel, release, long string, where place, mode ciMode) error {
	raw, err := os.ReadFile(path) //nolint:gosec // the project folder
	if err != nil {
		return fmt.Errorf("read %s: %w", rel, err)
	}

	old, next, err := changeFor(
		strings.ReplaceAll(string(raw), "\r\n", "\n"),
		rel,
		release,
		long,
		where,
	)
	if err != nil {
		return err
	}

	err = mayReplace(rel, old, long, mode)
	if err != nil {
		return err
	}

	return replaceOwn(path, rel, string(raw), old, next)
}
