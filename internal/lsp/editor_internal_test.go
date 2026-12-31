package lsp

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/agent"
)

type named struct{ line *string }

func (n named) RoundTrip(req *http.Request) (*http.Response, error) {
	*n.line = req.UserAgent()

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

func TestEditorOfInitialize(t *testing.T) {
	t.Setenv("RTLY_EDITOR", "")
	t.Setenv(agent.NoStatsEnv, "")
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv(agent.OfflineEnv, "")

	nameEditor(
		json.RawMessage(`{"name":"Visual Studio Code","version":"1.107.0"}`),
		json.RawMessage(`{"extension":"0.2.0","stats":"no","offline":false}`),
	)

	var line string

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"https://rattlery.dev/x",
		http.NoBody,
	)
	if err != nil {
		t.Fatal(err)
	}

	resp, err := agent.Client(named{line: &line}).Do(req)
	if err != nil {
		t.Fatal(err)
	}

	err = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}

	if !strings.HasSuffix(line, "; editor=vscode 1.107.0; ext=0.2.0)") {
		t.Error(line)
	}
}
