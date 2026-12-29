package mcp_test

import (
	"slices"
	"strings"
	"testing"
)

func TestEveryToolHasATitleAndSaysIfItDestroys(t *testing.T) {
	t.Parallel()

	session := start(t, newServer("http://127.0.0.1:1", nil))

	tools, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}

	keeps := strings.Fields("verify_dependencies prove_package create_project start_login")

	for _, tool := range tools.Tools {
		if tool.Title == "" || tool.Annotations.Title != tool.Title {
			t.Errorf("%s: title %q and %q", tool.Name, tool.Title, tool.Annotations.Title)
		}

		hint := tool.Annotations.DestructiveHint
		if !tool.Annotations.ReadOnlyHint &&
			(hint == nil || *hint == slices.Contains(keeps, tool.Name)) {
			t.Errorf("%s: destructive hint %v", tool.Name, hint)
		}
	}
}
