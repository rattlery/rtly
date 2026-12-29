package diff_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/diff"
)

func at(name, covers, statement string) diff.Property {
	out := prop(name, "proved", "")
	out.Covers, out.Statement = covers, statement

	return out
}

func report(before, after []diff.Property) (string, []diff.Change) {
	now := claims(0, after...)
	for _, one := range after {
		now.Functions = append(now.Functions, one.Covers)
	}

	changes := diff.Compare(claims(0, before...), now)

	return diff.Report("t", changes), changes
}

type versions struct {
	Before []diff.Property `json:"before"`
	After  []diff.Property `json:"after"`
}

// The claims of four seed packages before and after their code went into the module all.
func seeds(t *testing.T) map[string]versions {
	t.Helper()

	out := map[string]versions{}

	for _, pkg := range []string{"hex", "ascii", "ring-buffer", "fnv"} {
		raw, err := fs.ReadFile(os.DirFS("testdata/moved"), pkg+".json")
		if err != nil {
			t.Fatal(err)
		}

		var sides versions

		err = json.Unmarshal(raw, &sides)
		if err != nil {
			t.Fatal(err)
		}

		out[pkg] = sides
	}

	return out
}

func TestMovedSeedsAreNotWeaker(t *testing.T) {
	t.Parallel()

	for pkg, sides := range seeds(t) {
		text, changes := report(sides.Before, sides.After)
		if diff.Weaker(changes) != 0 || !strings.Contains(text, ": moved to ") ||
			strings.Contains(text, "new property") {
			t.Errorf("%s:\n%s", pkg, text)
		}

		back, undone := report(sides.After, sides.Before)
		if diff.Weaker(undone) != 0 || !strings.Contains(back, ": moved to ") {
			t.Errorf("%s back:\n%s", pkg, back)
		}
	}
}

func TestLostProofOfAMovedFunctionIsWeaker(t *testing.T) {
	t.Parallel()

	for pkg, sides := range seeds(t) {
		for idx, gone := range sides.After {
			// fnv states finish twice in the same words, so one stands for the other.
			if strings.Count(gone.Covers, "::") < 2 || strings.HasPrefix(gone.Name, "finish.") {
				continue
			}

			_, lost := report(sides.Before, slices.Delete(slices.Clone(sides.After), idx, idx+1))
			if diff.Weaker(lost) != 1 {
				t.Errorf("%s without %s: %d weaker", pkg, gone.Name, diff.Weaker(lost))
			}
		}
	}
}

func TestMoveIsOneNeutralLine(t *testing.T) {
	t.Parallel()

	text, changes := report(
		[]diff.Property{at("a", "hex::encode", "x"), at("b", "hex::encode", "y")},
		[]diff.Property{at("a", "hex::all::encode", "x"), at("b", "hex::all::encode", "y")},
	)

	want := "t\n  hex::encode: moved to hex::all::encode\nNothing is weaker.\n"
	if text != want || changes[0].Moved == nil || changes[0].Moved.To != "hex::all::encode" {
		t.Errorf("%q", text)
	}
}

func TestReplacedFunctionIsStillWeaker(t *testing.T) {
	t.Parallel()

	for name, after := range map[string][]diff.Property{
		"changed statement": {at("a", "hex::all::encode", "less")},
		"old path stays":    {at("a", "hex::all::encode", "x"), at("b", "hex::encode", "y")},
		"two candidates":    {at("a", "hex::all::encode", "x"), at("c", "hex::other::encode", "x")},
		"other name":        {at("a", "hex::all::decode", "x")},
	} {
		_, changes := report([]diff.Property{at("a", "hex::encode", "x")}, after)
		if diff.Weaker(changes) == 0 {
			t.Errorf("%s: nothing weaker", name)
		}
	}
}

func TestNothingMovesWithoutTheFunctionsOfTheSource(t *testing.T) {
	t.Parallel()

	const old, twin = "hex::encode", "hex::twin::encode"

	before := claims(0, at("encode.value", old, "s"))

	for name, functions := range map[string][]string{
		"no source":                 nil,
		"the old function is there": {old, twin},
	} {
		after := claims(0, at("encode.value", twin, "s"))
		after.Functions = functions

		changes := diff.Compare(before, after)

		said := slices.ContainsFunc(changes, func(one diff.Change) bool {
			return strings.Contains(one.Text, "no readable source")
		})
		if diff.Weaker(changes) != 1 || !diff.MayMove(before, after) ||
			said != (functions == nil) ||
			diff.Complete(changes) == said {
			t.Errorf("%s: %+v", name, changes)
		}
	}
}
