package lsp

import "testing"

func TestTheWordBesideACallIsTheProofLines(t *testing.T) {
	t.Parallel()

	for said, want := range map[string]string{
		"x\n\nProof: **proved at import** (r)":                  "proved at import",
		"x\n\nProof: 1.0 as published: **proved**, but old (r)": "proved, in doubt",
		"x\n\nProof: **not known** (still being read)":          "",
		"x": "",
	} {
		if got := trustOf(said); got != want {
			t.Errorf("trustOf(%q) = %q, want %q", said, got, want)
		}
	}
}
