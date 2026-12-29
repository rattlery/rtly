package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
)

func TestTheEditorTakesTheMirrorOfTheDocumentsProject(t *testing.T) {
	t.Setenv("RTLY_MIRROR", "")

	err := os.Unsetenv("RTLY_MIRROR")
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()

	err = os.WriteFile(filepath.Join(dir, "rtly.toml"),
		[]byte("files_mirror = \"https://mirror.invalid\"\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	client, err := projectClient("https://hub.invalid")(dir)
	if err != nil || client.MirrorURL != "https://mirror.invalid" {
		t.Fatal(client, err)
	}

	t.Setenv("RTLY_FILES", "")

	err = os.Unsetenv("RTLY_FILES")
	if err != nil {
		t.Fatal(err)
	}

	t.Chdir(dir)

	client, err = projectClient("https://hub.invalid")("")
	if err != nil {
		t.Fatal(err)
	}

	if client.MirrorURL != fetch.DefaultMirrorURL {
		t.Fatal(client.MirrorURL)
	}
}
