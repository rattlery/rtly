package agent

import (
	"net/http"
	"strings"
	"testing"
)

type seen struct{ line *string }

func (s seen) RoundTrip(req *http.Request) (*http.Response, error) {
	*s.line = req.UserAgent()

	return &http.Response{
		Status:           "",
		StatusCode:       http.StatusOK,
		Proto:            "",
		ProtoMajor:       0,
		ProtoMinor:       0,
		Header:           nil,
		Body:             http.NoBody,
		ContentLength:    0,
		TransferEncoding: nil,
		Close:            false,
		Uncompressed:     false,
		Trailer:          nil,
		Request:          nil,
		TLS:              nil,
	}, nil
}

func sentTo(t *testing.T, url string) string {
	t.Helper()

	var line string

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}

	resp, err := Client(seen{line: &line}).Do(req)
	if err != nil {
		t.Fatal(err)
	}

	err = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}

	return line
}

const (
	ours    = "https://api.rattlery.dev/x"
	version = "rtly/0.15.0"
)

func startStats(t *testing.T, off string) {
	t.Helper()
	t.Setenv(NoStatsEnv, off)
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv(editorEnv, "")

	was := current.Load()

	t.Cleanup(func() { current.Store(was) })
	current.Store(newIdentity("rtly", "0.15.0", "lsp", func() string { return "debian 13" }))
}

func TestEditorIsNamedFromAFixedList(t *testing.T) { //nolint:paralleltest // t.Setenv
	startStats(t, "")

	for want, all := range map[string][]string{
		"vscode":    {"Visual Studio Code", "Visual Studio Code - Insiders", "vscode"},
		"cursor":    {"Cursor"},
		"windsurf":  {"Windsurf"},
		"vscodium":  {"VSCodium"},
		"zed":       {"Zed"},
		jetbrains:   {"IntelliJ IDEA 2025.1", "PyCharm", "Android Studio"},
		"neovim":    {"Neovim", "coc.nvim"},
		"vim":       {"vim-lsp"},
		"helix":     {"helix"},
		"emacs":     {"Eglot", "emacs"},
		"sublime":   {"Sublime Text LSP"},
		otherEditor: {"Acme of /home/ann", "zedekiah; ext=9"},
	} {
		for _, said := range all {
			SetEditor(said, "1.107.0", "0.2.0", true)

			got := sentTo(t, ours)
			if !strings.HasSuffix(got, "; cmd=lsp; editor="+want+" 1.107.0; ext=0.2.0)") {
				t.Error(said, got)
			}
		}
	}
}

func TestEditorSaysNothingFree(t *testing.T) {
	startStats(t, "")

	without := sentTo(t, ours)

	for _, said := range []string{"", "  ", "123", "éé"} {
		SetEditor(said, "1.0", "1.0", true)

		if got := sentTo(t, ours); got != without {
			t.Error(said, got)
		}
	}

	SetEditor("zed", "1.0-ann", "v2", true)

	if got := sentTo(t, ours); !strings.HasSuffix(got, "; editor=zed)") {
		t.Error(got)
	}

	t.Setenv(editorEnv, "ann's editor;1;1")

	if got := sentTo(t, ours); got != without {
		t.Error(got)
	}
}

func TestEditorStaysHome(t *testing.T) { //nolint:paralleltest // t.Setenv
	startStats(t, "")
	SetEditor("zed", "1.0", "", false)

	for _, url := range []string{"https://github.com/x", "http://localhost/x"} {
		if got := sentTo(t, url); got != version {
			t.Error(url, got)
		}
	}

	SetEditor("GoLand", "2025.1", "0.2.0", false)

	if got := sentTo(t, ours); got != version {
		t.Error("JetBrains without a yes", got)
	}
}

func TestEditorWithStatsOff(t *testing.T) { //nolint:paralleltest // t.Setenv
	startStats(t, "1")
	SetEditor("zed", "1.0", "0.2.0", true)

	if got := sentTo(t, ours); got != version {
		t.Error(got)
	}
}
