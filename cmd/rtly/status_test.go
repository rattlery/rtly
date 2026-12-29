package main

import (
	"slices"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
)

type statusCase struct {
	got    standing
	trust  string
	status string
	clean  bool
}

func TestOneStatusKeepsEveryFact(t *testing.T) {
	t.Parallel()

	for _, each := range slices.Concat(checkedCases(), uncheckedCases(), unaskedCases()) {
		status, clean := statusOf(each.got, each.trust)
		if status != each.status || clean != each.clean {
			t.Errorf("%+v = %q %v, want %q %v", each.got, status, clean, each.status, each.clean)
		}
	}
}

func checkedCases() []statusCase {
	const (
		pub, built = wordPublisher, "ci-built"
	)

	return []statusCase{
		{standing{pub, built, wordRechecked, ""}, fetch.TierRechecked, fetch.TierRechecked, true},
		{
			standing{wordImported, trustImported, wordRechecked, ""},
			fetch.TierRechecked,
			"re-checked, imported",
			true,
		},
		{
			standing{pub, built, wordRechecked, fetch.UnsignedNote},
			built,
			"re-checked, " + fetch.UnsignedNote + " (ci-built)", false,
		},
		{
			standing{pub, built, wordTestsOpen, ""},
			fetch.TierRechecked,
			"re-checked: tests unevaluated", false,
		},
		{
			standing{wordImported, trustImported, wordTestsOpen, ""},
			fetch.TierRechecked,
			"re-checked: tests unevaluated, imported", false,
		},
		{
			standing{pub, built, wordTestsOpen, fetch.UnsignedNote},
			built,
			"re-checked: tests unevaluated, " + fetch.UnsignedNote + " (ci-built)", false,
		},
	}
}

func uncheckedCases() []statusCase {
	const (
		pub, built = wordPublisher, "ci-built"
		counts     = " (2 of 7 properties)"
		reason     = "Cannot be re-checked (the build failed in three tries)"
	)

	return []statusCase{
		{
			standing{pub, built, wordQueued, ""},
			built,
			"proved by publisher, re-check queued (ci-built)",
			false,
		},
		{
			standing{pub, built, wordRunning, ""},
			built,
			"proved by publisher, being re-checked now (ci-built)",
			false,
		},
		{
			standing{pub, wordSigned, wordUnchecked, ""},
			wordSigned,
			"proved by publisher, not re-checked (signed)", false,
		},
		{
			standing{wordPartly, trustImported, wordNotAll + counts, ""},
			trustImported,
			"partial, 2 of 7 properties proved (imported)", false,
		},
		{
			standing{wordPartly, built, wordNotAll, ""},
			built,
			"partial, not all claims proved (ci-built)", false,
		},
		{
			standing{wordPartly, built, wordPartial, ""},
			built,
			"partial, listed claims re-checked (ci-built)", false,
		},
		{
			standing{wordNoProofs, wordSigned, wordUnchecked, ""},
			wordSigned,
			"no proofs listed (signed)",
			false,
		},
		{standing{pub, built, wordDisputed, ""}, built, "re-check failed (ci-built)", false},
		{
			standing{wordNotSeen, trustImported, reason, ""},
			trustImported,
			"not checked, cannot be re-checked: the build failed in three tries (imported)", false,
		},
	}
}

func unaskedCases() []statusCase {
	const pub, built = wordPublisher, "ci-built"

	return []statusCase{
		{
			standing{pub, wordSigned, wordNotAsked, ""},
			wordSigned,
			"proved by publisher, re-check not looked up (signed)", false,
		},
		{
			standing{wordNotAsked, wordUnknown, wordNotAsked, ""},
			wordUnknown,
			"not looked up (unknown)",
			false,
		},
		{
			standing{wordUnknown, wordUnknown, wordUnchecked, ""},
			wordUnknown,
			"proof unknown, not re-checked (unknown)", false,
		},
		{
			standing{wordNotSeen, trustImported, wordUnchecked, ""},
			trustImported,
			"not checked, not re-checked (imported)", false,
		},
		{
			standing{pub, built, wordUnchecked, ""},
			fetch.TierRechecked,
			"proved by publisher, not re-checked (ci-built)", false,
		},
	}
}

func TestStatusColourFollowsTheStatus(t *testing.T) {
	t.Parallel()

	const (
		added = "Added a@1.0.0: "
		moved = "Updated a 1.0.0 to 1.1.0: "
		found = "a/b 1.0.0  "
	)

	for _, each := range []struct{ head, status, colour, tail string }{
		{added, fetch.TierRechecked, green, ""},
		{added, "re-checked, imported", green, " (needed by b)"},
		{moved, fetch.TierRechecked, green, ", no contract weaker"},
		{found, fetch.TierRechecked, green, ", proved contracts: 5 of 5 functions"},
		{found, "re-checked: tests unevaluated", yellow, ""},
		{found, "re-checked, " + fetch.UnsignedNote + " (ci-built)", yellow, ""},
		{added, "partial, listed claims re-checked (ci-built)", yellow, ""},
		{found, "proved by publisher, not re-checked (signed)", yellow, ""},
		{moved, "re-check failed (ci-built)", red, ""},
	} {
		want := each.head + each.colour + each.status + plain + each.tail
		if got := paintLine(each.head + each.status + each.tail); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
