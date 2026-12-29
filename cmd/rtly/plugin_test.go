package main

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
)

type pluginManifest struct {
	Name        string           `json:"name"`
	Version     string           `json:"version"`
	Description string           `json:"description"`
	Icon        string           `json:"icon"`
	Logo        string           `json:"logo"`
	Plugins     []pluginManifest `json:"plugins"`
}

//nolint:cyclop // one story told in steps
func TestThePluginManifestsAgree(t *testing.T) {
	t.Parallel()

	const folder = "../../claude-plugin/"

	want := readManifest(t, folder+".claude-plugin/plugin.json")

	if os.Getenv("GITHUB_REF_TYPE") == "tag" && "v"+want.Version != os.Getenv("GITHUB_REF_NAME") {
		t.Errorf("plugin version %s is not the tag %s", want.Version, os.Getenv("GITHUB_REF_NAME"))
	}

	// The Agent Plugins schema of plugin.json has no icon field and allows no extra ones.
	for file, icon := range map[string]string{"plugin.json": "", ".cursor-plugin/plugin.json": want.Icon} {
		got := readManifest(t, folder+file)

		if got.Name != want.Name || got.Version != want.Version ||
			got.Description != want.Description {
			t.Error(file, "differs in name, version or description")
		}

		if path.Clean(got.Logo) != path.Clean(icon) {
			t.Error(file, "has the icon", got.Logo)
		}
	}

	for _, file := range []string{"../../.claude-plugin/marketplace.json", "../../.cursor-plugin/marketplace.json"} {
		entries := readManifest(t, file).Plugins
		if len(entries) != 1 || entries[0].Name != want.Name ||
			entries[0].Description != want.Description {
			t.Error(file, "differs in name or description")
		}
	}

	_, err := os.Stat(folder + strings.TrimPrefix(want.Icon, "./"))
	if err != nil {
		t.Error(err)
	}
}

func readManifest(t *testing.T, file string) pluginManifest {
	t.Helper()

	var out pluginManifest

	err := json.Unmarshal([]byte(readText(t, file)), &out)
	if err != nil {
		t.Fatal(file, err)
	}

	return out
}

type skillChange struct {
	file, old, new string
	wholeLine      bool
}

const (
	skillFile    = "skills/rtly/SKILL.md"
	commandsFile = "skills/rtly/references/commands.md"
)

func directoryChanges() []skillChange {
	return []skillChange{
		{
			file:      skillFile,
			old:       "If rtly is not found, the plugin's MCP server cannot start either. Ask the user",
			new:       "If rtly is not found, ask the user",
			wholeLine: false,
		},
		{
			file: skillFile,
			old:  "A long reply lists names only, so ask again with `item`.",
			new: "A long reply lists names only, so ask again with `item`. These four tools are all " +
				"this plugin has: add, update, verify and publish by running rtly in the shell. " +
				"Where you cannot run commands, give the user the command to run.",
			wholeLine: false,
		},
		{
			file: skillFile,
			old:  "## Before anything\n",
			new: "## Before you change a project or publish\n\n" +
				"Finding and reading packages needs no rtly: use the four MCP tools below. " +
				"For anything else:\n",
			wholeLine: false,
		},
		{
			file:      skillFile,
			old:       "https://rattlery.dev/install>",
			new:       "https://rattlery.dev/install.md>",
			wholeLine: false,
		},
		{
			file:      commandsFile,
			old:       "- `rtly mcp`:",
			new:       "",
			wholeLine: true,
		},
	}
}

func directoryTrims() []skillChange {
	return []skillChange{
		{
			file:      skillFile,
			old:       " `rtly self update` updates rtly, only after the user said yes.",
			new:       "",
			wholeLine: false,
		},
		{
			file:      commandsFile,
			old:       "- `rtly self update",
			new:       "",
			wholeLine: true,
		},
		{
			file:      commandsFile,
			old:       "- `rtly self install`",
			new:       "",
			wholeLine: true,
		},
		{
			file:      "skills/rtly/references/publishing.md",
			old:       " Full example: <https://rattlery.dev/publish-actions.md>",
			new:       "",
			wholeLine: false,
		},
		{
			file:      "skills/rtly/references/trust.md",
			old:       "\nPages: ",
			new:       "",
			wholeLine: true,
		},
	}
}

type directoryServer struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}

type directoryManifest struct {
	McpServers        map[string]directoryServer `json:"mcpServers"`
	Author            any                        `json:"author"`
	Name              string                     `json:"name"`
	DisplayName       string                     `json:"displayName"`
	Version           string                     `json:"version"`
	Description       string                     `json:"description"`
	Homepage          string                     `json:"homepage"`
	Repository        string                     `json:"repository"`
	License           string                     `json:"license"`
	Icon              string                     `json:"icon"`
	PrivacyPolicyURL  string                     `json:"privacyPolicyUrl"`
	TermsOfServiceURL string                     `json:"termsOfServiceUrl"`
	DocumentationURL  string                     `json:"documentationUrl"`
	SupportURL        string                     `json:"supportUrl"`
	Keywords          []string                   `json:"keywords"`
}

const (
	ownPlugin       = "../../claude-plugin/"
	directoryPlugin = "../../directory-plugin/"
	// The other edition needs rtly for everything, so it cannot share this.
	directoryDescription = "Handle your Rattle dependencies from your coding agent: find a package " +
		"and read what its contracts promise with nothing installed. " +
		"Adding, updating, verifying and publishing need the rtly program (https://rattlery.dev/install.md)."
)

// The directory refuses a local server and unknown fields or files from an unverified organisation.
func TestTheDirectoryPluginFollowsTheOther(t *testing.T) {
	t.Parallel()

	checkDirectoryManifest(t)

	copied := append(filesUnder(t, ownPlugin, "skills/rtly"), ".claude-plugin/icon.png")
	for _, name := range copied {
		if readText(t, directoryPlugin+name) != directoryText(t, name) {
			t.Error("directory-plugin/"+name, "differs from claude-plugin")
		}
	}

	readme, err := fs.Glob(os.DirFS(directoryPlugin), "README.*")
	if err != nil || len(readme) != 1 {
		t.Fatal("directory-plugin needs one README", err)
	}

	wanted := slices.Concat(copied, readme, []string{".claude-plugin/plugin.json"})
	files := filesUnder(t, directoryPlugin, ".")

	slices.Sort(wanted)
	slices.Sort(files)

	if !slices.Equal(files, wanted) {
		t.Error("directory-plugin holds", files)
	}
}

// The directory refuses any step that adds a local server, also behind a linked page.
func TestTheDirectoryPluginAddsNoServer(t *testing.T) {
	t.Parallel()

	refused := regexp.MustCompile(
		`(?i)\bmcp\s+(install|add)\b|\brtly\s+mcp\b|rattlery\.dev/(agents|commands|install([^.]|\.[^m]|$))`,
	)

	for _, name := range filesUnder(t, directoryPlugin, ".") {
		found := refused.FindString(readText(t, directoryPlugin+name))
		if found != "" {
			t.Error("directory-plugin/"+name, "holds", found)
		}
	}
}

func checkDirectoryManifest(t *testing.T) {
	t.Helper()

	var got directoryManifest

	decoder := json.NewDecoder(
		strings.NewReader(readText(t, directoryPlugin+".claude-plugin/plugin.json")),
	)
	decoder.DisallowUnknownFields()

	err := decoder.Decode(&got)
	if err != nil {
		t.Fatal(err)
	}

	want := readManifest(t, ownPlugin+".claude-plugin/plugin.json")
	if got.Name != want.Name || got.Version != want.Version ||
		got.Description != directoryDescription {
		t.Error("directory-plugin differs in name, version or description")
	}

	for name, server := range got.McpServers {
		if server.Type != "http" || server.URL != "https://api.rattlery.dev/mcp" {
			t.Error(name, "is not the hosted server")
		}
	}
}

func filesUnder(t *testing.T, folder, dir string) []string {
	t.Helper()

	var files []string

	err := fs.WalkDir(os.DirFS(folder), dir, func(name string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			files = append(files, name)
		}

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	return files
}

func directoryText(t *testing.T, name string) string {
	t.Helper()

	text := readText(t, ownPlugin+name)

	for _, change := range slices.Concat(directoryChanges(), directoryTrims()) {
		if change.file != name {
			continue
		}

		start := strings.Index(text, change.old)
		if start < 0 {
			t.Error(name, "no longer holds", change.old)

			continue
		}

		rest := text[start+len(change.old):]
		if change.wholeLine {
			_, after, _ := strings.Cut(rest, "\n")
			rest = after
		}

		text = text[:start] + change.new + rest
	}

	return text
}

func TestThePluginSkillMatchesTheSite(t *testing.T) {
	t.Parallel()

	if os.Getenv("RTLY_CHECK_SITE") == "" {
		return
	}

	for served, copied := range map[string]string{
		"skill.md":            "SKILL.md",
		"skill-commands.md":   "references/commands.md",
		"skill-publishing.md": "references/publishing.md",
		"skill-trust.md":      "references/trust.md",
	} {
		want := servedFile(t, served)

		got, err := fs.ReadFile(os.DirFS("../../claude-plugin/skills/rtly"), copied)
		if err != nil {
			t.Fatal(err)
		}

		if !bytes.Equal(bytes.TrimSpace(got), bytes.TrimSpace(want)) {
			t.Errorf("claude-plugin/skills/rtly/%s differs from rattlery.dev/%s", copied, served)
		}
	}
}

func TestTheGitLabJobMatchesTheSite(t *testing.T) {
	t.Parallel()

	if os.Getenv("RTLY_CHECK_SITE") == "" {
		return
	}

	release := strings.TrimPrefix(os.Getenv("GITHUB_REF_NAME"), "v")
	served := "ci/gitlab/publish-v" + release + ".yml"

	if string(servedFile(t, served)) != initman.GitLabTemplate(release) {
		t.Errorf("rattlery.dev/%s differs from the job rtly pins", served)
	}
}

func servedFile(t *testing.T, name string) []byte {
	t.Helper()

	request, err := http.NewRequestWithContext( //nolint:gosec // our site
		t.Context(),
		http.MethodGet,
		"https://rattlery.dev/"+name,
		http.NoBody,
	)
	if err != nil {
		t.Fatal(err)
	}

	response, err := http.DefaultClient.Do(request) //nolint:gosec // our site
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		closed := response.Body.Close()
		if closed != nil {
			t.Error(closed)
		}
	})

	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatal(name, response.Status, err)
	}

	return body
}
