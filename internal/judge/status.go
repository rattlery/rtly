package judge

import (
	"strings"

	"github.com/rattlery/rtly/internal/fetch"
)

// WithReason adds to the re-check how much was proved, or why it could not run.
func WithReason(got Standing, check *Recheck) Standing {
	got.Recheck += ProvedCount(got, check)

	if check != nil && check.Status == RecheckSkip && check.Reason != "" {
		got.Recheck += " (" + check.Reason + ")"
	}

	return got
}

func Counting(tier, via, disputed string, check *Recheck) *Recheck {
	if disputed != "" && StandingOf(tier, via, check).Recheck != RecheckFailed {
		return nil
	}

	return check
}

// Status words a standing as one status, and says whether that is a plain "re-checked".
func Status(got Standing, trust string) (string, bool) {
	if trust == fetch.TierRechecked {
		trust = got.Trust
	}

	bracket := " (" + trust + ")"

	switch {
	case got.Proof == NotAsked:
		return lowerFirst(NotAsked) + bracket, false
	case AllProved(got.Recheck) && got.Note != "":
		return lowerFirst(got.Recheck) + ", " + got.Note + bracket, false
	case AllProved(got.Recheck):
		imported := ""
		if got.Proof == Imported {
			imported = ", " + TrustImported
		}

		return lowerFirst(got.Recheck) + imported, got.Recheck == Rechecked
	case got.Recheck == RecheckFailed:
		return lowerFirst(RecheckFailed) + bracket, false
	}

	return shortOfRechecked(got) + bracket, false
}

// shortOfRechecked words a standing of which the checker did not prove every claim.
func shortOfRechecked(got Standing) string {
	proof := lowerFirst(got.Proof)
	if got.Proof == Unknown {
		proof = "proof " + Unknown
	}

	if counts, partly := strings.CutPrefix(got.Recheck, NotAll); partly {
		counted, found := strings.CutSuffix(strings.TrimPrefix(counts, " ("), " properties)")
		if !found {
			return proof + ", " + lowerFirst(NotAll)
		}

		return proof + ", " + counted + " properties proved"
	}

	switch got.Recheck {
	case Partial:
		return proof + ", listed claims re-checked"
	case Unchecked:
		if got.Proof == NoProofs {
			return proof
		}

		return proof + ", " + lowerFirst(Unchecked)
	case Queued:
		return proof + ", re-check queued"
	case NotAsked:
		return proof + ", re-check " + lowerFirst(NotAsked)
	}

	if reason, given := strings.CutPrefix(got.Recheck, Cannot+" ("); given {
		return proof + ", " + lowerFirst(Cannot) + ": " + strings.TrimSuffix(reason, ")")
	}

	return proof + ", " + lowerFirst(got.Recheck)
}

func lowerFirst(text string) string {
	if text == "" {
		return ""
	}

	return strings.ToLower(text[:1]) + text[1:]
}
