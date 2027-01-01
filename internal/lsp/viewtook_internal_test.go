package lsp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestHowLongIsSaidShortly(t *testing.T) {
	t.Parallel()

	for took, want := range map[time.Duration]string{
		1200 * time.Millisecond:  "1.2 s",
		12400 * time.Millisecond: "12 s",
		59700 * time.Millisecond: "1 min 0 s",
		185 * time.Second:        "3 min 5 s",
	} {
		if got := lasted(took); got != want {
			t.Errorf("%v: %q, want %q", took, got, want)
		}
	}
}

func TestTheStatusSaysHowLongTheLastCheckTook(t *testing.T) {
	t.Parallel()

	runs := []string{}
	made := goalsOf(t, Can{Trusted: true, Offline: false, Linux: true, Toolchain: true}, &runs)
	report := made.found.run

	made.found.run = func(ctx context.Context, dir string, args ...string) (json.RawMessage, error) {
		time.Sleep(120 * time.Millisecond)

		return report(ctx, dir, args...)
	}

	marks := ViewAsk{ID: viewGoals, URI: made.uri, Position: nil, Node: nodeMarks}

	page, err := made.found.view(t.Context(), marks)
	if err != nil || page.Took != "" {
		t.Fatal("a time before any check:", page.Took, err)
	}

	beforeMs := time.Now().UnixMilli()

	_, err = made.found.check(t.Context(), made.file)
	if err != nil {
		t.Fatal(err)
	}

	page, err = made.found.view(t.Context(), marks)
	if err != nil || !strings.HasSuffix(page.Took, " s") || page.Took == "0.0 s" ||
		!endedSince(page.TookAt, beforeMs) {
		t.Fatalf("%q %d %v", page.Took, page.TookAt, err)
	}

	goalsPage, err := made.found.view(
		t.Context(), ViewAsk{ID: viewGoals, URI: made.uri, Position: nil, Node: ""},
	)
	if err != nil || !strings.Contains(goalsPage.Markdown, ", took "+page.Took+".") {
		t.Fatalf("%q %v", goalsPage.Markdown, err)
	}
}

func endedSince(atMs, beforeMs int64) bool {
	return atMs >= beforeMs && atMs <= time.Now().UnixMilli()
}
