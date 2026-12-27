package main

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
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

var directoryChanges = []struct{ file, old, new string }{
	{
		"skills/rtly/SKILL.md",
		`If rtly is not found, the plugin's MCP server cannot start either. Ask the user`,
		`If rtly is not found, ask the user`,
	},
	{
		"skills/rtly/SKILL.md",
		"A long reply lists names only, so ask again with `item`.",
		"A long reply lists names only, so ask again with `item`. These four tools are all this plugin has: add, update, verify and publish by running rtly in the shell. Where you cannot run commands, give the user the command to run.",
	},
	{
		"skills/rtly/references/commands.md",
		"- `rtly mcp`: an MCP server on standard input and output with search_packages, get_package, get_readme, get_contracts, compare_versions, list_dependencies, audit_dependencies, verify_dependencies, add_dependencies, remove_dependencies, update_dependencies, sync_dependencies, write_manifest, prove_package and publish_package. `publish_package` is a dry run unless `confirm` holds the exact name@version. With `all` it covers every package of the repository, and `confirm` lists each name@version, separated by commas. To add it to Claude Code: `claude mcp add rtly -- rtly mcp`.",
		"- `rtly mcp`: a local MCP server. This plugin does not start it, so its tools are not there: run the commands in this file in the shell. Set it up only when the user asks.",
	},
}

type directoryManifest struct {
	Name              string   `json:"name"`
	DisplayName       string   `json:"displayName"`
	Version           string   `json:"version"`
	Description       string   `json:"description"`
	Author            any      `json:"author"`
	Homepage          string   `json:"homepage"`
	Repository        string   `json:"repository"`
	License           string   `json:"license"`
	Keywords          []string `json:"keywords"`
	Icon              string   `json:"icon"`
	PrivacyPolicyURL  string   `json:"privacyPolicyUrl"`
	TermsOfServiceURL string   `json:"termsOfServiceUrl"`
	DocumentationURL  string   `json:"documentationUrl"`
	SupportURL        string   `json:"supportUrl"`
	McpServers        map[string]struct {
		Type string `json:"type"`
		URL  string `json:"url"`
	} `json:"mcpServers"`
}

// The directory refuses a local server and unknown fields or files from an unverified organisation.
func TestTheDirectoryPluginFollowsTheOther(t *testing.T) {
	t.Parallel()

	const from, to = "../../claude-plugin/", "../../directory-plugin/"

	var got directoryManifest

	decoder := json.NewDecoder(strings.NewReader(readText(t, to+".claude-plugin/plugin.json")))
	decoder.DisallowUnknownFields()

	err := decoder.Decode(&got)
	if err != nil {
		t.Fatal(err)
	}

	want := readManifest(t, from+".claude-plugin/plugin.json")
	if got.Name != want.Name || got.Version != want.Version || got.Description != want.Description {
		t.Error("directory-plugin differs in name, version or description")
	}

	for name, server := range got.McpServers {
		if server.Type != "http" || server.URL != "https://api.rattlery.dev/mcp" {
			t.Error(name, "is not the hosted server")
		}
	}

	files := []string{}

	err = fs.WalkDir(os.DirFS(to), ".", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			files = append(files, name)
		}

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	copied := []string{".claude-plugin/icon.png"}
	wanted := []string{".claude-plugin/plugin.json", "README.md"}

	err = fs.WalkDir(
		os.DirFS(from),
		"skills/rtly",
		func(name string, entry fs.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				copied = append(copied, name)
			}

			return err
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range copied {
		text := readText(t, from+name)

		for _, change := range directoryChanges {
			if change.file == name {
				if !strings.Contains(text, change.old) {
					t.Error(name, "no longer holds", change.old)
				}

				text = strings.Replace(text, change.old, change.new, 1)
			}
		}

		if readText(t, to+name) != text {
			t.Error("directory-plugin/"+name, "differs from claude-plugin")
		}
	}

	wanted = append(wanted, copied...)
	slices.Sort(wanted)
	slices.Sort(files)

	if !slices.Equal(files, wanted) {
		t.Error("directory-plugin holds", files)
	}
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
