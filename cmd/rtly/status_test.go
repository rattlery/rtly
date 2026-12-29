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
		{
			standing{Proof: pub, Trust: built, Recheck: wordRechecked, Note: ""},
			fetch.TierRechecked,
			fetch.TierRechecked,
			true,
		},
		{
			standing{Proof: wordImported, Trust: trustImported, Recheck: wordRechecked, Note: ""},
			fetch.TierRechecked,
			"re-checked, imported",
			true,
		},
		{
			standing{Proof: pub, Trust: built, Recheck: wordRechecked, Note: fetch.UnsignedNote},
			built,
			"re-checked, " + fetch.UnsignedNote + " (ci-built)", false,
		},
		{
			standing{Proof: pub, Trust: built, Recheck: wordTestsOpen, Note: ""},
			fetch.TierRechecked,
			"re-checked: tests unevaluated", false,
		},
		{
			standing{Proof: wordImported, Trust: trustImported, Recheck: wordTestsOpen, Note: ""},
			fetch.TierRechecked,
			"re-checked: tests unevaluated, imported", false,
		},
		{
			standing{Proof: pub, Trust: built, Recheck: wordTestsOpen, Note: fetch.UnsignedNote},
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
			standing{Proof: pub, Trust: built, Recheck: wordQueued, Note: ""},
			built,
			"proved by publisher, re-check queued (ci-built)",
			false,
		},
		{
			standing{Proof: pub, Trust: wordSigned, Recheck: wordUnchecked, Note: ""},
			wordSigned,
			"proved by publisher, not re-checked (signed)", false,
		},
		{
			standing{
				Proof:   wordPartly,
				Trust:   trustImported,
				Recheck: wordNotAll + counts,
				Note:    "",
			},
			trustImported,
			"partial, 2 of 7 properties proved (imported)",
			false,
		},
		{
			standing{Proof: wordPartly, Trust: built, Recheck: wordNotAll, Note: ""},
			built,
			"partial, not all claims proved (ci-built)", false,
		},
		{
			standing{Proof: wordPartly, Trust: built, Recheck: wordPartial, Note: ""},
			built,
			"partial, listed claims re-checked (ci-built)", false,
		},
		{
			standing{Proof: wordNoProofs, Trust: wordSigned, Recheck: wordUnchecked, Note: ""},
			wordSigned,
			"no proofs listed (signed)",
			false,
		},
		{
			standing{Proof: pub, Trust: built, Recheck: wordDisputed, Note: ""},
			built,
			"re-check failed (ci-built)",
			false,
		},
		{
			standing{Proof: wordNotSeen, Trust: trustImported, Recheck: reason, Note: ""},
			trustImported,
			"not checked, cannot be re-checked: the build failed in three tries (imported)", false,
		},
	}
}

func unaskedCases() []statusCase {
	const pub, built = wordPublisher, "ci-built"

	return []statusCase{
		{
			standing{Proof: pub, Trust: built, Recheck: wordRunning, Note: ""},
			built,
			"proved by publisher, being re-checked now (ci-built)", false,
		},
		{
			standing{Proof: pub, Trust: wordSigned, Recheck: wordNotAsked, Note: ""},
			wordSigned,
			"proved by publisher, re-check not looked up (signed)", false,
		},
		{
			standing{Proof: wordNotAsked, Trust: wordUnknown, Recheck: wordNotAsked, Note: ""},
			wordUnknown,
			"not looked up (unknown)",
			false,
		},
		{
			standing{Proof: wordUnknown, Trust: wordUnknown, Recheck: wordUnchecked, Note: ""},
			wordUnknown,
			"proof unknown, not re-checked (unknown)", false,
		},
		{
			standing{Proof: wordNotSeen, Trust: trustImported, Recheck: wordUnchecked, Note: ""},
			trustImported,
			"not checked, not re-checked (imported)", false,
		},
		{
			standing{Proof: pub, Trust: built, Recheck: wordUnchecked, Note: ""},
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
