package main

import "github.com/rattlery/rtly/internal/fetch"

const (
	wordUnknown   = "unknown"
	wordFailed    = "Failed"
	wordNoProofs  = "No proofs claimed"
	wordImported  = "Proved at import"
	wordNotSeen   = "Not checked"
	wordUnchecked = "Not re-checked"
	wordRechecked = "Re-checked"
	wordNotAsked  = "Not looked up"
	trustImported = "imported"
	viaImport     = "import"
	viaCI         = "ci"
	recheckDone   = "rechecked"
	recheckSkip   = "skipped"
	recheckQueue  = "queued"
	tierProved    = "proved"
)

type hubRecheck struct {
	Status    string `json:"status"`
	CheckedAt string `json:"checked_at"` //nolint:tagliatelle // the hub names this field
	Reason    string `json:"reason"`
	Compiler  string `json:"compiler_hash"` //nolint:tagliatelle // the hub names this field
	Proved    int    `json:"proved"`
	Total     int    `json:"total"`
	Differs   int    `json:"differs"`
}

type standing struct {
	Proof   string `json:"proof"`
	Trust   string `json:"trust"`
	Recheck string `json:"recheck"`
}

func standingOf(tier, via string, check *hubRecheck) standing {
	status, differs := "", tier == "differs"

	if check != nil {
		status = check.Status
		differs = differs || status == recheckDone && check.Differs > 0
	}

	recheck := recheckWord(status, differs)

	return standing{
		Proof:   proofWord(tier, via, status, recheck),
		Trust:   trustWord(via),
		Recheck: recheck,
	}
}

func proofWord(tier, via, status, recheck string) string {
	imported := via == viaImport

	switch tier {
	case tierProved:
		if imported && recheck == wordRechecked {
			return wordImported
		}

		return "Proved by publisher"
	case "partial":
		return "Partial"
	case "none":
		return wordNoProofs
	case "failed":
		return wordFailed
	case "unchecked", "differs":
		if imported && status != recheckSkip {
			return wordImported
		}

		return wordNotSeen
	}

	return wordUnknown
}

func recheckWord(status string, differs bool) string {
	switch {
	case differs:
		return "Re-check failed"
	case status == recheckDone:
		return wordRechecked
	case status == recheckSkip:
		return "Cannot be re-checked"
	case status == recheckQueue:
		return "Queued"
	}

	return wordUnchecked
}

func shownTier(logged string, got standing) string {
	if got.Recheck == wordRechecked {
		return fetch.TierRechecked
	}

	return logged
}

func shownTrust(logged string, got standing) string {
	if tier := shownTier(logged, got); tier != "" {
		return tier
	}

	return got.Trust
}

func trustWord(via string) string {
	switch via {
	case "":
		return wordUnknown
	case viaImport:
		return trustImported
	case viaCI:
		return "ci-built"
	}

	return "signed"
}
