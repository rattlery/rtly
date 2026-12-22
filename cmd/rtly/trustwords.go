package main

const (
	wordUnknown  = "unknown"
	wordImported = "Proved at import"
	wordNotSeen  = "Not checked"
	viaImport    = "import"
	viaCI        = "ci"
	recheckDone  = "rechecked"
	recheckSkip  = "skipped"
	recheckQueue = "queued"
	tierProved   = "proved"
)

type hubRecheck struct {
	Status    string `json:"status"`
	CheckedAt string `json:"checked_at"` //nolint:tagliatelle // the hub names this field
	Reason    string `json:"reason"`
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
	imported := via == viaImport
	status, differs := "", tier == "differs"

	if check != nil {
		status = check.Status
		differs = differs || status == recheckDone && check.Differs > 0
	}

	return standing{
		Proof:   proofWord(tier, imported, status, differs),
		Trust:   trustWord(via),
		Recheck: recheckWord(status, differs),
	}
}

func proofWord(tier string, imported bool, status string, differs bool) string {
	switch tier {
	case tierProved:
		if imported && status == recheckDone && !differs {
			return wordImported
		}

		return "Proved by publisher"
	case "partial":
		return "Partial"
	case "none":
		return "No proofs claimed"
	case "failed":
		return "Failed"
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
		return "Re-checked"
	case status == recheckSkip:
		return "Cannot be re-checked"
	case status == recheckQueue:
		return "Queued"
	}

	return "Not re-checked"
}

func trustWord(via string) string {
	switch via {
	case "":
		return wordUnknown
	case viaImport:
		return "imported"
	case viaCI:
		return "ci-built"
	}

	return "signed"
}
