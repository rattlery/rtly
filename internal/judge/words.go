// Package judge says what is proved, for rtly audit and the editor server.
package judge

import (
	"context"
	"fmt"

	"github.com/rattlery/core/envrun"
	"github.com/rattlery/rtly/internal/fetch"
)

const (
	Unknown       = "unknown"
	Failed        = "Failed"
	NoProofs      = "No proofs listed"
	Imported      = "Proved at import"
	NotYet        = "not checked yet"
	RecheckFailed = "Re-check failed"
	ByRecheck     = "proved by re-check"
	NotSeen       = "Not checked"
	Unchecked     = "Not re-checked"
	Rechecked     = "Re-checked"
	TestsOpen     = "Re-checked: tests unevaluated"
	NotAll        = "Not all claims proved"
	Partial       = "Claims passed, package Partial"
	Partly        = "Partial"
	Queued        = "Queued"
	Running       = "Being re-checked now"
	Cannot        = "Cannot be re-checked"
	Signed        = "signed"
	NotAsked      = "Not looked up"
	TrustImported = "imported"
	ViaImport     = "import"
	ViaCI         = "ci"
	RecheckDone   = "rechecked"
	RecheckSkip   = "skipped"
	RecheckQueue  = "queued"
	RecheckBusy   = "running"
	TierProved    = "proved"
	TierPartial   = "partial"
	TierUnchecked = "unchecked"
	Publisher     = "Proved by publisher"
)

// Environment is the "environment" object, as the hub and rtly recheck --json give it.
type Environment struct {
	Status     envrun.Status `json:"status"`
	Reason     envrun.Reason `json:"reason,omitempty"`
	Image      string        `json:"image,omitempty"`
	Digest     string        `json:"digest,omitempty"`
	FileSHA256 string        `json:"file_sha256,omitempty"` //nolint:tagliatelle // the hub names this field
	Time       string        `json:"time,omitempty"`
	Passed     int           `json:"passed"`
	Failed     int           `json:"failed"`
}

type Recheck struct {
	// Environment is absent from an older hub.
	Environment *Environment `json:"environment"`
	Status      string       `json:"status"`
	CheckedAt   string       `json:"checked_at"` //nolint:tagliatelle // the hub names this field
	Reason      string       `json:"reason"`
	Compiler    string       `json:"compiler_hash"` //nolint:tagliatelle // the hub names this field
	// Tests names those that did not pass on Rattlery's server, though every proof did.
	Tests   []string `json:"tests"`
	Proved  int      `json:"proved"`
	Total   int      `json:"total"`
	Differs int      `json:"differs"`
}

type Standing struct {
	Proof   string `json:"proof"`
	Trust   string `json:"trust"`
	Recheck string `json:"recheck"`
	//nolint:tagliatelle // two words
	Note string `json:"recheck_note,omitempty"`
}

func Enforce(ctx context.Context, client *fetch.Client, name, version string, got *Standing) {
	if AllProved(got.Recheck) && client.Unsigned(ctx, name, version) {
		got.Note = fetch.UnsignedNote
	}
}

func RecheckText(got Standing, text string) string {
	if got.Note != "" {
		return text + ", " + got.Note
	}

	return text
}

func StandingOf(tier, via string, check *Recheck) Standing {
	status, differs := "", tier == "differs"

	if check != nil {
		status = check.Status
		differs = differs || status == RecheckDone && check.Differs > 0
	}

	recheck := recheckWord(tier, status, differs)
	if recheck == Rechecked && len(check.Tests) > 0 {
		recheck = TestsOpen
	}

	// The re-check covers the listed claims, so all of them can pass on a Partial package.
	if recheck == NotAll && tier == TierPartial && check.Total > 0 &&
		check.Proved >= check.Total {
		recheck = Partial
	}

	return Standing{
		Proof:   proofWord(tier, via, status, recheck),
		Trust:   TrustWord(via),
		Recheck: recheck,
		Note:    "",
	}
}

func proofWord(tier, via, status, recheck string) string {
	imported := via == ViaImport

	switch tier {
	case TierProved:
		if imported && AllProved(recheck) {
			return Imported
		}

		return Publisher
	case TierPartial:
		return Partly
	case "none":
		return NoProofs
	case "failed":
		return Failed
	case TierUnchecked:
		return NotSeen
	case "differs":
		return disagreed(via, status)
	}

	return Unknown
}

func disagreed(via, status string) string {
	if via == ViaImport && status != RecheckSkip {
		return Imported
	}

	return NotSeen
}

// AllProved says that the re-check proved every claim, whether or not the tests passed.
func AllProved(word string) bool { return word == Rechecked || word == TestsOpen }

func ProvedCount(got Standing, check *Recheck) string {
	if got.Recheck != NotAll || check == nil || check.Total == 0 {
		return ""
	}

	return fmt.Sprintf(" (%d of %d properties)", check.Proved, check.Total)
}

func recheckWord(tier, status string, differs bool) string {
	switch {
	case differs:
		return RecheckFailed
	case status == RecheckDone && tier == TierProved:
		return Rechecked
	case status == RecheckDone:
		return NotAll
	case status == RecheckSkip:
		return Cannot
	case status == RecheckQueue:
		return Queued
	case status == RecheckBusy:
		return Running
	}

	return Unchecked
}

func ShownTier(logged string, got Standing) string {
	if AllProved(got.Recheck) && got.Note == "" {
		return fetch.TierRechecked
	}

	if got.Note != "" && logged == fetch.TierRechecked {
		return ""
	}

	return logged
}

func ShownTrust(logged string, got Standing) string {
	if tier := ShownTier(logged, got); tier != "" {
		return tier
	}

	return got.Trust
}

func TrustWord(via string) string {
	switch via {
	case "":
		return Unknown
	case ViaImport:
		return TrustImported
	case ViaCI:
		return "ci-built"
	}

	return Signed
}
