package main

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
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
