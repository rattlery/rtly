package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/rattlery/rtly/internal/fetch"
)

const (
	wordUnknown   = "unknown"
	wordFailed    = "Failed"
	wordNoProofs  = "No proofs listed"
	wordImported  = "Proved at import"
	wordNotYet    = "not checked yet"
	wordByRecheck = "proved by re-check"
	wordNotSeen   = "Not checked"
	wordUnchecked = "Not re-checked"
	wordRechecked = "Re-checked"
	wordDisputed  = "Re-check failed"
	wordQueued    = "Queued"
	wordRunning   = "Being re-checked now"
	wordCannot    = "Cannot be re-checked"
	wordTestsOpen = "Re-checked: tests unevaluated"
	wordNotAll    = "Not all claims proved"
	wordPartial   = "Claims passed, package Partial"
	wordPartly    = "Partial"
	wordSigned    = "signed"
	wordNotAsked  = "Not looked up"
	trustImported = "imported"
	viaImport     = "import"
	viaCI         = "ci"
	recheckDone   = "rechecked"
	recheckSkip   = "skipped"
	recheckQueue  = "queued"
	recheckBusy   = "running"
	tierProved    = "proved"
	tierPartial   = "partial"
	tierUnchecked = "unchecked"
	wordPublisher = "Proved by publisher"
)

type hubRecheck struct {
	Status    string `json:"status"`
	CheckedAt string `json:"checked_at"` //nolint:tagliatelle // the hub names this field
	Reason    string `json:"reason"`
	Compiler  string `json:"compiler_hash"` //nolint:tagliatelle // the hub names this field
	// Tests names those that did not pass on Rattlery's server, though every proof did.
	Tests   []string `json:"tests"`
	Proved  int      `json:"proved"`
	Total   int      `json:"total"`
	Differs int      `json:"differs"`
}

type standing struct {
	Proof   string `json:"proof"`
	Trust   string `json:"trust"`
	Recheck string `json:"recheck"`
	//nolint:tagliatelle // two words
	Note string `json:"recheck_note,omitempty"`
}

func enforce(ctx context.Context, client *fetch.Client, name, version string, got *standing) {
	if allProved(got.Recheck) && client.Unsigned(ctx, name, version) {
		got.Note = fetch.UnsignedNote
	}
}

func recheckText(got standing, text string) string {
	if got.Note != "" {
		return text + ", " + got.Note
	}

	return text
}

func standingOf(tier, via string, check *hubRecheck) standing {
	status, differs := "", tier == "differs"

	if check != nil {
		status = check.Status
		differs = differs || status == recheckDone && check.Differs > 0
	}

	recheck := recheckWord(tier, status, differs)
	if recheck == wordRechecked && len(check.Tests) > 0 {
		recheck = wordTestsOpen
	}

	// The re-check covers the listed claims, so all of them can pass on a Partial package.
	if recheck == wordNotAll && tier == tierPartial && check.Total > 0 &&
		check.Proved >= check.Total {
		recheck = wordPartial
	}

	return standing{
		Proof:   proofWord(tier, via, status, recheck),
		Trust:   trustWord(via),
		Recheck: recheck,
		Note:    "",
	}
}

func proofWord(tier, via, status, recheck string) string {
	imported := via == viaImport

	switch tier {
	case tierProved:
		if imported && allProved(recheck) {
			return wordImported
		}

		return wordPublisher
	case tierPartial:
		return wordPartly
	case "none":
		return wordNoProofs
	case "failed":
		return wordFailed
	case tierUnchecked:
		return wordNotSeen
	case "differs":
		return disagreed(via, status)
	}

	return wordUnknown
}

func disagreed(via, status string) string {
	if via == viaImport && status != recheckSkip {
		return wordImported
	}

	return wordNotSeen
}

// allProved says that the re-check proved every claim, whether or not the tests passed.
func allProved(word string) bool { return word == wordRechecked || word == wordTestsOpen }

func provedCount(got standing, check *hubRecheck) string {
	if got.Recheck != wordNotAll || check == nil || check.Total == 0 {
		return ""
	}

	return fmt.Sprintf(" (%d of %d properties)", check.Proved, check.Total)
}

func recheckWord(tier, status string, differs bool) string {
	switch {
	case differs:
		return wordDisputed
	case status == recheckDone && tier == tierProved:
		return wordRechecked
	case status == recheckDone:
		return wordNotAll
	case status == recheckSkip:
		return wordCannot
	case status == recheckQueue:
		return wordQueued
	case status == recheckBusy:
		return wordRunning
	}

	return wordUnchecked
}

// statusOf words a standing as one status, and says whether that is a plain "re-checked".
func statusOf(got standing, trust string) (string, bool) {
	if trust == fetch.TierRechecked {
		trust = got.Trust
	}

	bracket := " (" + trust + ")"

	switch {
	case got.Proof == wordNotAsked:
		return lowerFirst(wordNotAsked) + bracket, false
	case allProved(got.Recheck) && got.Note != "":
		return lowerFirst(got.Recheck) + ", " + got.Note + bracket, false
	case allProved(got.Recheck):
		imported := ""
		if got.Proof == wordImported {
			imported = ", " + trustImported
		}

		return lowerFirst(got.Recheck) + imported, got.Recheck == wordRechecked
	case got.Recheck == wordDisputed:
		return lowerFirst(wordDisputed) + bracket, false
	}

	return shortOfRechecked(got) + bracket, false
}

// shortOfRechecked words a standing of which the checker did not prove every claim.
func shortOfRechecked(got standing) string {
	proof := lowerFirst(got.Proof)
	if got.Proof == wordUnknown {
		proof = "proof " + wordUnknown
	}

	if counts, partly := strings.CutPrefix(got.Recheck, wordNotAll); partly {
		counted, found := strings.CutSuffix(strings.TrimPrefix(counts, " ("), " properties)")
		if !found {
			return proof + ", " + lowerFirst(wordNotAll)
		}

		return proof + ", " + counted + " properties proved"
	}

	switch got.Recheck {
	case wordPartial:
		return proof + ", listed claims re-checked"
	case wordUnchecked:
		if got.Proof == wordNoProofs {
			return proof
		}

		return proof + ", " + lowerFirst(wordUnchecked)
	case wordQueued:
		return proof + ", re-check queued"
	case wordNotAsked:
		return proof + ", re-check " + lowerFirst(wordNotAsked)
	}

	if reason, given := strings.CutPrefix(got.Recheck, wordCannot+" ("); given {
		return proof + ", " + lowerFirst(wordCannot) + ": " + strings.TrimSuffix(reason, ")")
	}

	return proof + ", " + lowerFirst(got.Recheck)
}

func lowerFirst(text string) string {
	if text == "" {
		return ""
	}

	return strings.ToLower(text[:1]) + text[1:]
}

func shownTier(logged string, got standing) string {
	if allProved(got.Recheck) && got.Note == "" {
		return fetch.TierRechecked
	}

	if got.Note != "" && logged == fetch.TierRechecked {
		return ""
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

	return wordSigned
}
