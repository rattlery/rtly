package main

import (
	"bytes"
	"io"
	"io/fs"
	"net/http"
	"os"
	"testing"
)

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

func servedFile(t *testing.T, name string) []byte {
	t.Helper()

	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		"https://rattlery.dev/"+name, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}

	response, err := http.DefaultClient.Do(request)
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
