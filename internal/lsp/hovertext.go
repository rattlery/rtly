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
	anchorDisputed  = "badge-disputed"
	anchorFailing   = "badge-re-check-failed"

	markProved = "✓ "
	markSaid   = "○ "

	notKnownHead = "? **Proof not known**"
	part         = " · "
)

var digits = regexp.MustCompile(`^\d+(\.\d+)*$`)

type hoverLine struct{ text, anchor string }

type hoverBlock struct {
	anchor string
	lines  []string
}

type ownFunction struct {
	code, doc string
	stated    bool
}

type listedVersion struct {
	check     *judge.Recheck
	got       *judge.Standing
	confirmed bool
}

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
		judge.NotFollowed:     "the project holds a link or file that rtly does not follow",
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
	case other.File != "":
		return head + other.File + " can swap a package's code"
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

func verdict(found *called, answer *judge.Answer) hoverLine {
	shown := shownVersion(found.use.Version)
	again := func(none string) string {
		if answer.RecheckUnread {
			return "Rattlery's re-check could not be read"
		}

		return none
	}
	holds := ""

	if found.item.Requires {
		holds = part + "holds if you meet `requires`"
	}

	switch answer.Word {
	case judge.ProvedByRecheck:
		return hoverLine{
			markProved + "**Proved in " + shown + "**" + part + "re-checked by Rattlery" + holds,
			anchorRechecked,
		}
	case judge.ProvedByPublisher:
		return hoverLine{
			markSaid + "**" + shown + " proved, says its publisher**" + part +
				again("no re-check by Rattlery confirms it") + holds,
			"badge-proved-by-publisher",
		}
	case judge.ProvedAtImport:
		return hoverLine{
			markSaid + "**" + shown + " proved at import** by Rattlery" + part +
				again("no re-check confirms it") + holds,
			"badge-proved-at-import",
		}
	case judge.NotProved:
		return hoverLine{
			"✗ **Not proved in " + shown + "**" + part +
				"the claims do not cover all of this function",
			"badge-not-proved",
		}
	case judge.NoContract:
		return hoverLine{
			"— **No contract**" + part + shown + " does not say what this function guarantees",
			"what-a-contract-says",
		}
	default:
		return hoverLine{unknownLine(answer.Why), ""}
	}
}

func warnings(version string, answer *judge.Answer) hoverBlock {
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

	if line := otherCode(answer.Other); line != "" {
		out = append(out, line)
	}

	return hoverBlock{anchor: anchor, lines: out}
}

func disputedLine(version, why string) string {
	line := "⚠ **" + shownVersion(version) + " is disputed"
	if text := brief(why); text != "" {
		return line + ":** " + text
	}

	return line + "**"
}

func callLines(found *called, answer *judge.Answer) hoverBlock {
	version := found.use.Version
	said, more := verdict(found, answer), warnings(version, answer)

	if why := answer.Marks.Disputed; why != "" {
		if answer.Word == judge.NotKnown {
			more.lines = append([]string{said.text}, more.lines...)
		}

		said, more.anchor = hoverLine{disputedLine(version, why), anchorDisputed}, ""
	}

	if len(more.lines) > 0 {
		said.text = doubtedLine(said.text)
	}

	if more.anchor != "" {
		said.anchor = more.anchor
	}

	if answer.DisputeUnread {
		said.text += part + "disputes could not be read"
	}

	if answer.AsOf != "" {
		said.text += part + "saved " + markdown(answer.AsOf)
	}

	return hoverBlock{anchor: said.anchor, lines: append([]string{said.text}, more.lines...)}
}

func hoverText(found *called, answer *judge.Answer) string {
	name, version := found.use.Package, found.use.Version
	head := "Several declarations share this name."

	// Cleaned before the fence is sized, or a hidden character could later close it.
	if text := clean(found.item.Declaration); text != "" {
		head = fenced(text)
	}

	out := []string{head, "---"}

	if answer.Why.Kind == judge.Reading {
		return strings.Join(
			append(out, "? **Reading the proof**"+part+"hover again in a moment"),
			"\n\n",
		)
	}

	said := callLines(found, answer)
	link, means := escaped(name), meansLink(said.anchor)

	if found.linked && validName(name) {
		link = "[" + name + "](" + pageURL(siteURL+name, version) + ")" + part + means
	}

	return strings.Join(append(append(out, said.lines...), link), "\n\n")
}

func ownText(own ownFunction) string {
	head := "**Your code**" + part + "no contract"
	if own.stated {
		head = "**Your code**" + part + "contract stated, not looked up here whether it is proved"
	}

	out := []string{fenced(clean(own.code)), "---", head}

	var lines []string
	for line := range strings.SplitSeq(own.doc, "\n") {
		lines = append(lines, escaped(line))
	}

	if said := strings.TrimSpace(strings.Join(lines, "\n")); said != "" {
		out = append(out, said)
	}

	return strings.Join(out, "\n\n")
}

func standingLine(shown listedVersion) hoverLine {
	got := shown.got
	shown.confirmed = shown.confirmed && got.Note == "" &&
		(judge.AllProved(got.Recheck) || got.Recheck == judge.Partial)
	head := standingHead(shown)
	line := head.text

	if got.Recheck == judge.TestsOpen {
		line += part + "some tests did not pass on its server"
	}

	if !shown.confirmed && !strings.HasPrefix(line, notKnownHead) {
		if !strings.Contains(line, "from its package list") {
			line += part + "from Rattlery's package list"
		}
	}

	if got.Note != "" {
		line += part + "by an older check without a signature"
	}

	return hoverLine{line, head.anchor}
}

func standingHead(shown listedVersion) hoverLine {
	got, check := shown.got, shown.check

	const partly = markSaid + "**Partly proved**" + part

	switch {
	case got.Recheck == judge.RecheckFailed:
		return hoverLine{"⚠ **Fails Rattlery's re-check**", anchorFailing}
	case judge.AllProved(got.Recheck) && shown.confirmed:
		return hoverLine{
			markProved + "**Every listed claim proved**" + part + "re-checked by Rattlery",
			anchorRechecked,
		}
	case judge.AllProved(got.Recheck):
		return hoverLine{
			markSaid + "**Re-checked by Rattlery**" + part + "from its package list, not verified here",
			anchorRechecked,
		}
	case got.Recheck == judge.Partial:
		return hoverLine{partly + "every listed claim passed Rattlery's re-check", anchorPartial}
	case got.Proof == judge.NoProofs:
		return hoverLine{"— **No proofs listed**", "badge-no-proofs-listed"}
	case got.Proof == judge.Failed:
		return hoverLine{"✗ **Proof failed**", "badge-failed"}
	case got.Recheck == judge.NotAll:
		return hoverLine{partly + notAll(check), anchorPartial}
	default:
		return unchecked(got)
	}
}

func notAll(check *judge.Recheck) string {
	if check != nil && check.Proved < check.Total {
		return "Rattlery's re-check proved " + strconv.Itoa(check.Proved) + " of " +
			strconv.Itoa(check.Total) + " claims"
	}

	return "Rattlery's re-check did not prove all of it"
}

func unchecked(got *judge.Standing) hoverLine {
	again, known := map[string]string{
		judge.Queued: "re-check queued", judge.Running: "being re-checked now",
		judge.Cannot: "cannot be re-checked",
	}[got.Recheck]
	if !known {
		again = "not re-checked"
	}

	switch got.Proof {
	case judge.Publisher:
		return hoverLine{
			markSaid + "**Proved, says its publisher**" + part + again,
			"badge-proved-by-publisher",
		}
	case judge.Imported:
		return hoverLine{
			markSaid + "**Proved at import** by Rattlery" + part + again,
			"badge-proved-at-import",
		}
	case judge.Partly:
		return hoverLine{markSaid + "**Partly proved**" + part + again, anchorPartial}
	case judge.NotSeen:
		return hoverLine{"? **Not checked**", "badge-not-checked"}
	default:
		return hoverLine{notKnownHead, ""}
	}
}
