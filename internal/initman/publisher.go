package initman

import (
	"cmp"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Publisher is the CI file that already publishes dir, named from the repository root, or empty.
func Publisher(dir, host string) string {
	where := placeOf(dir)

	switch host {
	case hostGitLab:
		if gitlabPublishes(where) {
			return gitlabFile
		}
	case hostGitHub:
		return githubPublisher(where)
	default:
	}

	return ""
}

func githubPublisher(where place) string {
	workflows := filepath.Join(".github", "workflows")

	entries, err := os.ReadDir(filepath.Join(where.root, workflows))
	if err != nil {
		return ""
	}

	for _, entry := range entries {
		ext := filepath.Ext(entry.Name())
		if ext != ".yml" && ext != ".yaml" {
			continue
		}

		rel := filepath.Join(workflows, entry.Name())

		raw, err := os.ReadFile(filepath.Join(where.root, rel)) //nolint:gosec // the project folder
		if err == nil && publishesFolder(string(raw), where.sub) {
			return rel
		}
	}

	return ""
}

type runDefaults map[string]map[string]string

type workflow struct {
	Jobs     map[string]workflowJob `yaml:"jobs"`
	Defaults runDefaults            `yaml:"defaults"`
}

type workflowJob struct {
	Defaults runDefaults      `yaml:"defaults"`
	Steps    []map[string]any `yaml:"steps"`
}

const folderKey = "working-directory"

func publishesFolder(text, sub string) bool {
	var flow workflow

	err := yaml.Unmarshal([]byte(text), &flow)
	if err != nil {
		return false
	}

	for _, job := range flow.Jobs {
		fallback := cmp.Or(job.Defaults["run"][folderKey], flow.Defaults["run"][folderKey])

		for _, one := range job.Steps {
			folder, found := publishes(one, fallback)
			if found && path.Clean(folder) == path.Clean(sub) {
				return true
			}
		}
	}

	return false
}

func publishes(step map[string]any, fallback string) (string, bool) {
	uses, run, own := text(step, "uses"), text(step, "run"), text(step, folderKey)
	if strings.HasPrefix(uses, "rattlery/action@") {
		with, ok := step["with"].(map[string]any)

		return text(with, "path"), ok && fmt.Sprint(with["publish"]) == "true"
	}

	for line := range strings.Lines(run) {
		if strings.Contains(line, "rtly publish") && !strings.Contains(line, "--dry-run") {
			return cmp.Or(own, fallback), true
		}
	}

	return "", false
}

func text(values map[string]any, key string) string {
	value, ok := values[key].(string)
	if !ok {
		return ""
	}

	return value
}
