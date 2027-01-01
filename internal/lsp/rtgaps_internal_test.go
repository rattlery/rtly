package lsp

import (
	"testing"

	"github.com/rattlery/rtly/internal/gaps"
)

func TestSentencesWithoutParameters(t *testing.T) {
	t.Parallel()

	for want, got := range map[string]string{
		"The code gives 1. The contract also allows 0.": gapSentence("", "1", []string{"0"}),
		"The code gives 1. No other answer that the contract accepts was found.": trialSentence(
			"", &gaps.Trial{Code: "1", Given: "", Also: nil, Allowed: true, Panics: false}),
		"The code panics.": trialSentence(
			"", &gaps.Trial{Code: "", Given: "", Also: nil, Allowed: true, Panics: true}),
		"The requires clauses do not allow a call.": trialSentence(
			"", &gaps.Trial{Code: "", Given: "", Also: nil, Allowed: false, Panics: false}),
	} {
		if got != want {
			t.Error(got, "is not", want)
		}
	}
}
