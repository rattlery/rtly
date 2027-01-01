package lsp

import (
	"strings"
	"testing"
)

func TestTheWhyAndOutdatedPagesSayWhatRtlyFound(t *testing.T) {
	t.Parallel()

	const (
		wanted = "x/y"
		puller = "c/d"
		have   = "3.1.0"
	)

	why := whyPage(&whyReply{
		Error: nil, Package: wanted, Direct: true,
		Paths: [][]string{{wanted}, {puller, wanted}}, Unread: nil,
	})
	if len(why.Nodes) != 2 || why.Nodes[0].Detail != "a direct dependency" ||
		why.Nodes[1].Label != puller+" -> "+wanted {
		t.Error(why.Nodes)
	}

	reordering := string(rune(0x202e))
	behind := outdatedPackage{
		Name: wanted, Current: have, Wanted: "3.2.0", Latest: "4.0.0",
		Kind: "direct", Note: "", State: "",
	}
	yanked := outdatedPackage{
		Name: puller + reordering, Current: have, Wanted: have, Latest: have,
		Kind: "transitive", Note: "", State: "yanked\nnow",
	}

	old := outdatedPage([]outdatedPackage{behind, yanked}, nil)
	if old.Nodes[0].Detail != have+", wanted 3.2.0, latest 4.0.0, direct" ||
		old.Nodes[1].Label != puller || old.Nodes[1].Detail != have+", transitive, yanked now" {
		t.Error(old.Nodes)
	}

	if none := outdatedPage(nil, nil); len(none.Nodes) != 0 ||
		!strings.HasPrefix(none.Markdown, "Up to date") {
		t.Error(none)
	}
}

func TestThePagesSayWhatCouldNotBeRead(t *testing.T) {
	t.Parallel()

	const (
		wanted = "x/y"
		puller = "c/d"
	)

	behind := outdatedPackage{
		Name: wanted, Current: "3.1.0", Wanted: "3.2.0", Latest: "4.0.0",
		Kind: "direct", Note: "", State: "",
	}

	unread := outdatedPage(nil, []string{wanted})
	if strings.Contains(unread.Markdown, "Up to date") ||
		!strings.Contains(unread.Markdown, wanted) {
		t.Error(unread.Markdown)
	}

	some := outdatedPage([]outdatedPackage{behind}, []string{puller})
	if len(some.Nodes) != 1 || !strings.Contains(some.Markdown, puller) {
		t.Error(some)
	}

	partly := whyPage(&whyReply{
		Error: nil, Package: wanted, Direct: false, Paths: nil, Unread: []string{puller},
	})
	if !strings.Contains(partly.Markdown, "may be missing") ||
		!strings.Contains(partly.Markdown, puller) {
		t.Error(partly.Markdown)
	}
}
