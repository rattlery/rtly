package main

import (
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
)

func TestAnMCPRunIsMarkedAsRelayed(t *testing.T) {
	t.Parallel()

	if !fetch.IsRelayed(mcpContext(t.Context())) {
		t.Error("the MCP run counts as read by a person")
	}
}
