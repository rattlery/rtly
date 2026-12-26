package main

import (
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rattlery/rtly/internal/mcp"
)

func TestHelpNamesEveryAssistantTool(t *testing.T) {
	t.Parallel()

	serverSide, clientSide := sdk.NewInMemoryTransports()
	server := &mcp.Server{Backend: nil, Hub: "", Version: ""}

	_, err := server.New().Connect(t.Context(), serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}

	info := &sdk.Implementation{
		Name: "test", Version: "1", Title: "", Description: "", WebsiteURL: "", Icons: nil,
	}

	session, err := sdk.NewClient(info, nil).Connect(t.Context(), clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}

	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}

	entry, _ := docFor(cmdMCP)
	for place, text := range map[string]string{
		"rtly help mcp": entry.notes,
		"docs/usage.md": lineWith(t, "../../docs/usage.md"),
		"commands.md":   lineWith(t, "../../claude-plugin/skills/rtly/references/commands.md"),
	} {
		words := strings.FieldsFunc(
			text,
			func(r rune) bool { return (r < 'a' || r > 'z') && r != '_' },
		)

		for _, tool := range listed.Tools {
			if !slices.Contains(words, tool.Name) {
				t.Error(place, "does not name", tool.Name)
			}
		}
	}
}

func lineWith(t *testing.T, path string) string {
	t.Helper()

	for line := range strings.Lines(readText(t, path)) {
		if strings.Contains(line, "search_packages") && strings.Contains(line, "publish_package") {
			return line
		}
	}

	t.Fatal(path, "has no line on the tools")

	return ""
}
