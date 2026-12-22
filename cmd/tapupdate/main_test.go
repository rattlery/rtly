package main

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestUpdatePutsTheReleaseFormulaOnABranchAndMergesIt(t *testing.T) {
	t.Parallel()

	var calls []string

	err := update(
		t.Context(),
		[]string{"v1.2.3"},
		func(_ context.Context, args ...string) ([]byte, error) {
			calls = append(calls, strings.Join(args, " "))

			return []byte("out\n"), nil
		},
	)

	want := "content=" + base64.StdEncoding.EncodeToString([]byte("out\n"))
	put := slices.IndexFunc(calls, func(call string) bool { return strings.Contains(call, want) })
	last := "pr merge rtly-1.2.3 --repo rattlery/homebrew-tap --auto --squash"

	if err != nil || put < 0 || !strings.Contains(calls[put], "branch=rtly-1.2.3") ||
		calls[len(calls)-1] != last {
		t.Fatalf("%v %q", err, calls)
	}
}

func TestUpdateRefusesATagThatIsNotAVersion(t *testing.T) {
	t.Parallel()

	err := update(t.Context(), []string{"main"}, nil)
	if !errors.Is(err, errUsage) {
		t.Fatalf("%v", err)
	}
}
