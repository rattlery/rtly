package initman

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

var publishInput = regexp.MustCompile(`\bpublish:\s*["']?true\b`)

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

func publishesFolder(text, sub string) bool {
	folder, command, action, input := "", false, false, false

	for line := range strings.Lines(text) {
		line = strings.TrimPrefix(strings.TrimSpace(line), "- ")
		if strings.HasPrefix(line, "#") {
			continue
		}

		command = command || runsPublish(line)
		action = action || strings.HasPrefix(line, "uses: rattlery/action@")
		input = input || publishInput.MatchString(line)
		folder = folderOf(line, folder)
	}

	return (command || action && input) && folder == sub
}

func runsPublish(line string) bool {
	return strings.Contains(line, "rtly publish") && !strings.Contains(line, "--dry-run")
}

func folderOf(line, before string) string {
	key, value, _ := strings.Cut(line, ":")
	if key != "path" && key != "working-directory" {
		return before
	}

	value, _, _ = strings.Cut(value, " #")

	folder := path.Clean(strings.Trim(strings.TrimSpace(value), `"'`))
	if folder == "." {
		return ""
	}

	return folder
}
