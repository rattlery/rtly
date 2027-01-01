package lsp

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/ide"
)

func TestRuleWordsKeepHostileTextInCode(t *testing.T) {
	t.Parallel()

	nowhere := ide.Span{Start: 0, End: 0}

	said := ruleWords("up", &ide.Clause{
		Kind: "ensures", Name: "", Text: "[x](command:y) `z`\n<b>", At: nowhere,
	})
	if !strings.HasSuffix(said, "`` [x](command:y) `z` <b> ``") {
		t.Error(said)
	}

	if ruleWords("up", &ide.Clause{Kind: "spec", Name: "", Text: "x", At: nowhere}) != "" {
		t.Error("spec is no rule")
	}
}
