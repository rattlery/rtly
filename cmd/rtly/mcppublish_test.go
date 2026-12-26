package main

import (
	"strings"
	"sync"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rattlery/rtly/internal/mcp"
)

func TestPublishPackageAllStaysInDir(t *testing.T) { //nolint:paralleltest // t.Chdir
	allRepo(t, &allHub{
		sent: 0, refused: 0, unlogged: 0, down: "", released: nil,
		status: 0, lists: "",
	})

	session := assistant(
		t,
		&mcp.Server{Backend: adapter{busy: &sync.Mutex{}}, Hub: "", Version: ""},
	)

	res, err := session.CallTool(t.Context(), &sdk.CallToolParams{
		Meta: nil, Name: "publish_package",
		Arguments:      map[string]any{"dir": loneDir, "all": true},
		InputResponses: nil, RequestState: "",
	})
	if err != nil {
		t.Fatal(err)
	}

	var out strings.Builder

	for _, content := range res.Content {
		if tc, ok := content.(*sdk.TextContent); ok {
			out.WriteString(tc.Text) //nolint:revive // Builder never fails
		}
	}

	got := out.String()
	if res.IsError || !strings.Contains(got, "acme/lone") || strings.Contains(got, "acme/zbase") {
		t.Fatal(res.IsError, got)
	}
}
