package lsp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/goals"
)

const foundationSaid = `{"reason":"goal","version":1,"declaration":"first","message":"x ≤ 1",` +
	`"file":"lib.rt","line":1,"column":1}
{"reason":"prove-finished","version":1,"verdict":"refused"}
`

func TestACargoRattleProjectIsProvedByCargo(t *testing.T) {
	t.Parallel()

	runs := []string{}
	made := goalsOf(t, Can{Trusted: true, Offline: false, Linux: true, Toolchain: false}, &runs)
	found := made.found
	root := filepath.Dir(made.file)

	err := os.WriteFile(filepath.Join(root, goals.FoundationMarker), nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	found.lacks = func() string { return "" }
	found.cargo = func(_ context.Context, dir string, args ...string) ([]byte, error) {
		runs = append(runs, dir+" "+strings.Join(args, " "))

		return []byte(foundationSaid), nil
	}

	_, err = found.check(t.Context(), made.file)
	if err != nil {
		t.Fatal(err)
	}

	list := ViewAsk{ID: viewGoals, URI: made.uri, Node: "", Position: nil}
	want := root + " rattle prove --message-format json"

	if got := icons(t, found, list); got != iconOpen+"@1" || len(runs) != 1 || runs[0] != want {
		t.Error(got, runs)
	}
}

func TestNoCargoInAFolderThatIsNotTrusted(t *testing.T) {
	t.Parallel()

	runs := []string{}
	made := goalsOf(t, Can{Trusted: false, Offline: false, Linux: true, Toolchain: false}, &runs)

	err := os.WriteFile(filepath.Join(filepath.Dir(made.file), goals.FoundationMarker), nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	made.found.cargo = func(context.Context, string, ...string) ([]byte, error) {
		t.Error("cargo ran")

		return nil, nil
	}

	_, err = made.found.check(t.Context(), made.file)
	if err != nil {
		t.Fatal(err)
	}
}
