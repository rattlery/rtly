package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func trustSays(t *testing.T, args ...string) string {
	t.Helper()

	var said bytes.Buffer

	code := run(
		t.Context(),
		append([]string{cmdEditor}, args...),
		bytes.NewReader(nil),
		&said,
		&said,
	)
	if code != 0 {
		t.Log("exit", code)
	}

	return said.String()
}

//nolint:paralleltest // sets the environment
func TestEditorTrustPrintsNoPathInACommand(t *testing.T) {
	ownConfigHome(t, t.TempDir())
	base := t.TempDir()

	for _, name := range []string{"x$(calc)", "a & calc"} {
		outer := filepath.Join(base, name)

		err := os.MkdirAll(filepath.Join(outer, "in"), 0o700)
		if err != nil {
			t.Fatal(err)
		}

		said := trustSays(t, wordTrustFolder, outer) +
			trustSays(t, wordUntrustFolder, filepath.Join(outer, "in"))

		quoted := strings.Split(said, "`")
		if len(quoted) != 5 || quoted[1] != "rtly editor untrust" || quoted[3] != quoted[1] ||
			strings.Contains(said, "untrust "+base) {
			t.Error(said)
		}
	}
}

//nolint:paralleltest // sets the environment
func TestEditorTrustQuotesAnOddName(t *testing.T) {
	ownConfigHome(t, t.TempDir())

	mark := string(rune(0x202e))
	odd := filepath.Join(t.TempDir(), "a"+mark+"b")

	err := os.Mkdir(odd, 0o700)
	if err != nil {
		t.Fatal(err)
	}

	said := trustSays(t, wordTrustFolder, odd) + trustSays(t, wordTrustedFolders) +
		trustSays(t, wordUntrustFolder, odd) + trustSays(t, wordTrustFolder, odd+"\ngone")

	if strings.Contains(said, mark) || strings.Contains(said, "\ngone") ||
		!strings.Contains(said, "202eb") {
		t.Error(said)
	}
}

func TestEditorTrustWarnsOfTheHomeFolder(t *testing.T) {
	home := t.TempDir()
	ownConfigHome(t, home)
	t.Setenv("USERPROFILE", home)

	said := trustSays(t, wordTrustFolder, home)
	if !strings.Contains(said, "Trusted ") || !strings.Contains(said, "Warning: ") {
		t.Error(said)
	}
}
