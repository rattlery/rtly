package lsp

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/constraint"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/judge"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	severityWarning = 2
	severityNote    = 3
	kindMissing     = "not installed"
	kindChanged     = "files not verified"
)

type tomlRange struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

type tomlDiagnostic struct {
	CodeDescription *tomlLink `json:"codeDescription,omitempty"`
	Code            string    `json:"code,omitempty"`
	Source          string    `json:"source"`
	Message         string    `json:"message"`
	Range           tomlRange `json:"range"`
	Severity        int       `json:"severity"`
}

type tomlLink struct {
	Href string `json:"href"`
}

type tomlHint struct {
	Label       string   `json:"label"`
	Position    Position `json:"position"`
	PaddingLeft bool     `json:"paddingLeft"`
}

type tomlProblem struct {
	name, kind, text, link string
	severity               int
}

func (t *tomlFeature) span(doc *Document, start, end int) tomlRange {
	encoding := t.server.Encoding()

	return tomlRange{Start: doc.Position(start, encoding), End: doc.Position(end, encoding)}
}

// outside says that the locked version does not fit the range, and no dependency asked for it.
func (f *tomlFacts) outside(name, rng, locked string) bool {
	return rng != "" && !constraint.Match(rng, locked) &&
		(f.asks[name].Version != locked || !constraint.Above(rng, locked))
}

// own lists what is wrong with one package by itself.
func (f *tomlFacts) own(name, rng string) []tomlProblem {
	one := f.packages[name]
	row, locked := f.file.Find(name)

	var out []tomlProblem

	add := func(severity int, kind, text string) {
		out = append(out, tomlProblem{
			name: plain(name), kind: plain(kind), text: plain(text), link: one.link,
			severity: severity,
		})
	}
	installed := func(full string) {
		if node, found := f.graph.Nodes[name]; found && !node.Installed {
			add(severityWarning, kindMissing, full+" is not installed")
		}

		if one.changed == judge.Differs {
			add(severityWarning, kindChanged, full+": "+one.changed)
		}
	}

	if !locked {
		// A name only in the open text may be half typed.
		if slices.Contains(f.cfg.Dependencies, name) {
			add(severityWarning, "not locked", name+" is in rtly.toml and not in rtly.lock")
		}

		return out
	}

	full := name + " " + row.Version

	if f.outside(name, rng, row.Version) {
		add(severityWarning, "lock differs", full+" is outside the range "+rng+" in rtly.toml")
	}

	installed(full)

	for _, notice := range one.Notices {
		add(severityOf(notice), kindOfNotice(notice), full+": "+notice)
	}

	if one.below != "" {
		add(severityWarning, "below min_tier", full+" is "+one.below)
	}

	return out
}

func severityOf(notice string) int {
	if isDispute(notice) || strings.HasPrefix(notice, "deprecated") {
		return severityNote
	}

	return severityWarning
}

// kindOfNotice is its first word, which is short enough for a hint.
func kindOfNotice(notice string) string {
	kind, _, _ := strings.Cut(notice, ":")
	kind, _, _ = strings.Cut(kind, " ")

	return kind
}

// problems are those of a direct dependency and of the packages that only it or others bring in,
// with the chain that does.
func (f *tomlFacts) problems(entry *config.Entry) []tomlProblem {
	return append(f.own(entry.Name, entry.Range), f.broughtIn(entry.Name)...)
}

// broughtIn is worked out once for a dependency, however often the text names it.
func (f *tomlFacts) broughtIn(name string) []tomlProblem {
	if known, found := f.under.Load(name); found {
		out, ok := known.([]tomlProblem)
		if ok {
			return out
		}
	}

	var out []tomlProblem

	under := graph.Graph{Nodes: f.graph.Nodes, Dev: f.graph.Dev, Roots: []string{name}}

	for _, row := range f.file.Packages {
		if row.Name == name || slices.Contains(f.cfg.Dependencies, row.Name) {
			continue
		}

		chains := under.Why(row.Name)
		if len(chains) == 0 {
			continue
		}

		for _, problem := range f.own(row.Name, "") {
			problem.text += " (brought in by " + plain(chains[0]) + ")"
			out = append(out, problem)
		}
	}

	f.under.Store(name, out)

	return out
}

// tomlPlaces gives positions of rising offsets without reading the text again from the start.
type tomlPlaces struct {
	text     string
	encoding Encoding
	offset   int
	at       Position
}

func (t *tomlFeature) places(doc *Document) *tomlPlaces {
	var start Position

	return &tomlPlaces{text: doc.Text, encoding: t.server.Encoding(), offset: 0, at: start}
}

func (p *tomlPlaces) position(offset int) Position {
	if offset < p.offset {
		p.offset, p.at = 0, Position{Line: 0, Character: 0}
	}

	part := Document{URI: "", Path: "", Text: p.text[p.offset:offset], Version: 0}

	step := part.Position(len(part.Text), p.encoding)
	if step.Line == 0 {
		p.at.Character += step.Character
	} else {
		p.at = Position{Line: p.at.Line + step.Line, Character: step.Character}
	}

	p.offset = offset

	return p.at
}

func (p *tomlPlaces) span(start, end int) tomlRange {
	return tomlRange{Start: p.position(start), End: p.position(end)}
}

func (t *tomlFeature) publish(dir string) {
	facts := t.known(dir)
	if facts == nil {
		return
	}

	for _, doc := range t.tomls(dir) {
		list := []tomlDiagnostic{}
		places := t.places(&doc)

		for _, found := range config.IgnoredSettings(doc.Text) {
			list = append(list, tomlDiagnostic{
				CodeDescription: nil, Code: "", Source: DiagnosticName, Message: found.Message,
				Range: places.span(found.Start, found.End), Severity: severityWarning,
			})
		}

		for _, entry := range dependencies(doc.Text) {
			span := places.span(entry.Start, entry.End)

			for _, problem := range facts.problems(&entry) {
				one := tomlDiagnostic{
					CodeDescription: nil,
					Code:            "",
					Source:          DiagnosticName,
					Message:         problem.text,
					Range:           span,
					Severity:        problem.severity,
				}
				if problem.link != "" {
					one.Code, one.CodeDescription = problem.name, &tomlLink{Href: problem.link}
				}

				list = append(list, one)
			}
		}

		t.server.Notify(methodDiagnose, map[string]any{
			uriField: doc.URI, "version": doc.Version, "diagnostics": list,
		})
	}
}

func (t *tomlFeature) clear(path string) {
	t.server.Notify(methodDiagnose, map[string]any{
		uriField: fileURI(path), "diagnostics": []tomlDiagnostic{},
	})
}

func (t *tomlFeature) hints(ctx context.Context, doc *Document, params *tomlParams) any {
	out := []tomlHint{}

	if !t.opened(ctx, doc) {
		return out
	}

	_, facts := t.asked(doc.Path) //nolint:contextcheck // the read outlives the request
	if facts == nil {
		return out
	}

	places := t.places(doc)

	for _, entry := range dependencies(doc.Text) {
		position := places.position(entry.End)
		if position.Line < params.Range.Start.Line || position.Line > params.Range.End.Line {
			continue
		}

		label := facts.label(&entry)
		if label != "" {
			out = append(out, tomlHint{Label: label, Position: position, PaddingLeft: true})
		}
	}

	return out
}

// label is empty when nothing is newer and nothing is wrong.
func (f *tomlFacts) label(entry *config.Entry) string {
	var parts, later []string

	newer := f.offers(entry.Name, entry.Range)
	if newer.inside != "" {
		later = append(later, newer.inside+" available")
	}

	if newer.all != "" {
		later = append(later, newer.all+" outside the range")
	}

	for _, problem := range f.problems(entry) {
		kind := problem.kind
		if problem.name != entry.Name {
			kind += " in a dependency"
		}

		if !slices.Contains(parts, kind) {
			parts = append(parts, kind)
		}
	}

	wrong, offered := strings.Join(parts, ", "), strings.Join(later, ", ")
	switch {
	case wrong == "":
		return offered
	case offered == "":
		return wrong
	}

	// The locked version is named, or the fault would read as that of the newer one.
	row, _ := f.file.Find(entry.Name)

	return row.Version + ": " + wrong + ". " + offered
}

func (t *tomlFeature) hover(ctx context.Context, doc *Document, params *tomlParams) any {
	if !t.opened(ctx, doc) {
		return nil
	}

	offset := doc.Offset(params.Position, t.server.Encoding())

	for _, entry := range dependencies(doc.Text) {
		if offset < entry.Start || offset >= entry.End {
			continue
		}

		dir, facts := t.asked(doc.Path)  //nolint:contextcheck // the read outlives the request
		t.reread(dir, facts, entry.Name) //nolint:contextcheck // it outlives the request too

		return map[string]any{
			"contents": map[string]any{"kind": "markdown", "value": facts.describe(&entry)},
			"range":    t.span(doc, entry.Start, entry.End),
		}
	}

	return nil
}

// reread reads a project again where the installed files of a package changed.
func (t *tomlFeature) reread(dir string, facts *tomlFacts, name string) {
	if facts == nil {
		return
	}

	one := facts.packages[name]
	if one.moved() {
		t.refresh(dir)
	}
}

// describe is the hover on a dependency. A nil receiver is a project not read yet.
func (f *tomlFacts) describe(entry *config.Entry) string {
	head := "**" + markdown(entry.Name) + "**"

	switch {
	case f == nil:
		return head + "\n\nReading the project" + part + "hover again in a moment"
	case f.strange != "":
		var why judge.Cause

		why.Kind = judge.NotFollowed

		return head + "\n\n" + unknownLine(why)
	}

	if row, locked := f.file.Find(entry.Name); locked {
		return strings.Join(f.lockedParts(entry, &row), "\n\n")
	}

	return strings.Join(f.unlockedParts(entry, head), "\n\n")
}

func (f *tomlFacts) lockedParts(entry *config.Entry, row *lock.Package) []string {
	link := f.packages[entry.Name].link
	head := "**" + markdown(entry.Name) + "**"

	if link != "" {
		head = "**[" + entry.Name + "](" + pageURL(link, row.Version) + ")**"
	}

	proof := f.proof(row)
	out := append([]string{head + " " + shownVersion(row.Version)}, proof.lines...)

	if facts := f.facts(entry); facts != "" {
		out = append(out, facts)
	}

	if link != "" {
		out = append(out, meansLink(proof.anchor))
	}

	return out
}

func (f *tomlFacts) unlockedParts(entry *config.Entry, head string) []string {
	one := f.packages[entry.Name]
	if one.link != "" {
		head = "**[" + entry.Name + "](" + one.link + ")**"
	}

	out := []string{head, "Not in rtly.lock" + part + "run `rtly lock`"}

	if facts := f.facts(entry); facts != "" {
		out = append(out, facts)
	}

	// A locked package has its deprecation among its problems.
	if one.Page != nil && one.Page.Deprecated != nil {
		out = append(out, markdown(one.Page.Deprecated.words()))
	}

	return out
}

func (f *tomlFacts) facts(entry *config.Entry) string {
	one := f.packages[entry.Name]
	refused := f.refused(entry.Name)

	var out []string

	if line := f.versionLine(entry, refused.version); line != "" {
		out = append(out, line)
	}

	if refused.version != "" {
		out = append(out, shownVersion(refused.version)+" not offered: "+escaped(refused.why))
	}

	if one.licence != "" {
		out = append(out, markdown(one.licence))
	}

	if one.saved {
		out = append(out, "saved "+one.Read.Format(time.DateOnly))
	}

	return strings.Join(out, part)
}

type refusal struct{ version, why string }

// refused is the newest listed version where it may not be taken, and why.
func (f *tomlFacts) refused(name string) refusal {
	var none refusal

	one := f.packages[name]
	row, _ := f.file.Find(name)
	listed := one.newest("", func(string) bool { return true })

	why := one.why(listed)
	if listed == "" || listed == row.Version || why == "" || why == notKnown {
		return none
	}

	return refusal{version: listed, why: why}
}

func (f *tomlFacts) versionLine(entry *config.Entry, refused string) string {
	one := f.packages[entry.Name]
	newest := one.best("")
	row, locked := f.file.Find(entry.Name)

	switch {
	case (newest == "" && refused == "") || (one.unread && !one.saved):
		return "newer versions not known"
	case locked:
		return f.lockedLine(entry, row.Version, refused)
	case newest == "":
		return ""
	}

	if inside := one.best(entry.Range); inside != "" && inside != newest {
		return rangeLine(inside, entry.Range, newest)
	}

	return shownVersion(newest) + " is newest"
}

func (f *tomlFacts) lockedLine(entry *config.Entry, locked, refused string) string {
	if line := f.newerLine(entry, locked); line != "" {
		return line
	}

	if refused != "" && fetch.Older(locked, refused) {
		return ""
	}

	return "newest version"
}

func rangeLine(inside, rng, outside string) string {
	return shownVersion(inside) + " is newest in " + escaped(rng) + ", " + shownVersion(outside) +
		" outside it"
}

func (f *tomlFacts) newerLine(entry *config.Entry, locked string) string {
	newer := f.offers(entry.Name, entry.Range)

	switch {
	case newer.all != "":
		inside := newer.inside
		if inside == "" {
			inside = locked
		}

		return rangeLine(inside, entry.Range, newer.all)
	case newer.inside != "":
		return shownVersion(newer.inside) + " is newer"
	default:
		return ""
	}
}

// moved says that the installed files are not those that were compared.
func (p *tomlPackage) moved() bool { return p.folder != "" && stampOf(p.folder) != p.stamp }

// proof says what is known of the locked version, only where the code in use is the signed one.
func (f *tomlFacts) proof(row *lock.Package) hoverBlock {
	said := f.verdict(row)

	one := f.packages[row.Name]
	if one.Page == nil {
		return said
	}

	version, _ := one.Page.version(row.Version)
	if version.Disputed == "" {
		return said
	}

	lines := slices.DeleteFunc(said.lines, func(line string) bool {
		return strings.HasPrefix(line, markProved) || strings.HasPrefix(line, markSaid)
	})

	return hoverBlock{
		anchor: anchorDisputed,
		lines:  append([]string{disputedLine(row.Version, version.Disputed)}, lines...),
	}
}

func (f *tomlFacts) verdict(row *lock.Package) hoverBlock {
	unsaid := func(line string) hoverBlock { return hoverBlock{anchor: "", lines: []string{line}} }

	one := f.packages[row.Name]
	if one.signed == nil {
		return unsaid(notKnownHead)
	}

	switch why := one.signed.Why(); {
	case why.Kind != judge.NoCause:
		return unsaid(unknownLine(why))
	case one.Standing == nil:
		return unsaid(notKnownHead)
	}

	var check *judge.Recheck

	if one.Page != nil {
		if version, found := one.Page.version(row.Version); found {
			check = version.Recheck
		}
	}

	said := standingLine(listedVersion{
		check: check, got: one.Standing, confirmed: one.signed.Confirmed(),
	})
	lines := []string{said.text}

	if warning := otherCode(one.signed.Warning()); warning != "" {
		lines = []string{doubtedLine(said.text), warning}
	}

	return hoverBlock{anchor: said.anchor, lines: lines}
}

func (d *tomlDeprecation) words() string {
	line := "Deprecated: " + d.Message
	if d.Successor != "" {
		line += " Use " + lock.Moved(d.Successor) + " instead."
	}

	return line
}

type tomlAction struct {
	Edit    *tomlEdits   `json:"edit,omitempty"`
	Command *tomlCommand `json:"command,omitempty"`
	Title   string       `json:"title"`
	Kind    string       `json:"kind"`
}

type tomlEdits struct {
	Changes map[string][]tomlTextEdit `json:"changes"`
}

type tomlTextEdit struct {
	NewText string    `json:"newText"`
	Range   tomlRange `json:"range"`
}

type tomlCommand struct {
	Title     string        `json:"title"`
	Command   string        `json:"command"`
	Arguments []CommandArgs `json:"arguments"`
}

type tomlFixes struct {
	feature *tomlFeature
	doc     *Document
	entry   *config.Entry
	folder  string
	out     []tomlAction
	saved   bool
}

// run offers a command, only on a saved file, since rtly reads the file on disk.
func (x *tomlFixes) run(title, command string, packages ...string) {
	if !x.saved || slices.ContainsFunc(x.out, func(a tomlAction) bool { return a.Title == title }) {
		return
	}

	var args CommandArgs

	args.Folder, args.Packages = x.folder, packages
	x.out = append(x.out, tomlAction{
		Edit: nil,
		Command: &tomlCommand{
			Title: title, Command: command, Arguments: []CommandArgs{args},
		},
		Title: title,
		Kind:  "quickfix",
	})
}

// widen offers a new range as an edit of the open text.
func (x *tomlFixes) widen(title, version string) {
	written := strings.Trim(x.doc.Text[x.entry.Start:x.entry.End], `"`)
	before, _, _ := strings.Cut(written, "@")

	x.out = append(x.out, tomlAction{
		Edit: &tomlEdits{Changes: map[string][]tomlTextEdit{x.doc.URI: {{
			NewText: `"` + before + "@^" + version + `"`,
			Range:   x.feature.span(x.doc, x.entry.Start, x.entry.End),
		}}}},
		Command: nil,
		Title:   title + ": set the range to ^" + version + ", then save",
		Kind:    "quickfix",
	})
}

// take offers a version by a command that locks exactly it: an update where that gets it, and
// otherwise an add that says it pins the version.
func (x *tomlFixes) take(facts *tomlFacts, title, name, rng, version string) {
	// A saved answer may lack a newer version, which an update would then take. Offline, the
	// update reads the same saved answers, and a pin would narrow the range.
	one := facts.packages[name]
	if (facts.offline || !one.saved && !one.unread) && facts.updates(name, rng) == version {
		x.run(title, CommandUpdate, name)

		return
	}

	x.pin(title, name, version)
}

func (x *tomlFixes) pin(title, name, version string) {
	x.run(title+": pin it in rtly.toml", CommandAdd, name+"@"+version)
}

// add offers a dependency that is not locked. A version with something against it is named.
func (x *tomlFixes) add(facts *tomlFacts) {
	name, rng := x.entry.Name, x.entry.Range
	written := strings.Trim(x.doc.Text[x.entry.Start:x.entry.End], `"`)
	one := facts.packages[name]
	target := facts.updates(name, rng)
	sound := one.best(rng)

	switch {
	case !validName(name):
	case target != "" && one.why(target) == "":
		x.run("Add "+name, CommandAdd, written)
	case sound != "":
		x.pin("Add "+name+" "+sound, name, sound)
	case target != "":
		x.run(plain("Add "+name+" "+target+", "+one.why(target)), CommandAdd, written)
	default:
		x.run("Add "+name+", "+notKnown, CommandAdd, written)
	}
}

func (x *tomlFixes) offer(facts *tomlFacts) {
	name, rng := x.entry.Name, x.entry.Range

	row, locked := facts.file.Find(name)
	if !locked {
		x.add(facts)

		return
	}

	x.moveOff(facts, name, rng)
	x.newer(facts, name, rng)

	if rng != "" && !constraint.Match(rng, row.Version) {
		one := facts.packages[name]
		if held := one.best(rng); held != "" {
			x.take(facts, plain("Lock "+name+" at "+held+", inside "+rng), name, rng, held)
		}
	}

	x.repair(facts, name)
}

// repair fetches files that are missing or changed, and leaves bad versions further down.
func (x *tomlFixes) repair(facts *tomlFacts, name string) {
	for _, problem := range facts.problems(x.entry) {
		if problem.kind == kindMissing || problem.kind == kindChanged {
			x.run("Fetch the packages", CommandFetch)
		}

		if problem.name != name {
			x.moveOff(facts, problem.name, "")
		}
	}
}

func (x *tomlFixes) newer(facts *tomlFacts, name, rng string) {
	newer := facts.offers(name, rng)
	if newer.inside != "" {
		title := "Update " + name + " to " + newer.inside
		if rng != "" {
			title += ", inside the range"
		}

		x.take(facts, title, name, rng, newer.inside)
	}

	if all := newer.all; all != "" {
		if one := facts.packages[name]; (facts.offline || !one.saved) &&
			facts.updates(name, "^"+all) == all {
			x.widen("Take "+name+" "+all, all)
		} else {
			x.pin("Take "+name+" "+all, name, all)
		}
	}
}

// moveOff leaves a version that is withdrawn or has an advisory.
func (x *tomlFixes) moveOff(facts *tomlFacts, name, rng string) {
	fix := facts.fix(name, rng)
	if fix == "" {
		return
	}

	row, _ := facts.file.Find(name)
	x.take(facts, "Move off "+name+" "+row.Version+" to "+fix, name, rng, fix)
}

func (t *tomlFeature) actions(ctx context.Context, doc *Document, params *tomlParams) any {
	if !t.opened(ctx, doc) {
		return []tomlAction{}
	}

	dir, facts := t.asked(doc.Path) //nolint:contextcheck // the read outlives the request
	if facts == nil {
		return []tomlAction{}
	}

	fixes := tomlFixes{
		feature: t,
		doc:     doc,
		entry:   nil,
		folder:  fileURI(dir),
		out:     []tomlAction{},
		saved:   onDisk(filepath.Clean(doc.Path), doc.Text),
	}

	for _, entry := range dependencies(doc.Text) {
		at := t.span(doc, entry.Start, entry.End)
		if at.End.Line < params.Range.Start.Line || at.Start.Line > params.Range.End.Line {
			continue
		}

		fixes.entry = &entry
		fixes.offer(facts)
	}

	return append(fixes.out, t.sorting(doc)...)
}
