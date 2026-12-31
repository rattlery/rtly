package lsp

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/judge"
)

const (
	provedURL = "https://rattlery.dev/proved"

	anchorRechecked = "badge-re-checked"
	anchorPartial   = "badge-partial"
	anchorFailing   = "badge-re-check-failed"

	markProved = "✓ "
	markSaid   = "○ "

	notKnownHead = "? **Proof not known**"
	part         = " · "
)

var digits = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*$`)

func shownVersion(version string) string {
	if digits.MatchString(version) {
		return version
	}

	return escaped(version)
}

func pageURL(link, version string) string { return link + "?v=" + url.QueryEscape(version) }

func meansLink(anchor string) string {
	if anchor != "" {
		anchor = "#" + anchor
	}

	return "[What this means](" + provedURL + anchor + ")"
}

func reason(why judge.Cause) string {
	words := map[judge.Kind]string{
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
	}[why.Kind]

	if words != "" && why.Dependency != "" {
		words = "its dependency " + escaped(why.Dependency) + ": " + words
	}

	return words
}

func unknownLine(why judge.Cause) string {
	if words := reason(why); words != "" {
		return notKnownHead + part + words
	}

	return notKnownHead
}

func otherCode(other judge.OtherCode) string {
	const head = "⚠ Your build may use other code: "

	switch {
	case !other.May:
		return ""
	case other.Unpinned != "":
		return head + "MODULE.bazel does not pin " + escaped(other.Unpinned)
	default:
		return head + "this project has settings that can swap a package's code"
	}
}

func doubtedLine(line string) string {
	if rest, ok := strings.CutPrefix(line, markProved); ok {
		return markSaid + rest
	}

	return line
}

func verdict(version string, answer *judge.Answer, requires bool) (string, string) {
	in := shownVersion(version)
	again := func(none string) string {
		if answer.RecheckUnread {
			return "Rattlery's re-check could not be read"
		}

		return none
	}
	holds := ""

	if requires {
		holds = part + "holds if you meet `requires`"
	}

	switch answer.Word {
	case judge.ProvedByRecheck:
		return markProved + "**Proved in " + in + "**" + part + "re-checked by Rattlery" + holds,
			anchorRechecked
	case judge.ProvedByPublisher:
		return markSaid + "**" + in + " proved, says its publisher**" + part +
			again("no re-check by Rattlery confirms it") + holds, "badge-proved-by-publisher"
	case judge.ProvedAtImport:
		return markSaid + "**" + in + " proved at import** by Rattlery" + part +
			again("no re-check confirms it") + holds, "badge-proved-at-import"
	case judge.NotProved:
		return "✗ **Not proved in " + in + "**" + part +
			"the claims do not cover all of this function", "badge-not-proved"
	case judge.NoContract:
		return "— **No contract**" + part + in + " does not say what this function guarantees",
			"what-a-contract-says"
	default:
		return unknownLine(answer.Why), ""
	}
}

func warnings(version string, answer *judge.Answer) ([]string, string) {
	var out []string

	anchor := ""

	if count := answer.Marks.Differs; count > 0 {
		results := strconv.Itoa(count) + " results differ"
		if count == 1 {
			results = "1 result differs"
		}

		out = append(out, "⚠ **"+shownVersion(version)+" fails Rattlery's re-check**"+part+
			results+" from its claims")
		anchor = anchorFailing
	}

	if why := answer.Marks.Disputed; why != "" {
		out = append(out, "⚠ **"+shownVersion(version)+" is disputed:** "+escaped(why))

		if anchor == "" {
			anchor = "badge-disputed"
		}
	}

	if line := otherCode(answer.Other); line != "" {
		out = append(out, line)
	}

	return out, anchor
}

func callText(
	name, version, declaration string,
	requires, linked bool,
	answer *judge.Answer,
) string {
	head := "Several declarations share this name."

	// Cleaned before the fence is sized, or a hidden character could later close it.
	if text := clean(declaration); text != "" {
		head = fenced(text)
	}

	out := []string{head, "---"}

	if answer.Why.Kind == judge.Reading {
		return strings.Join(
			append(out, "? **Reading the proof**"+part+"hover again in a moment"),
			"\n\n",
		)
	}

	line, anchor := verdict(version, answer, requires)
	more, taken := warnings(version, answer)

	if len(more) > 0 {
		line = doubtedLine(line)
	}

	if taken != "" {
		anchor = taken
	}

	if answer.DisputeUnread {
		line += part + "disputes could not be read"
	}

	if answer.AsOf != "" {
		line += part + "saved " + markdown(answer.AsOf)
	}

	link := escaped(name)
	if linked && validName(name) {
		link = "[" + name + "](" + pageURL(siteURL+name, version) + ")" + part + meansLink(anchor)
	}

	return strings.Join(append(append(append(out, line), more...), link), "\n\n")
}

func ownText(code, doc string, stated bool) string {
	head := "**Your code**" + part + "no contract"
	if stated {
		head = "**Your code**" + part + "contract stated, not looked up here whether it is proved"
	}

	out := []string{fenced(clean(code)), "---", head}

	var lines []string
	for line := range strings.SplitSeq(doc, "\n") {
		lines = append(lines, escaped(line))
	}

	if said := strings.TrimSpace(strings.Join(lines, "\n")); said != "" {
		out = append(out, said)
	}

	return strings.Join(out, "\n\n")
}

func standingLine(got judge.Standing, check *judge.Recheck, confirmed bool) (string, string) {
	confirmed = confirmed && got.Note == "" &&
		(judge.AllProved(got.Recheck) || got.Recheck == judge.Partial)
	line, anchor := standingHead(got, check, confirmed)

	if got.Recheck == judge.TestsOpen {
		line += part + "some tests did not pass on its server"
	}

	if !confirmed && !strings.HasPrefix(line, notKnownHead) {
		if !strings.Contains(line, "from its package list") {
			line += part + "from Rattlery's package list"
		}
	}

	if got.Note != "" {
		line += part + "by an older check without a signature"
	}

	return line, anchor
}

func standingHead(got judge.Standing, check *judge.Recheck, confirmed bool) (string, string) {
	const partly = markSaid + "**Partly proved**" + part

	switch {
	case got.Recheck == judge.RecheckFailed:
		return "⚠ **Fails Rattlery's re-check**", anchorFailing
	case judge.AllProved(got.Recheck) && confirmed:
		return markProved + "**Every listed claim proved**" + part + "re-checked by Rattlery",
			anchorRechecked
	case judge.AllProved(got.Recheck):
		return markSaid + "**Re-checked by Rattlery**" + part +
			"from its package list, not verified here", anchorRechecked
	case got.Recheck == judge.Partial:
		return partly + "every listed claim passed Rattlery's re-check", anchorPartial
	case got.Proof == judge.NoProofs:
		return "— **No proofs listed**", "badge-no-proofs-listed"
	case got.Proof == judge.Failed:
		return "✗ **Proof failed**", "badge-failed"
	case got.Recheck == judge.NotAll:
		if check != nil && check.Proved < check.Total {
			return partly + "Rattlery's re-check proved " + strconv.Itoa(check.Proved) + " of " +
				strconv.Itoa(check.Total) + " claims", anchorPartial
		}

		return partly + "Rattlery's re-check did not prove all of it", anchorPartial
	default:
		return unchecked(got)
	}
}

func unchecked(got judge.Standing) (string, string) {
	again, known := map[string]string{
		judge.Queued: "re-check queued", judge.Running: "being re-checked now",
		judge.Cannot: "cannot be re-checked",
	}[got.Recheck]
	if !known {
		again = "not re-checked"
	}

	switch got.Proof {
	case judge.Publisher:
		return markSaid + "**Proved, says its publisher**" + part + again, "badge-proved-by-publisher"
	case judge.Imported:
		return markSaid + "**Proved at import** by Rattlery" + part + again, "badge-proved-at-import"
	case judge.Partly:
		return markSaid + "**Partly proved**" + part + again, anchorPartial
	case judge.NotSeen:
		return "? **Not checked**", "badge-not-checked"
	default:
		return notKnownHead, ""
	}
}
