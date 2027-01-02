package goals_test

import (
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/goals"
)

func read(t *testing.T, name string) ([]goals.Goal, []goals.Problem) {
	t.Helper()

	data, err := fs.ReadFile(os.DirFS("testdata"), name)
	if err != nil {
		t.Fatal(err)
	}

	return goals.Read(string(data))
}

func TestReadPutsEveryGoalOnItsLine(t *testing.T) {
	t.Parallel()

	for name, want := range map[string][]string{
		"ensures.txt":  {"low_half src/lib.rt returns 6"},
		"requires.txt": {"caller src/lib.rt need-requires-clause-small 10"},
		"loop.txt":     {"count src/lib.rt returns 12"},
		"two.txt":      {"first src/lib.rt returns 6", "second src/lib.rt returns 12"},
		"branches.txt": {"paths src/lib.rt returns 73"},
		"bazel.txt":    {"zz_probe hex/src/lib.rt returns 233"},
	} {
		found, problems := read(t, name)

		got := make([]string, 0, len(found))

		for _, goal := range found {
			got = append(got, strings.Join([]string{
				goal.Function, goal.File, goal.Name, itoa(goal.Line),
			}, " "))

			if goal.Statement == "" || len(goal.Facts) == 0 ||
				!strings.Contains(goal.Answer, "-goal") {
				t.Error(name, goal)
			}

			if !strings.HasPrefix(goal.Answer, "from RattleGenerated.Prelude use ThisTarget\n") {
				t.Error(name, goal.Answer)
			}
		}

		if !slices.Equal(got, want) || len(problems) != 0 {
			t.Error(name, got, problems)
		}
	}
}

func TestReadKeepsFactsValuesAndUnknownLines(t *testing.T) {
	t.Parallel()

	found, _ := read(t, "requires.txt")
	if !slices.Equal(found[0].Example, []goals.Value{{Name: "y", Text: "10"}}) {
		t.Error(found[0].Example)
	}

	all := strings.Join(found[0].Facts, "\n")
	for _, want := range []string{"ranges : { y : args.y < (2 ^ 32); }", "the goal does not follow"} {
		if !strings.Contains(all, want) {
			t.Error(want, all)
		}
	}
}

func TestReadKeepsTheValuesPrintedBelowTheFailingLine(t *testing.T) {
	t.Parallel()

	found, problems := read(t, "fails.txt")

	want := []goals.Value{
		{Name: "channel", Text: "1"},
		{Name: "wrapping_add.result", Text: "0"},
		{Name: "by", Text: "255"},
	}
	if len(found) != 1 || len(problems) != 0 || !slices.Equal(found[0].Example, want) {
		t.Error(found, problems)
	}
}

func TestReadKeepsTheAdviceAndBranchingFacts(t *testing.T) {
	t.Parallel()

	found, _ := read(t, "loop.txt")

	all := strings.Join(found[0].Facts, "\n")
	for _, want := range []string{
		"given loop-i", "proofs/Invariants.antt", "count = record { loop-i = ..; }",
	} {
		if !strings.Contains(all, want) {
			t.Error(want, all)
		}
	}

	if strings.Contains(found[0].Answer, "Invariants") || found[0].Example != nil {
		t.Error(found[0].Answer)
	}

	found, _ = read(t, "branches.txt")
	if !slices.ContainsFunc(found[0].Facts, func(fact string) bool {
		return strings.HasPrefix(fact, "if-x-ne0 : ") && strings.HasSuffix(fact, "}") &&
			strings.Contains(fact, "| inr way")
	}) {
		t.Error(found[0].Facts)
	}
}

func TestReadTakesAPossibleCounterexample(t *testing.T) {
	t.Parallel()

	found, _ := goals.Read("error: `f` has goals that proofs/ doesn't answer\n --> a.rt:1:1\n" +
		"  |\n1 | fn f\n  | ^\n    goal returns : x\n      possible counterexample:\n" +
		"        x = 5, y = 0\n      something new\n")
	if len(found) != 1 || found[0].Line != 1 ||
		!slices.Equal(
			found[0].Example,
			[]goals.Value{{Name: "x", Text: "5"}, {Name: "y", Text: "0"}},
		) ||
		!slices.Contains(found[0].Facts, "something new") {
		t.Error(found)
	}

	found, _ = goals.Read("error: `g` has goals that its tactic doesn't prove\n --> a.rt:3:1\n" +
		"    words of a later compiler\n")
	if len(found) != 1 || found[0].Function != "g" || found[0].Line != 3 ||
		!slices.Equal(found[0].Facts, []string{"words of a later compiler"}) {
		t.Error(found)
	}
}

func TestReadFindsTheOtherErrors(t *testing.T) {
	t.Parallel()

	found, problems := read(t, "names.txt")
	if len(found) != 0 || len(problems) != 3 || problems[2].Line != 14 ||
		problems[2].Column != 20 ||
		problems[0].Text != "nothing named `missing_fn` is in scope" {
		t.Error(found, problems)
	}
}

func TestReadFindsAnTTErrors(t *testing.T) {
	t.Parallel()

	_, problems := read(t, "antt.txt")
	if len(problems) != 2 || problems[0].File != "Lib.antt" || problems[0].Line != 4 ||
		problems[0].Code != "TypeMismatch" || problems[1].Code != "Scope" {
		t.Error(problems)
	}
}

func TestReadTakesAHoleOfAnTTAsAGoal(t *testing.T) {
	t.Parallel()

	found, _ := read(t, "antt.txt")
	if len(found) != 1 || found[0].Function != "hole" || found[0].Name != "?h" ||
		found[0].Statement != "ℕ" || found[0].Line != 7 || found[0].Column != 10 ||
		!slices.Equal(found[0].Facts, []string{"n : ℕ"}) {
		t.Error(found)
	}
}

func TestReadFindsUnplacedErrors(t *testing.T) {
	t.Parallel()

	_, problems := goals.Read("error: `p` has no tests\nerror: `p` has no tests\n")
	if len(problems) != 1 || problems[0].File != "" {
		t.Error(problems)
	}
}
