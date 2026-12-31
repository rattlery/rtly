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

func callStates(out map[string]HoverState) {
	const fence = "```rattle\n" + stateCode + "\n```\n\n---\n\n"

	link := func(anchor string) string {
		return "\n\n[" + stateName + "](" + statePage + "?v=0.3.4) · " +
			"[What this means](https://rattlery.dev/proved" + anchor + ")"
	}
	add := func(state string, requires bool, set func(*judge.Answer), want, anchor string) {
		answer := new(judge.Answer)
		set(answer)

		out["call "+state] = HoverState{
			Got:  callText(stateName, "0.3.4", stateCode, requires, true, answer),
			Want: fence + want + link(anchor),
		}
	}
	word := func(word string) func(*judge.Answer) {
		return func(answer *judge.Answer) { answer.Word = word }
	}

	const holds = " · holds if you meet `requires`"

	add("re-checked", true, word(judge.ProvedByRecheck),
		"✓ **Proved in 0.3.4** · re-checked by Rattlery"+holds, "#badge-re-checked")
	add("publisher", false, word(judge.ProvedByPublisher),
		"○ **0.3.4 proved, says its publisher** · no re-check by Rattlery confirms it",
		"#badge-proved-by-publisher")
	add("import", false, word(judge.ProvedAtImport),
		"○ **0.3.4 proved at import** by Rattlery · no re-check confirms it",
		"#badge-proved-at-import")
	add("publisher unread", true, func(answer *judge.Answer) {
		answer.Word, answer.RecheckUnread = judge.ProvedByPublisher, true
	}, "○ **0.3.4 proved, says its publisher** · Rattlery's re-check could not be read"+holds,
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
	}, "✓ **Proved in 0.3.4** · re-checked by Rattlery"+holds+
		" · disputes could not be read · saved 2026-01-02", "#badge-re-checked")

	const proved = "○ **Proved in 0.3.4** · re-checked by Rattlery\n\n"

	warned := func(set func(*judge.Answer)) func(*judge.Answer) {
		return func(answer *judge.Answer) {
			answer.Word = judge.ProvedByRecheck
			set(answer)
		}
	}

	add("one differs", false, warned(func(a *judge.Answer) { a.Marks.Differs = 1 }),
		proved+"⚠ **0.3.4 fails Rattlery's re-check** · 1 result differs from its claims",
		"#badge-re-check-failed")
	add("two differ and disputed", false, warned(func(a *judge.Answer) {
		a.Marks = fetch.Marks{Differs: 2, Disputed: "bad\nclaim"}
	}), proved+"⚠ **0.3.4 fails Rattlery's re-check** · 2 results differ from its claims\n\n"+
		"⚠ **0.3.4 is disputed:** bad claim", "#badge-re-check-failed")
	add("disputed", false, warned(func(a *judge.Answer) { a.Marks.Disputed = "*bad*" }),
		proved+"⚠ **0.3.4 is disputed:** \\*bad\\*", "#badge-disputed")
	add("unpinned", false, warned(func(a *judge.Answer) {
		a.Other = judge.OtherCode{Unpinned: stateName, May: true}
	}), proved+"⚠ Your build may use other code: MODULE.bazel does not pin `"+stateName+"`",
		"#badge-re-checked")
	add("settings", false, warned(func(a *judge.Answer) { a.Other.May = true }),
		proved+"⚠ Your build may use other code: this project has settings that can swap "+
			"a package's code", "#badge-re-checked")

	unknownStates(add)

	reading := new(judge.Answer)
	reading.Word, reading.Why.Kind = judge.NotKnown, judge.Reading
	out["call reading"] = HoverState{
		Got:  callText(stateName, "0.3.4", stateCode, true, true, reading),
		Want: fence + "? **Reading the proof** · hover again in a moment",
	}

	plain := &judge.Answer{}
	plain.Word = judge.NoContract
	out["call another hub, several declarations"] = HoverState{
		Got: callText("a*b", "0.3.4", "", false, false, plain),
		Want: "Several declarations share this name.\n\n---\n\n" +
			"— **No contract** · 0.3.4 does not say what this function guarantees\n\na\\*b",
	}
}

func unknownStates(add func(string, bool, func(*judge.Answer), string, string)) {
	for kind, words := range map[judge.Kind]string{
		judge.NotInstalled:    "not installed: run `rtly fetch`",
		judge.Changed:         "the installed files were changed: run `rtly fetch`",
		judge.Moved:           "rtly.lock changed since its files were checked",
		judge.NotLocked:       "it is not in rtly.lock: run `rtly lock`",
		judge.OtherVersion:    "MODULE.bazel asks for another version: run `rtly lock`",
		judge.Overridden:      "`rtly override` takes it from a local folder",
		judge.Replaced:        "MODULE.bazel replaces it with other code",
		judge.NotFollowed:     ".rtly holds a link or folder that rtly does not follow",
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
		Got: ownText("fn f()", "Gives *one*.\nTwice.", true),
		Want: fence + "**Your code** · contract stated, not looked up here whether it is proved" +
			"\n\nGives \\*one\\*.\nTwice.",
	}
	out["own without contract"] = HoverState{
		Got: ownText("fn f()", "", false), Want: fence + "**Your code** · no contract",
	}
}

func standingStates(out map[string]HoverState) {
	const (
		listed = " · from Rattlery's package list"
		partly = "○ **Partly proved** · "
	)

	part := &judge.Recheck{Proved: 2, Total: 3}
	all := &judge.Recheck{Proved: 3, Total: 3}
	add := func(state string, got judge.Standing, check *judge.Recheck, confirmed bool,
		want, anchor string,
	) {
		line, at := standingLine(got, check, confirmed)
		out["toml "+state] = HoverState{Got: line + " " + at, Want: want + " " + anchor}
	}
	is := func(proof, recheck, note string) judge.Standing {
		var got judge.Standing

		got.Proof, got.Recheck, got.Note = proof, recheck, note

		return got
	}

	add("confirmed", is(judge.Publisher, judge.Rechecked, ""), nil, true,
		"✓ **Every listed claim proved** · re-checked by Rattlery", "badge-re-checked")
	add("not confirmed", is(judge.Publisher, judge.Rechecked, ""), nil, false,
		"○ **Re-checked by Rattlery** · from its package list, not verified here",
		"badge-re-checked")
	add("tests open", is(judge.Publisher, judge.TestsOpen, ""), nil, true,
		"✓ **Every listed claim proved** · re-checked by Rattlery · "+
			"some tests did not pass on its server", "badge-re-checked")
	add("partial", is(judge.Partly, judge.Partial, ""), nil, true,
		partly+"every listed claim passed Rattlery's re-check", "badge-partial")
	add("partial unconfirmed", is(judge.Partly, judge.Partial, ""), nil, false,
		partly+"every listed claim passed Rattlery's re-check"+listed, "badge-partial")
	add("not all", is(judge.Publisher, judge.NotAll, ""), part, false,
		partly+"Rattlery's re-check proved 2 of 3 claims"+listed, "badge-partial")
	add("not all, counts full", is(judge.Publisher, judge.NotAll, ""), all, false,
		partly+"Rattlery's re-check did not prove all of it"+listed, "badge-partial")
	add("failing", is(judge.Publisher, judge.RecheckFailed, ""), nil, false,
		"⚠ **Fails Rattlery's re-check**"+listed, "badge-re-check-failed")

	for recheck, words := range map[string]string{
		judge.Queued: "re-check queued", judge.Running: "being re-checked now",
		judge.Cannot: "cannot be re-checked", judge.Unchecked: "not re-checked",
	} {
		add(words, is(judge.Publisher, recheck, ""), nil, false,
			"○ **Proved, says its publisher** · "+words+listed, "badge-proved-by-publisher")
	}

	add("import", is(judge.Imported, judge.Unchecked, ""), nil, false,
		"○ **Proved at import** by Rattlery · not re-checked"+listed, "badge-proved-at-import")
	add("partly", is(judge.Partly, judge.Unchecked, ""), nil, false,
		partly+"not re-checked"+listed, "badge-partial")
	add("no proofs", is(judge.NoProofs, judge.Unchecked, ""), nil, false,
		"— **No proofs listed**"+listed, "badge-no-proofs-listed")
	add("failed", is(judge.Failed, judge.Unchecked, ""), nil, false,
		"✗ **Proof failed**"+listed, "badge-failed")
	add("not checked", is(judge.NotSeen, judge.Unchecked, ""), nil, false,
		"? **Not checked**"+listed, "badge-not-checked")
	add("unknown", is(judge.Unknown, judge.Unchecked, ""), nil, false,
		"? **Proof not known**", "")
	add("unsigned", is(judge.Publisher, judge.Rechecked, "old"), nil, true,
		"○ **Re-checked by Rattlery** · from its package list, not verified here"+
			" · by an older check without a signature", "badge-re-checked")
}

func tomlStates(out map[string]HoverState) {
	const (
		unlocked = "**" + stateName + "**\n\n"
		locked   = "**[" + stateName + "](" + statePage + "?v=1.0.0)** 1.0.0\n\n" +
			"? **Proof not known**\n\n"
		means = "\n\n[What this means](https://rattlery.dev/proved)"
		lack  = "Not in rtly.lock · run `rtly lock`\n\n"
	)

	entry := new(config.Entry)
	entry.Name, entry.Range = stateName, "^1.0"
	add := func(state string, one tomlPackage, isLocked bool, want string) {
		facts := new(tomlFacts)
		facts.packages = map[string]tomlPackage{stateName: one}

		if isLocked {
			var row lock.Package

			row.Name, row.Version = stateName, "1.0.0"
			facts.file.Packages = []lock.Package{row}
		}

		out["toml "+state] = HoverState{Got: facts.describe(entry), Want: want}
	}
	with := func(yanked string, versions ...string) tomlPackage {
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

	var project *tomlFacts

	out["toml reading"] = HoverState{
		Got:  project.describe(entry),
		Want: unlocked + "Reading the project · hover again in a moment",
	}
	strange := new(tomlFacts)
	strange.strange = "raw"
	out["toml strange folder"] = HoverState{
		Got: strange.describe(entry),
		Want: unlocked + "? **Proof not known** · " +
			".rtly holds a link or folder that rtly does not follow",
	}

	add("newest", with("", "1.0.0"), true, locked+"newest version"+means)
	add("newer", with("", "1.0.0", "1.1.0"), true, locked+"1.1.0 is newer"+means)
	add("outside the range", with("", "1.0.0", "1.1.0", "2.0.0"), true,
		locked+"1.1.0 is newest in `^1.0`, 2.0.0 outside it"+means)
	add(
		"not offered",
		with("1.1.0", "1.0.0", "1.1.0"),
		true,
		locked+"1.1.0 not offered: yanked"+means,
	)

	kept := with("", "1.0.0")
	kept.licence, kept.saved = "MIT", true
	kept.Read = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	add("licence and saved", kept, true, locked+"newest version · MIT · saved 2026-01-02"+means)

	unread := with("", "1.0.0")
	unread.unread = true
	add("hub did not answer", unread, true, locked+"newer versions not known"+means)

	head := "**[" + stateName + "](" + statePage + ")**\n\n"
	add("unlocked", with("", "1.0.0", "2.0.0"), false,
		head+lack+"1.0.0 is newest in `^1.0`, 2.0.0 outside it")

	gone := with("", "1.0.0")
	gone.Page.Deprecated = &tomlDeprecation{Message: "old", Successor: ""}
	add("unlocked and deprecated", gone, false,
		head+lack+"1.0.0 is newest\n\n"+markdown(gone.Page.Deprecated.words()))
}
