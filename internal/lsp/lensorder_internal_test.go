package lsp

import (
	"context"
	"slices"
	"testing"
)

func lensing(command, title string) *Feature {
	return &Feature{ //nolint:exhaustruct_v5 // only its lenses are asked for
		Lenses: func(context.Context, Place) []Lens {
			return []Lens{{
				Command: &Command{Title: title, Command: command, Arguments: nil},
				Range:   Range{}, //nolint:exhaustruct_v5 // one place for all
			}}
		},
	}
}

func TestFindingsLeadTheLineAndTheFunctionCheckEndsIt(t *testing.T) {
	t.Parallel()

	const clean = "No other answer found in 13 tries"

	line := &spot{ //nolint:exhaustruct_v5 // no place is read
		features: []*Feature{
			lensing(commandCheckFunction, titleCheckFunction),
			lensing(commandCompare, compareTitle),
			lensing(commandShowGoals, "fails"),
			lensing(commandGaps, "Contract also allows 1"),
			lensing(commandGaps, clean),
		},
	}

	var got []string

	for _, one := range lenses(t.Context(), line) {
		if lens, ok := one.(Lens); ok {
			got = append(got, lens.Command.Title)
		}
	}

	want := []string{"Contract also allows 1", "fails", compareTitle, clean, titleCheckFunction}
	if !slices.Equal(got, want) {
		t.Error(got)
	}
}
