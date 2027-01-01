package goals_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/goals"
)

const (
	refused = "Proving demo\n" +
		`{"reason":"goal","version":1,"declaration":"half","name":"half-result",` +
		`"message":"x < 2","file":"src/lib.rt","line":4,"column":5,` +
		`"facts":[{"name":"args","text":"{ x : ℕ }"}],` +
		`"paste":[{"purpose":"answer","text":"answer"},{"purpose":"other","text":"no"}],` +
		`"broken_by":{"how":"fits","values":[{"name":"x","value":"9"}],"ran":null}}` + "\n" +
		`{"reason":"goal","version":1,"declaration":"low","line":9,"column":1,` +
		`"broken_by":{"how":"ran","values":[{"name":"x","value":"9"}],"ran":{"holds":false}}}` + "\n" +
		`{"reason":"unfold-suggestion","version":1}` + "\n" +
		`{"reason":"later","version":1}` + "\n" +
		`{"reason":"error","version":1,"severity":"error","code":"E1","message":"mismatch",` +
		`"file":"src/lib.rt","line":12,"column":2,"rendered":"error: mismatch"}` + "\n" +
		`{"reason":"error","version":1,"severity":"warning","message":"unused"}` + "\n" +
		`{"reason":"prove-finished","version":1,"verdict":"refused"}` + "\n"
	proved = `{"reason":"prove-finished","version":1,"verdict":"proved","assumed":["memcpy"]}`
)

func TestFoundationReadsGoalsAndErrors(t *testing.T) {
	t.Parallel()

	report, err := goals.Foundation([]byte(refused))
	if err != nil {
		t.Fatal(err)
	}

	if report.Complete || len(report.Goals) != 2 || len(report.Errors) != 1 {
		t.Fatalf("%+v", report)
	}

	sameGoals(t, &report.Goals[0], &report.Goals[1])
}

func sameGoals(t *testing.T, first, second *goals.Goal) {
	t.Helper()

	if first.Function != "half" || first.Statement != "x < 2" || first.Line != 4 ||
		first.Facts[0] != "args : { x : ℕ }" || first.Answer != "answer" || len(first.Example) != 0 {
		t.Errorf("%+v", first)
	}

	if len(second.Example) != 1 || second.Example[0].Text != "9" {
		t.Errorf("%+v", second)
	}
}

func TestFoundationSaysProvedOnlyWithThatVerdict(t *testing.T) {
	t.Parallel()

	report, err := goals.Foundation([]byte(proved))
	if err != nil || !report.Complete ||
		report.Raw != "cargo rattle: proved\nup to the contracts of memcpy\n" {
		t.Fatalf("%+v %v", report, err)
	}

	for _, one := range []string{
		"", `{"reason":"goal","version":1}`,
		`{"reason":"prove-finished","version":1,"verdict":"failed","message":"no kit"}`,
		`{"reason":"prove-finished","version":2,"verdict":"proved"}`,
	} {
		said, failed := goals.Foundation([]byte(one))
		if failed == nil || said.Complete {
			t.Errorf("%q: %+v", one, said)
		}
	}

	_, err = goals.Foundation(nil)
	if !errors.Is(err, goals.ErrNoVerdict) {
		t.Error(err)
	}
}

func TestFoundationRootIsTheNearestMarker(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	src := filepath.Join(root, "src")

	err := os.MkdirAll(src, 0o750)
	if err == nil {
		err = os.WriteFile(filepath.Join(root, goals.FoundationMarker), nil, 0o600)
	}

	if err != nil {
		t.Fatal(err)
	}

	if found, ok := goals.FoundationRoot(src); !ok || found != root {
		t.Error(found)
	}

	err = os.WriteFile(filepath.Join(src, "MODULE.bazel"), nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	if found, ok := goals.FoundationRoot(src); ok {
		t.Error(found)
	}
}
