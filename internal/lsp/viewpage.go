package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/judge"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	pageUpdate  = "update:"
	pageRecheck = "recheck:"
	reasonShown = 200
	disputeWord = "disputed"
)

var errSaid = errors.New("rtly failed")

type pageInfo struct {
	Deprecated *tomlDeprecation `json:"deprecated"`
	About      string           `json:"description"`
	License    string           `json:"license"`
	Reason     string           `json:"check_reason"` //nolint:tagliatelle // as rtly prints it
	Versions   []tomlVersion    `json:"versions"`
	Proved     int              `json:"check_proved"` //nolint:tagliatelle // as rtly prints it
	Total      int              `json:"check_total"`  //nolint:tagliatelle // as rtly prints it
	Yanked     bool             `json:"yanked"`
}

type pageDocs struct {
	Readme string     `json:"readme"`
	Items  []pageItem `json:"items"`
}

type pageItem struct {
	Name      string   `json:"name"`
	Status    string   `json:"status"`
	Signature string   `json:"signature"`
	Doc       string   `json:"doc"`
	Requires  []string `json:"requires"`
	Ensures   []string `json:"ensures"`
}

// inert keeps a stranger's Markdown from making HTML, a link or an image. An unseen joiner
// ends each of them. A zero-width space would be taken out of the answer before it is sent.
func inert(text string) string {
	const gap = "\xcd\x8f"

	return strings.NewReplacer("<", "<"+gap, "](", "]"+gap+"(", "]:", "]"+gap+":",
		"][", "]"+gap+"[").Replace(clean(text))
}

// printed runs rtly in the project and reads the object it prints.
func (t *tomlFeature) printed(ctx context.Context, dir string, into any, args ...string) error {
	reply, err := t.server.Child.Run(ctx, dir, args...)
	if err != nil {
		return err
	}

	var failed struct {
		Error *Error `json:"error"`
	}

	if json.Unmarshal(reply, &failed) == nil && failed.Error != nil {
		return errors.Join(errSaid, failed.Error)
	}

	err = json.Unmarshal(reply, into)
	if err != nil {
		return errors.Join(errSaid, err)
	}

	return nil
}

func (t *tomlFeature) page(ctx context.Context, ask ViewAsk) (Page, error) {
	dir, facts := t.viewed(ask.URI) //nolint:contextcheck // the read outlives the request

	what, spec := askedPage(ask.Node)
	name, version, _ := strings.Cut(spec, "@")

	if facts == nil {
		t.unread.Store(true)
		// The read may have ended since it was asked for, and then it redraws nothing.
		facts = t.known(dir)
	}

	switch {
	case dir == "" || !validName(name) || !lock.VersionRE.MatchString(version):
		return pageOf("Package", "No package was asked for."), nil
	case facts == nil:
		return pageOf(plain(name), "Reading the project..."), nil
	case !t.server.Can(ask.URI).Trusted:
		return pageOf(
			plain(name),
			"Trust this folder to read package pages."+t.server.howToTrust(),
		), nil
	case what == pageKind(pageUpdate):
		return t.updatePage(ctx, dir, name, version), nil
	case what == pageKind(pageRecheck):
		return t.recheckPage(ctx, dir, ask.URI, spec), nil
	default:
		return t.packagePage(ctx, dir, ask.URI, facts, name, version), nil
	}
}

type pageKind string

// askedPage splits what a page node asks for from the package it names.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func askedPage(node string) (pageKind, string) {
	for _, prefix := range []string{pageUpdate, pageRecheck} {
		if rest, found := strings.CutPrefix(node, prefix); found {
			return pageKind(prefix), rest
		}
	}

	return "", node
}

func (t *tomlFeature) recheckPage(ctx context.Context, dir, uri, spec string) Page {
	title := "Proof of " + plain(spec) + " on this machine"
	if !t.server.Can(uri).Linux {
		return pageOf(title, "Proving needs x86-64 Linux.")
	}

	reply, err := t.server.Child.Run(ctx, dir, "recheck", spec)
	if err != nil {
		return pageOf(title, "It could not run: "+markdown(err.Error()))
	}

	return pageOf(title, "What rtly recheck answered, compared with what was published:\n\n"+
		fenced(clean(string(reply))))
}

func (t *tomlFeature) packagePage(
	ctx context.Context, dir, uri string, facts *tomlFacts, name, version string,
) Page {
	var (
		info    pageInfo
		missing []string
	)

	spec := name + "@" + version

	if t.printed(ctx, dir, &info, "info", spec) != nil {
		missing = append(missing, "the package page")
		info.License = facts.packages[name].licence
	}

	head := []string{"# " + markdown(name+" "+version)}
	if info.About != "" {
		head = append(head, markdown(info.About))
	}

	head = append(head, "[Open on rattlery.dev]("+siteURL+name+")")

	doubts, read := t.doubtsOf(ctx, dir, name, version)
	if !read {
		missing = append(missing, "warnings and disputes")
	}

	text := slices.Concat(head, info.lines(&doubts),
		t.receipt(ctx, dir, facts, name, version))

	var docs, readme pageDocs

	if t.printed(ctx, dir, &docs, "docs", spec) != nil {
		missing = append(missing, "functions and contracts")
	}

	for _, item := range docs.Items {
		doubts.mark(version, &item)
		text = append(text, item.lines()...)
	}

	if t.printed(ctx, dir, &readme, "docs", "--readme", spec) != nil {
		missing = append(missing, "the readme")
	} else if readme.Readme != "" {
		text = append(text, "## Readme", inert(readme.Readme))
	}

	if len(missing) > 0 {
		text = append(text, "Missing, since it could not be read: "+strings.Join(missing, ", ")+".")
	}

	note, asOf := facts.freshness()
	if note != "" {
		text = append(text, note)
	}

	out := pageOf(plain(name), strings.Join(text, "\n\n"),
		t.pageNodes(dir, uri, facts, name, spec, info.Versions, &doubts)...)
	out.AsOf = asOf

	return out
}

type pageDoubts struct {
	faults     map[string]fetch.Fault
	page       *tomlPage
	version    string
	proof      string
	reason     string
	advisories []string
}

func (d *pageDoubts) disputed(version string) bool {
	if d.page == nil {
		return false
	}

	one, _ := d.page.version(version)

	return one.Disputed != ""
}

func (d *pageDoubts) advised(version string) bool {
	fault := d.faults[version]

	return fault.Gone && strings.Contains(fault.Why, "advisory ")
}

func (d *pageDoubts) mark(version string, item *pageItem) {
	if d.disputed(version) && strings.Contains(item.Status, "proved") &&
		!strings.Contains(item.Status, "not proved") {
		item.Status = disputeWord
	}
}

func (t *tomlFeature) doubtsOf(
	ctx context.Context, dir, name, version string,
) (pageDoubts, bool) {
	var out pageDoubts

	client, err := t.connect(dir)
	if err != nil {
		return out, false
	}

	client.Warnings, client.Notes = io.Discard, io.Discard
	page, pageErr := readPage(ctx, client, name)
	faults, faultErr := client.Faults(ctx, name)
	notices, _, noticeErr := client.Notices(ctx, name, version)
	out.page, out.faults = page, faults

	for _, line := range notices {
		if strings.HasPrefix(line, "advisory ") {
			out.advisories = append(out.advisories, line)
		}
	}

	if out.disputed(version) {
		one, _ := page.version(version)
		out.version, out.reason = version, one.Disputed

		if got := standingOf(ctx, client, page, name, version); got != nil {
			out.proof, _ = judge.Status(judge.WithReason(*got, one.counted()), got.Trust)
		}
	}

	read := !slices.ContainsFunc([]error{pageErr, faultErr, noticeErr}, func(err error) bool {
		return err != nil && !errors.Is(err, fetch.ErrRefused)
	})

	return out, read
}

func brief(text string) string {
	runes := []rune(plain(text))
	if len(runes) > reasonShown {
		return escaped(string(runes[:reasonShown])) + "..."
	}

	return escaped(string(runes))
}

func (d *pageDoubts) lines() []string {
	var out []string

	if d.reason != "" {
		out = append(out, disputedLine(d.version, d.reason))
	}

	for _, one := range d.advisories {
		out = append(out, "**This version has an "+brief(one)+"**")
	}

	return out
}

func (p *pageInfo) lines(doubts *pageDoubts) []string {
	var out []string

	if p.License != "" {
		out = append(out, "Licence: "+markdown(p.License))
	}

	out = append(out, doubts.lines()...)

	if p.Yanked {
		out = append(out, "**This version is yanked.**")
	}

	if p.Deprecated != nil {
		out = append(out, markdown(p.Deprecated.words()))
	}

	switch {
	case doubts.proof != "":
		out = append(out, "Proof: "+markdown(doubts.proof))
	case p.Total > 0:
		line := "The hub states that its checker proved " + strconv.Itoa(p.Proved) + " of " +
			strconv.Itoa(p.Total) + " claimed proofs."
		if p.Reason != "" {
			line += " " + markdown(p.Reason)
		}

		out = append(out, line)
	default:
	}

	return out
}

func (i *pageItem) lines() []string {
	code := make([]string, 0, 1+len(i.Requires)+len(i.Ensures))
	code = append(code, i.Signature)

	for _, clause := range i.Requires {
		code = append(code, "  requires "+clause)
	}

	for _, clause := range i.Ensures {
		code = append(code, "  ensures "+clause)
	}

	title := i.Name
	if i.Status != "" {
		title += " (" + i.Status + ")"
	}

	out := []string{
		"### " + markdown(title),
		fenced(clean(strings.Join(code, "\n"))),
	}
	if i.Doc != "" {
		out = append(out, inert(i.Doc))
	}

	return out
}

// pageNodes are the versions to pick from, the proof on this machine and why the package is here.
func (t *tomlFeature) pageNodes(
	dir, uri string, facts *tomlFacts, name, spec string, versions []tomlVersion,
	doubts *pageDoubts,
) []Node {
	var out []Node

	for _, one := range versions {
		if !t.pre() && prerelease(one.Version) {
			continue
		}

		named := CommandArgs{ //nolint:exhaustruct_v5 // the rest is for other commands
			Folder:   fileURI(dir),
			Packages: []string{name + "@" + one.Version},
		}

		var marks []string

		if one.Yanked {
			marks = append(marks, "yanked")
		}

		if doubts.disputed(one.Version) {
			marks = append(marks, disputeWord)
		}

		if doubts.advised(one.Version) {
			marks = append(marks, "advisory")
		}

		out = append(out, row("version "+one.Version, plain(one.Version), strings.Join(marks, ", "),
			serverAct("Use this version and pin it", CommandAdd, named)))
	}

	if t.server.Can(uri).Linux {
		out = append(out, row("prove", "Prove it again on this machine", "",
			openAct("Prove", pageRecheck+spec, uri)))
	}

	for _, chain := range facts.graph.Why(name) {
		out = append(out, row("why "+chain, plain(chain), "why it is here"))
	}

	return out
}

// receipt says whether the signed log holds the locked archive, and the installed files match it.
func (t *tomlFeature) receipt(
	ctx context.Context, dir string, facts *tomlFacts, name, version string,
) []string {
	row, locked := facts.file.Find(name)
	if !locked || row.Version != version {
		return nil
	}

	const head = "## Receipt"

	client, err := t.connect(dir)
	if err != nil {
		return []string{head, "Not checked: " + markdown(err.Error())}
	}

	client.Warnings, client.Notes = io.Discard, io.Discard
	out := []string{head, "Log entry: " + strconv.FormatInt(row.Index, 10)}

	want, err := fetch.ParseSpec(name + "@" + version)
	if err == nil {
		want.Signed = row.Signed
		_, err = client.CheckLog(fetch.LeaveProject(ctx), dir, &fetch.Want{
			Spec: want, Version: version, SHA256: strings.TrimPrefix(row.SHA256, "sha256:"),
			Size: -1, Index: row.Index,
		})
	}

	if err != nil {
		out = append(out, "Signed log and witnesses: not checked, "+markdown(err.Error()))
	} else {
		out = append(out, "The signed, witnessed log holds this archive.")
	}

	if why := judge.Compared(ctx, client, dir, &row); why != "" {
		return append(out, "Installed files: "+markdown(why))
	}

	return append(out, "Installed files: they match the logged archive.")
}
