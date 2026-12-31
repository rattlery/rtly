package main

import (
	"context"

	"github.com/rattlery/rtly/internal/fetch"
	judging "github.com/rattlery/rtly/internal/judge"
)

const (
	wordUnknown   = judging.Unknown
	wordFailed    = judging.Failed
	wordNoProofs  = judging.NoProofs
	wordImported  = judging.Imported
	wordNotYet    = judging.NotYet
	wordByRecheck = judging.ByRecheck
	wordNotSeen   = judging.NotSeen
	wordUnchecked = judging.Unchecked
	wordRechecked = judging.Rechecked
	wordDisputed  = judging.RecheckFailed
	wordQueued    = judging.Queued
	wordRunning   = judging.Running
	wordCannot    = judging.Cannot
	wordTestsOpen = judging.TestsOpen
	wordNotAll    = judging.NotAll
	wordPartial   = judging.Partial
	wordPartly    = judging.Partly
	wordSigned    = judging.Signed
	wordNotAsked  = judging.NotAsked
	trustImported = judging.TrustImported
	viaImport     = judging.ViaImport
	viaCI         = judging.ViaCI
	recheckDone   = judging.RecheckDone
	recheckSkip   = judging.RecheckSkip
	recheckQueue  = judging.RecheckQueue
	recheckBusy   = judging.RecheckBusy
	tierProved    = judging.TierProved
	tierPartial   = judging.TierPartial
	tierUnchecked = judging.TierUnchecked
	wordPublisher = judging.Publisher
)

type (
	hubRecheck = judging.Recheck
	standing   = judging.Standing
)

func enforce(ctx context.Context, client *fetch.Client, name, version string, got *standing) {
	judging.Enforce(ctx, client, name, version, got)
}

func recheckText(got standing, text string) string { return judging.RecheckText(got, text) }

func standingOf(tier, via string, check *hubRecheck) standing {
	return judging.StandingOf(tier, via, check)
}

func counted(tier, via, disputed string, check *hubRecheck) *hubRecheck {
	return judging.Counting(tier, via, disputed, check)
}

func provedCount(got standing, check *hubRecheck) string { return judging.ProvedCount(got, check) }

func shownTier(logged string, got standing) string { return judging.ShownTier(logged, got) }

// allProved says that the re-check proved every claim, whether or not the tests passed.
func allProved(word string) bool { return judging.AllProved(word) }

// statusOf words a standing as one status, and says whether that is a plain "re-checked".
func statusOf(got standing, trust string) (string, bool) { return judging.Status(got, trust) }

func withReason(got standing, check *hubRecheck) standing { return judging.WithReason(got, check) }

func shownTrust(logged string, got standing) string { return judging.ShownTrust(logged, got) }

func trustWord(via string) string { return judging.TrustWord(via) }
