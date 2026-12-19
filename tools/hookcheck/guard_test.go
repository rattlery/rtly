package main

import (
	"slices"
	"strings"
	"testing"
)

const term = "secretword"

func TestScannerKinds(t *testing.T) {
	t.Parallel()

	drive := "X" + ":/code/thing"
	backslash := "C" + ":\\Users"
	share := "\\\\" + "server\\share"
	scan := newScanner([]string{term})

	tests := []struct {
		name string
		text string
		want []string
	}{
		{"clean", "hello world", nil},
		{"url is not a drive", "see https://example.com/a", nil},
		{"drive slash", "path " + drive, []string{kindPath}},
		{"drive backslash", backslash, []string{kindPath}},
		{"share", "open " + share, []string{kindPath}},
		{"term", "a SecretWord here", []string{kindTerm}},
		{"both", drive + " secretword", []string{kindPath, kindTerm}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			if got := scan.kinds(test.text); !slices.Equal(got, test.want) {
				t.Errorf("kinds(%q) = %v, want %v", test.text, got, test.want)
			}
		})
	}
}

func TestParseTerms(t *testing.T) {
	t.Parallel()

	got := parseTerms("# note\n\n Alpha \nBeta\r\n")
	if want := []string{"alpha", "beta"}; !slices.Equal(got, want) {
		t.Errorf("parseTerms = %v, want %v", got, want)
	}
}

func TestScanDiff(t *testing.T) {
	t.Parallel()

	bad := "X" + ":/code"
	scan := newScanner([]string{term})

	tests := []struct {
		name string
		diff string
		want []finding
	}{
		{"clean", "diff --git a/f b/f\n@@ -0,0 +1 @@\n+fine\n", nil},
		{
			"added line",
			"diff --git a/f.go b/f.go\n@@ -1,0 +2,2 @@\n+ok\n+path " + bad + "\n",
			[]finding{{"f.go:3", kindPath}},
		},
		{"removed line ignored", "diff --git a/f b/f\n@@ -1 +0,0 @@\n-" + bad + "\n", nil},
		{
			"file name",
			"diff --git a/secretword.txt b/secretword.txt\nnew file mode 100644\n",
			[]finding{{"secretword.txt (file name)", kindTerm}},
		},
		{
			"commit marker",
			"\x01abcdef0123456\ndiff --git a/f b/f\n@@ -0,0 +1 @@\n+secretword\n",
			[]finding{{"abcdef0 f:1", kindTerm}},
		},
		{
			"plus lookalike header inside hunk",
			"diff --git a/f b/f\n@@ -0,0 +1,2 @@\n+a\n+++ b/" + bad + "\n",
			[]finding{{"f:2", kindPath}},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			got, err := scanDiff(strings.NewReader(test.diff), scan)
			if err != nil {
				t.Fatalf("scanDiff: %v", err)
			}

			if !slices.Equal(got, test.want) {
				t.Errorf("scanDiff = %v, want %v", got, test.want)
			}
		})
	}
}

func TestScanMessages(t *testing.T) {
	t.Parallel()

	scan := newScanner([]string{term})
	out := []byte("abcdef0123\x1fFine\n\x1e\nfedcba9876\x1fhas secretword\n\x1e")

	got := scanMessages(out, scan)
	if want := []finding{{"fedcba9 commit message", kindTerm}}; !slices.Equal(got, want) {
		t.Errorf("scanMessages = %v, want %v", got, want)
	}
}
