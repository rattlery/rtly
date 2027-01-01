package record_test

import (
	"slices"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/record"
)

const planted = `pub fn clamp(x: u32) -> (r: u32)
    requires { x < 100 }
    ensures { r <= 10 }
{
    // x > 1 is only said here
    let label: Vec<u32> = name("a < b + 1");
    assert!(x < 101);
    let y = x.0 + 1u32;
    if y > 10 && true {
        10
    } else {
        y
    }
}
`

func TestOneSmallMistakeAtATimeOnlyInTheBody(t *testing.T) {
	t.Parallel()

	mutants := record.Mutants("src/lib.rt", planted, "clamp")
	got := make([]string, 0, len(mutants))

	for _, one := range mutants {
		got = append(got, one.Was+" to "+one.Now)
		if one.Text == planted {
			t.Error("nothing was planted:", one.Was)
		}
	}

	want := []string{
		"+ to -", "1 to 2", "> to >=", "10 to 11", "&& to ||", "true to false", "10 to 11",
	}

	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}

	if names := record.Functions("src/lib.rt", planted); !slices.Equal(names, []string{"clamp"}) {
		t.Error(names)
	}
}

func TestTheVerdictIsWhatTheCheckSaid(t *testing.T) {
	t.Parallel()

	for _, want := range []struct {
		verdict       record.Verdict
		goals, errors int
		done          bool
	}{
		{record.Caught, 1, 1, false},
		{record.Invalid, 0, 1, true},
		{record.Survived, 0, 0, true},
		{record.Unknown, 0, 0, false},
	} {
		report := goals.Report{
			Left: nil, Nothing: "",
			CheckTimes: nil,
			At:         time.Time{},
			Raw:        "",
			Tests:      nil,
			Targets:    nil,
			Files:      nil,
			Complete:   want.done,
			CutOff:     false,
			Goals:      make([]goals.Goal, want.goals),
			Errors:     make([]goals.Problem, want.errors),
		}

		if got := record.Judge(&report); got != want.verdict {
			t.Error(got, "where", want.verdict)
		}
	}
}
