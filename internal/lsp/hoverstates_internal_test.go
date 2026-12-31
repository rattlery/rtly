package lsp

import (
	"time"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/judge"
	"github.com/rattlery/rtly/internal/lock"
)

// HoverState is one hover, or one line of one, and its exact markdown.
type HoverState struct{ Got, Want string }

const (
	stateName = "github.com/rattlery/hex"
	statePage = "https://rattlery.dev/packages/" + stateName
	stateCode = "pub fn f()\n    requires { true }"
)

func HoverStates() map[string]HoverState {
	out := map[string]HoverState{}
	callStates(out)
	ownStates(out)
	standingStates(out)
	tomlStates(out)

	return out
}

const (
	stateFence = "```rattle\n" + stateCode + "\n```\n\n---\n\n"
	stateHolds = " · holds if you meet `requires`"
	stateRight = "○ **Proved in 0.3.4** · re-checked by Rattlery\n\n"
)

type addCall func(state string, requires bool, set func(*judge.Answer), want, anchor string)

func stateCall(name, declaration string, requires, linked bool) *called {
	found := new(called)
	found.item.Declaration, found.item.Requires = declaration, requires
	found.use.Package, found.use.Version = name, "0.3.4"
	found.linked = linked

	return found
}

func callStates(out map[string]HoverState) {
	link := func(anchor string) string {
		return "\n\n[" + stateName + "](" + statePage + "?v=0.3.4) · " +
			"[What this means](https://rattlery.dev/proved" + anchor + ")"
	}
	add := func(state string, requires bool, set func(*judge.Answer), want, anchor string) {
		answer := new(judge.Answer)
		set(answer)

		out["call "+state] = HoverState{
			Got:  hoverText(stateCall(stateName, stateCode, requires, true), answer),
			Want: stateFence + want + link(anchor),
		}
	}
	verdictStates(add)
	warningStates(add)
	unknownStates(add)
	otherStates(out)
}

func verdictStates(add addCall) {
	word := func(word string) func(*judge.Answer) {
		return func(answer *judge.Answer) { answer.Word = word }
	}

	add("re-checked", true, word(judge.ProvedByRecheck),
		"✓ **Proved in 0.3.4** · re-checked by Rattlery"+stateHolds, "#badge-re-checked")
	add("publisher", false, word(judge.ProvedByPublisher),
		"○ **0.3.4 proved, says its publisher** · no re-check by Rattlery confirms it",
		"#badge-proved-by-publisher")
	add("import", false, word(judge.ProvedAtImport),
		"○ **0.3.4 proved at import** by Rattlery · no re-check confirms it",
		"#badge-proved-at-import")
	add("publisher unread", true, func(answer *judge.Answer) {
		answer.Word, answer.RecheckUnread = judge.ProvedByPublisher, true
	}, "○ **0.3.4 proved, says its publisher** · Rattlery's re-check could not be read"+stateHolds,
		"#badge-proved-by-publisher")
	add("import unread", false, func(answer *judge.Answer) {
		answer.Word, answer.RecheckUnread = judge.ProvedAtImport, true
	}, "○ **0.3.4 proved at import** by Rattlery · Rattlery's re-check could not be read",
		"#badge-proved-at-import")
	add("not proved", true, word(judge.NotProved),
		"✗ **Not proved in 0.3.4** · the claims do not cover all of this function",
		"#badge-not-proved")
	add("no contract", false, word(judge.NoContract),
		"— **No contract** · 0.3.4 does not say what this function guarantees",
		"#what-a-contract-says")
	add("dispute unread and saved", true, func(answer *judge.Answer) {
		answer.Word, answer.DisputeUnread, answer.AsOf = judge.ProvedByRecheck, true, "2026-01-02"
	}, "✓ **Proved in 0.3.4** · re-checked by Rattlery"+stateHolds+
		" · disputes could not be read · saved 2026-01-02", "#badge-re-checked")
}

func warningStates(add addCall) {
	warned := func(set func(*judge.Answer)) func(*judge.Answer) {
		return func(answer *judge.Answer) {
			answer.Word = judge.ProvedByRecheck
			set(answer)
		}
	}

	add("one differs", false, warned(func(a *judge.Answer) { a.Marks.Differs = 1 }),
		stateRight+"⚠ **0.3.4 fails Rattlery's re-check** · 1 result differs from its claims",
		"#badge-re-check-failed")
	add("two differ and disputed", false, warned(func(a *judge.Answer) {
		a.Marks = fetch.Marks{Differs: 2, Disputed: "bad\nclaim"}
	}), "⚠ **0.3.4 is disputed:** bad claim\n\n"+
		"⚠ **0.3.4 fails Rattlery's re-check** · 2 results differ from its claims", "#badge-disputed")
	add("disputed", false, warned(func(a *judge.Answer) { a.Marks.Disputed = "*bad*" }),
		"⚠ **0.3.4 is disputed:** \\*bad\\*", "#badge-disputed")
	add("disputed and not known", false, func(answer *judge.Answer) {
		answer.Word, answer.Why.Kind, answer.Marks.Disputed = judge.NotKnown, judge.Changed, "bad"
	}, "⚠ **0.3.4 is disputed:** bad\n\n"+
		"? **Proof not known** · the installed files were changed: run `rtly fetch`", "#badge-disputed")
	add("unpinned", false, warned(func(a *judge.Answer) {
		a.Other = judge.OtherCode{Unpinned: stateName, File: "", May: true}
	}), stateRight+"⚠ Your build may use other code: MODULE.bazel does not pin `"+stateName+"`",
		"#badge-re-checked")
	add("settings file", false, warned(func(a *judge.Answer) {
		a.Other = judge.OtherCode{Unpinned: "", File: ".bazelrc", May: true}
	}), stateRight+"⚠ Your build may use other code: .bazelrc can swap a package's code",
		"#badge-re-checked")
	add("settings", false, warned(func(a *judge.Answer) { a.Other.May = true }),
		stateRight+"⚠ Your build may use other code: this project has settings that can swap "+
			"a package's code", "#badge-re-checked")
}

func otherStates(out map[string]HoverState) {
	reading := new(judge.Answer)
	reading.Word, reading.Why.Kind = judge.NotKnown, judge.Reading
	out["call reading"] = HoverState{
		Got:  hoverText(stateCall(stateName, stateCode, true, true), reading),
		Want: stateFence + "? **Reading the proof** · hover again in a moment",
	}

	plain := new(judge.Answer)
	plain.Word = judge.NoContract
	out["call another hub, several declarations"] = HoverState{
		Got: hoverText(stateCall("a*b", "", false, false), plain),
		Want: "Several declarations share this name.\n\n---\n\n" +
			"— **No contract** · 0.3.4 does not say what this function guarantees\n\na\\*b",
	}
}

func unknownStates(add addCall) {
	for kind, words := range map[judge.Kind]string{
		judge.NotInstalled:    "not installed: run `rtly fetch`",
		judge.Changed:         "the installed files were changed: run `rtly fetch`",
		judge.Moved:           "rtly.lock changed since its files were checked",
		judge.NotLocked:       "it is not in rtly.lock: run `rtly lock`",
		judge.OtherVersion:    "MODULE.bazel asks for another version: run `rtly lock`",
		judge.Overridden:      "`rtly override` takes it from a local folder",
		judge.Replaced:        "MODULE.bazel replaces it with other code",
		judge.NotFollowed:     "the project holds a link or file that rtly does not follow",
		judge.Uncompared:      "the installed files could not be compared with rtly.lock",
		judge.ClaimsUnchecked: "its claims could not be checked against the signed log",
		judge.LockUnreadable:  "rtly.lock could not be read",
		judge.DeclaredTwice:   "the package declares this name more than once",
		judge.UnclaimedUnread: "its publisher does not claim it, and Rattlery's re-check " +
			"could not be read",
	} {
		add("not known: "+words, true, func(answer *judge.Answer) {
			answer.Word, answer.Why.Kind, answer.Reason = judge.NotKnown, kind, "raw error"
		}, "? **Proof not known** · "+words, "")
	}

	add("not known, of a dependency", false, func(answer *judge.Answer) {
		answer.Word = judge.NotKnown
		answer.Why.Kind, answer.Why.Dependency = judge.Changed, "github.com/a/b"
	}, "? **Proof not known** · its dependency `github.com/a/b`: "+
		"the installed files were changed: run `rtly fetch`", "")
}

func ownStates(out map[string]HoverState) {
	const fence = "```rattle\nfn f()\n```\n\n---\n\n"

	out["own with contract"] = HoverState{
		Got: ownText(ownFunction{code: "fn f()", doc: "Gives *one*.\nTwice.", stated: true}),
		Want: fence + "**Your code** · contract stated, not looked up here whether it is proved" +
			"\n\nGives \\*one\\*.\nTwice.",
	}
	out["own without contract"] = HoverState{
		Got:  ownText(ownFunction{code: "fn f()", doc: "", stated: false}),
		Want: fence + "**Your code** · no contract",
	}
}

const (
	stateListed = " · from Rattlery's package list"
	statePartly = "○ **Partly proved** · "
)

type addStanding func(state string, got judge.Standing, check *judge.Recheck, confirmed bool,
	want, anchor string)

func standingOfTest(proof, recheck, note string) judge.Standing {
	var got judge.Standing

	got.Proof, got.Recheck, got.Note = proof, recheck, note

	return got
}

func standingStates(out map[string]HoverState) {
	add := func(state string, got judge.Standing, check *judge.Recheck, confirmed bool,
		want, anchor string,
	) {
		said := standingLine(listedVersion{check: check, got: &got, confirmed: confirmed})
		out["toml "+state] = HoverState{
			Got:  said.text + " " + said.anchor,
			Want: want + " " + anchor,
		}
	}

	recheckedStates(add)
	listedStates(add)
}

func recheckedStates(add addStanding) {
	part, all := new(judge.Recheck), new(judge.Recheck)
	part.Proved, part.Total = 2, 3
	all.Proved, all.Total = 3, 3

	add("confirmed", standingOfTest(judge.Publisher, judge.Rechecked, ""), nil, true,
		"✓ **Every listed claim proved** · re-checked by Rattlery", "badge-re-checked")
	add("not confirmed", standingOfTest(judge.Publisher, judge.Rechecked, ""), nil, false,
		"○ **Re-checked by Rattlery** · from its package list, not verified here",
		"badge-re-checked")
	add("tests open", standingOfTest(judge.Publisher, judge.TestsOpen, ""), nil, true,
		"✓ **Every listed claim proved** · re-checked by Rattlery · "+
			"some tests did not pass on its server", "badge-re-checked")
	add("partial", standingOfTest(judge.Partly, judge.Partial, ""), nil, true,
		statePartly+"every listed claim passed Rattlery's re-check", "badge-partial")
	add("partial unconfirmed", standingOfTest(judge.Partly, judge.Partial, ""), nil, false,
		statePartly+"every listed claim passed Rattlery's re-check"+stateListed, "badge-partial")
	add("not all", standingOfTest(judge.Publisher, judge.NotAll, ""), part, false,
		statePartly+"Rattlery's re-check proved 2 of 3 claims"+stateListed, "badge-partial")
	add("not all, counts full", standingOfTest(judge.Publisher, judge.NotAll, ""), all, false,
		statePartly+"Rattlery's re-check did not prove all of it"+stateListed, "badge-partial")
	add("failing", standingOfTest(judge.Publisher, judge.RecheckFailed, ""), nil, false,
		"⚠ **Fails Rattlery's re-check**"+stateListed, "badge-re-check-failed")
}

func listedStates(add addStanding) {
	for recheck, words := range map[string]string{
		judge.Queued: "re-check queued", judge.Running: "being re-checked now",
		judge.Cannot: "cannot be re-checked", judge.Unchecked: "not re-checked",
	} {
		add(words, standingOfTest(judge.Publisher, recheck, ""), nil, false,
			"○ **Proved, says its publisher** · "+words+stateListed, "badge-proved-by-publisher")
	}

	add("import", standingOfTest(judge.Imported, judge.Unchecked, ""), nil, false,
		"○ **Proved at import** by Rattlery · not re-checked"+stateListed, "badge-proved-at-import")
	add("partly", standingOfTest(judge.Partly, judge.Unchecked, ""), nil, false,
		statePartly+"not re-checked"+stateListed, "badge-partial")
	add("no proofs", standingOfTest(judge.NoProofs, judge.Unchecked, ""), nil, false,
		"— **No proofs listed**"+stateListed, "badge-no-proofs-listed")
	add("failed", standingOfTest(judge.Failed, judge.Unchecked, ""), nil, false,
		"✗ **Proof failed**"+stateListed, "badge-failed")
	add("not checked", standingOfTest(judge.NotSeen, judge.Unchecked, ""), nil, false,
		"? **Not checked**"+stateListed, "badge-not-checked")
	add("unknown", standingOfTest(judge.Unknown, judge.Unchecked, ""), nil, false,
		"? **Proof not known**", "")
	add("unsigned", standingOfTest(judge.Publisher, judge.Rechecked, "old"), nil, true,
		"○ **Re-checked by Rattlery** · from its package list, not verified here"+
			" · by an older check without a signature", "badge-re-checked")
}

const (
	stateUnlocked = "**" + stateName + "**\n\n"
	stateLocked   = "**[" + stateName + "](" + statePage + "?v=1.0.0)** 1.0.0\n\n" +
		"? **Proof not known**\n\n"
	stateMeans = "\n\n[What this means](https://rattlery.dev/proved)"
	stateLack  = "Not in rtly.lock · run `rtly lock`\n\n"
)

type addToml func(state string, one tomlPackage, isLocked bool, want string)

func stateEntry() *config.Entry {
	entry := new(config.Entry)
	entry.Name, entry.Range = stateName, "^1.0"

	return entry
}

func statePackage(yanked string, versions ...string) tomlPackage {
	var one tomlPackage

	one.link, one.Page, one.Faults = statePage, new(tomlPage), map[string]fetch.Fault{}

	for _, version := range versions {
		var listed tomlVersion

		var fault fetch.Fault

		listed.Version, listed.Yanked = version, version == yanked
		fault.Yanked = listed.Yanked
		one.Page.Versions = append(one.Page.Versions, listed)
		one.Faults[version] = fault
	}

	return one
}

func tomlStates(out map[string]HoverState) {
	add := func(state string, one tomlPackage, isLocked bool, want string) {
		facts := new(tomlFacts)
		facts.packages = map[string]tomlPackage{stateName: one}

		if isLocked {
			var row lock.Package

			row.Name, row.Version = stateName, "1.0.0"
			facts.file.Packages = []lock.Package{row}
		}

		out["toml "+state] = HoverState{Got: facts.describe(stateEntry()), Want: want}
	}

	unreadStates(out)
	lockedStates(add)
	unlockedStates(add)
}

func unreadStates(out map[string]HoverState) {
	var project *tomlFacts

	out["toml reading"] = HoverState{
		Got:  project.describe(stateEntry()),
		Want: stateUnlocked + "Reading the project · hover again in a moment",
	}
	strange := new(tomlFacts)
	strange.strange = "raw"
	out["toml strange folder"] = HoverState{
		Got: strange.describe(stateEntry()),
		Want: stateUnlocked + "? **Proof not known** · " +
			"the project holds a link or file that rtly does not follow",
	}
}

func lockedStates(add addToml) {
	add("newest", statePackage("", "1.0.0"), true, stateLocked+"newest version"+stateMeans)
	add("newer", statePackage("", "1.0.0", "1.1.0"), true, stateLocked+"1.1.0 is newer"+stateMeans)
	add("outside the range", statePackage("", "1.0.0", "1.1.0", "2.0.0"), true,
		stateLocked+"1.1.0 is newest in `^1.0`, 2.0.0 outside it"+stateMeans)
	add(
		"not offered",
		statePackage("1.1.0", "1.0.0", "1.1.0"),
		true,
		stateLocked+"1.1.0 not offered: yanked"+stateMeans,
	)

	kept := statePackage("", "1.0.0")
	kept.licence, kept.saved = "MIT", true
	kept.Read = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	add(
		"licence and saved",
		kept,
		true,
		stateLocked+"newest version · MIT · saved 2026-01-02"+stateMeans,
	)

	unread := statePackage("", "1.0.0")
	unread.unread = true
	add("hub did not answer", unread, true, stateLocked+"newer versions not known"+stateMeans)
}

func unlockedStates(add addToml) {
	head := "**[" + stateName + "](" + statePage + ")**\n\n"
	add("unlocked", statePackage("", "1.0.0", "2.0.0"), false,
		head+stateLack+"1.0.0 is newest in `^1.0`, 2.0.0 outside it")

	gone := statePackage("", "1.0.0")
	gone.Page.Deprecated = &tomlDeprecation{Message: "old", Successor: ""}
	add("unlocked and deprecated", gone, false,
		head+stateLack+"1.0.0 is newest\n\n"+markdown(gone.Page.Deprecated.words()))
}
