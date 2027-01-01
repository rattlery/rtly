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

func TestARuleKeepsWhatFollowsAComment(t *testing.T) {
	t.Parallel()

	rule := &ide.Clause{
		Kind: "ensures", Name: "", At: ide.Span{Start: 0, End: 0},
		Text: "result > x // and never\n && result < 10",
	}

	if said := ruleWords("up", rule); !strings.HasSuffix(said, "` result > x && result < 10 `") {
		t.Error(said)
	}

	item := &ide.Item{ //nolint:exhaustruct_v5 // only the signature is read
		Signature: "fn up(x: u8, // the start\n y: u8) -> u8",
	}
	got := signatureOf(item)

	if strings.Contains(got.Label, "start") || !strings.Contains(got.Label, "y: u8") ||
		len(got.Parameters) != 2 {
		t.Error(got.Label, got.Parameters)
	}
}

func TestATerminationRuleSpeaksOfEnding(t *testing.T) {
	t.Parallel()

	said := ruleWords("up", &ide.Clause{
		Kind: "total_if", Name: "", Text: "n ≡ 0", At: ide.Span{Start: 0, End: 0},
	})
	if !strings.Contains(said, "it ends whenever") || strings.Contains(said, "returns") {
		t.Error(said)
	}
}
