package lsp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const gapSource = `-- sorry, ?not {! here !}
first_gap : (n : Nat) -> n = n
first_gap n = ?base

braced_gap : (n : Nat) -> n = n
braced_gap n = {!?inside n!}

third_gap : (n : Nat) -> n = n
third_gap n = sorry

pub fourth_gap n = admit

pub admit : Nat
admit = "sorry ?text"
`

func unfinishedPage(t *testing.T, found *checker, uri string) Page {
	t.Helper()

	page, err := found.view(
		t.Context(),
		ViewAsk{ID: viewGoals, URI: uri, Position: nil, Node: "unfinished"},
	)
	if err != nil {
		t.Fatal(err)
	}

	return page
}

func labelled(page *Page) string {
	lines := make([]string, 0, len(page.Nodes))
	for index := range page.Nodes {
		node := &page.Nodes[index]
		lines = append(lines, node.Label+" "+node.Detail)
	}

	return strings.Join(lines, "; ")
}

func TestUnfinishedAnTTProofsAreListedWithoutAToolchain(t *testing.T) {
	t.Parallel()

	runs := []string{}
	made := goalsOf(t, Can{Trusted: false, Offline: true, Linux: false, Toolchain: false}, &runs)
	file := filepath.Join(filepath.Dir(made.file), "proofs.antt")

	err := os.WriteFile(file, []byte(gapSource), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	page := unfinishedPage(t, made.found, fileURI(file))
	rows := labelled(&page)
	want := "first_gap unfinished proofs.antt:3; braced_gap unfinished proofs.antt:6; " +
		"third_gap unfinished proofs.antt:9; fourth_gap unfinished proofs.antt:11"

	if rows != want || page.Title != "Unfinished proofs (4)" || page.AsOf != "" {
		t.Fatalf("%q %q %q", page.Title, rows, page.AsOf)
	}

	first := page.Nodes[0].Open
	if first == nil || first.URI != fileURI(file) || first.Range.Start.Line != 2 {
		t.Fatalf("%+v", first)
	}

	if strings.Contains(strings.ToLower(page.Title+page.Markdown+rows), "checked") ||
		len(runs) != 0 {
		t.Fatal("claimed or ran something:", page, runs)
	}
}

func TestNoUnfinishedProofSaysNothingOfAnyCheck(t *testing.T) {
	t.Parallel()

	runs := []string{}
	made := goalsOf(t, Can{Trusted: false, Offline: true, Linux: false, Toolchain: false}, &runs)

	page := unfinishedPage(t, made.found, made.uri)
	if len(page.Nodes) != 0 ||
		page.Markdown != "No unfinished proof is marked in the .antt files." {
		t.Fatalf("%+v", page)
	}
}
