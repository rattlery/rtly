package judge

import (
	"context"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/calls"
	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pkgdir"
)

var sumRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// The words of Answer.
const (
	ProvedByPublisher = "proved by publisher"
	ProvedByRecheck   = ByRecheck
	ProvedAtImport    = "proved at import"
	NotProved         = calls.Written
	NoContract        = "no contract"
	NotKnown          = calls.Unread
)

// Kind says why nothing is known, for those who word it themselves.
type Kind int

// The kinds of Cause.
const (
	NoCause Kind = iota
	Reading
	NotInstalled
	Changed
	Moved
	NotLocked
	OtherVersion
	Overridden
	Replaced
	NotFollowed
	Uncompared
	ClaimsUnchecked
	LockUnreadable
	DeclaredTwice
	UnclaimedUnread
)

// Cause is why nothing is known. Dependency names the one it is about, "" for the package itself.
type Cause struct {
	Dependency string
	text       string
	Kind       Kind
}

func cause(kind Kind, text string) Cause { return Cause{Dependency: "", text: text, Kind: kind} }

// OtherCode says that settings may make the build use other code. Unpinned names a module that
// MODULE.bazel does not pin, "" where other settings are the reason.
type OtherCode struct {
	Unpinned string
	May      bool
}

// Answer is about the function of the package, never about the code that calls it.
type Answer struct {
	Word   string
	Reason string
	// Doubts are the labels on the version, such as a dispute. They leave the word as it is.
	// AsOf is the day of the saved answers, set only offline.
	AsOf          string
	Doubts        []string
	Marks         fetch.Marks
	Why           Cause
	Other         OtherCode
	RecheckUnread bool
	DisputeUnread bool
}

// Package holds what is known about one locked package, so it is read once and asked often.
type Package struct {
	recheck       map[string]bool
	dir           string
	of            string
	asOf          string
	unknown       Cause
	unread        string
	held          []archived
	claimed       []claims.Property
	doubts        []string
	row           lock.Package
	marks         fetch.Marks
	imported      bool
	matched       bool
	recheckUnread bool
	disputeUnread bool
}

// Load compares the installed files and reads the signed claims and the re-check.
// Load it again when the package's folder, rtly.lock, MODULE.bazel or .rtly/override.bazelrc changes.
func Load(ctx context.Context, client *fetch.Client, dir string, row *lock.Package) Package {
	out := Package{
		of: row.Name + "@" + row.Version, recheck: nil, asOf: "", unknown: Cause{}, unread: "",
		marks: fetch.Marks{}, recheckUnread: false, disputeUnread: false,
		claimed: nil, doubts: nil, imported: false, matched: false, dir: dir, row: *row, held: nil,
	}

	marks, doubtsErr := client.Marked(ctx, row.Name, row.Version)
	out.marks, out.doubts, out.disputeUnread = marks, marks.Lines(), doubtsErr != nil

	if at, saved := client.SavedAt(row.Name); saved && client.Offline {
		out.asOf = at.Format(time.DateOnly)
	}

	if strange := pkgdir.Strange(dir); strange != "" {
		out.unknown = cause(NotFollowed, strange)

		return out
	}

	if pkgdir.AnyLink(dir) {
		out.unknown = cause(NotFollowed, Linked)

		return out
	}

	out.unknown = out.compare(ctx, client)
	if out.unknown.Kind != NoCause {
		return out
	}

	out.matched = true

	err := out.read(ctx, client, dir, row)
	if err != nil {
		out.unknown = cause(ClaimsUnchecked,
			"the claims could not be checked against the signed log: "+err.Error())
	}

	if doubtsErr != nil && out.unread == "" {
		out.unread = "whether it is disputed could not be read: " + doubtsErr.Error()
	}

	return out
}

// overridden says where rtly override makes the build take the package from a folder.
func overridden(dir, name string) []string {
	for _, one := range bazel.Listed(dir) {
		if one.Name == name && !one.Stale {
			return []string{"rtly override is in force: your build takes " + name +
				" from a local folder, not the version in rtly.lock"}
		}
	}

	return nil
}

// Differs is what Unsure says of files that are not those of rtly.lock.
const Differs = "the installed files differ from rtly.lock: run rtly fetch"

// Compared says why the installed files cannot be trusted, or nothing.
func Compared(ctx context.Context, client *fetch.Client, dir string, row *lock.Package) string {
	_, why := signedArchive(ctx, client, dir, row)

	return why.text
}

// signedArchive gives the signed archive of the installed package, or why it cannot be trusted.
//
//nolint:gocritic // the archive and the reason
func signedArchive(
	ctx context.Context, client *fetch.Client, dir string, row *lock.Package,
) ([]byte, Cause) {
	const failed = "the installed files could not be compared with rtly.lock: "

	folder := graph.Folder(dir, row.Name, row.Version)

	_, err := os.Stat(folder)
	if err != nil {
		return nil, cause(NotInstalled, "the package is not installed: run rtly fetch")
	}

	// The sum becomes a path and an address, and a project's author writes it.
	sum := strings.TrimPrefix(row.SHA256, "sha256:")
	if !sumRE.MatchString(sum) {
		return nil, cause(Uncompared, failed+"rtly.lock has no valid sha256 for it")
	}

	data, err := fetch.Download(ctx, client, sum)
	if err != nil {
		return nil, cause(Uncompared, failed+err.Error())
	}

	if !fetch.Installed(folder, data) {
		return nil, cause(Changed, Differs)
	}

	return data, Cause{}
}

// Confirmed says that the checker's signed verdict proves every property the signed claims list.
func (p *Package) Confirmed() bool {
	return len(p.claimed) > 0 && !slices.ContainsFunc(p.claimed, func(one claims.Property) bool {
		return !p.recheck[one.Name]
	})
}

// Proof answers whether one function of the package is proved.
func (p *Package) Proof(item *calls.Function) Answer {
	if item.Package() != p.of {
		return Answer{
			Word: NotKnown, Reason: "the function is not of " + p.of, Why: cause(Moved, ""),
			Doubts: nil, AsOf: "", Marks: fetch.Marks{}, Other: OtherCode{},
			RecheckUnread: false, DisputeUnread: false,
		}
	}

	if why := p.Why(); why.Kind != NoCause {
		return Answer{
			Word: NotKnown, Reason: why.text, Why: why, Doubts: p.doubts, AsOf: p.asOf,
			Marks: p.marks, Other: OtherCode{}, RecheckUnread: p.recheckUnread,
			DisputeUnread: p.disputeUnread,
		}
	}

	out := p.judged(item)
	if p.unread != "" && out.Word != NotKnown {
		out.Reason += "; " + p.unread
	}

	out.Doubts, out.AsOf, out.Marks = p.doubts, p.asOf, p.marks
	out.RecheckUnread, out.DisputeUnread = p.recheckUnread, p.disputeUnread

	if out.Word != NotKnown {
		out.Other = p.Warning()
	}

	return out
}

func (p *Package) read(
	ctx context.Context, client *fetch.Client, dir string, row *lock.Package,
) error {
	spec, res, err := locked(row.Name, row.Version, row)
	if err != nil {
		return err
	}

	got, err := client.VerifiedClaims(ctx, dir, spec, res)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	spec.Signed = row.Signed

	entry, err := client.CheckLog(ctx, dir, &fetch.Want{
		Spec: spec, Version: row.Version, SHA256: strings.TrimPrefix(row.SHA256, "sha256:"),
		Size: -1, Index: row.Index,
	})
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	p.claimed, p.imported = got.Properties, entry.Imported()

	p.recheck, err = client.ProvedByRecheck(ctx, dir, spec, res)
	if err != nil {
		p.unread, p.recheckUnread = "the re-check could not be read: "+err.Error(), true
	}

	return nil
}

func (p *Package) judged(item *calls.Function) Answer {
	said := func(word, reason string) Answer {
		return Answer{
			Word: word, Reason: reason, Why: Cause{}, Doubts: nil, AsOf: "", Marks: fetch.Marks{},
			Other: OtherCode{}, RecheckUnread: false, DisputeUnread: false,
		}
	}
	unknown := func(kind Kind, reason string) Answer {
		out := said(NotKnown, reason)
		out.Why = cause(kind, "")

		return out
	}

	switch contractOf(item, withVerdict(p.claimed, p.recheck, true)) {
	case calls.Missing:
		return said(NoContract, "the package's function states no contract")
	case calls.Unread:
		return unknown(DeclaredTwice, "the file declares this name more than once, "+
			"so a claim may mean another function")
	case calls.Written:
		if p.unread != "" {
			return unknown(
				UnclaimedUnread,
				"the publisher does not claim it as proved, and "+p.unread,
			)
		}

		return said(NotProved, "the claims do not prove all of the package's function")
	default:
	}

	return said(p.provedBy(item))
}

// provedBy says who proved a function that counts as proved.
//
//nolint:gocritic,revive // the word and its reason
func (p *Package) provedBy(item *calls.Function) (string, string) {
	switch {
	case contractOf(item, p.claimed) != calls.Proved ||
		contractOf(item, withVerdict(p.claimed, p.recheck, false)) == calls.Proved:
		return ProvedByRecheck, "Rattlery's checker proved the package's function again"
	case p.imported:
		return ProvedAtImport, "the import proved the package's function" + p.notAgain()
	default:
		return ProvedByPublisher,
			"the publisher's signed claims list the package's function as proved" + p.notAgain()
	}
}

// notAgain says that no verdict of the checker counts, unless it could not be read at all.
func (p *Package) notAgain() string {
	if p.unread != "" {
		return ""
	}

	return "; no re-check by Rattlery counts for it"
}

func contractOf(item *calls.Function, claimed []claims.Property) string {
	one := calls.Used{Name: "", Version: "", Functions: []calls.Function{*item}, Unlisted: false}
	one.Judge(claimed)

	return one.Functions[0].Contract
}

// withVerdict marks what the verdict proves. Without keep, nothing else stays proved.
func withVerdict(claimed []claims.Property, proved map[string]bool, keep bool) []claims.Property {
	out := slices.Clone(claimed)
	for idx := range out {
		switch {
		case proved[out[idx].Name]:
			out[idx].Status = diff.StatusProved
		case !keep:
			out[idx].Status = diff.StatusAssumed
		default:
		}
	}

	return out
}
