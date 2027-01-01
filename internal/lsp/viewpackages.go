package lsp

import (
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/constraint"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/judge"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	viewPackages      = "packages"
	viewPage          = "page"
	commandOpenPage   = "rattlery.openPage"
	commandAddPackage = "rattlery.addPackage"
	refreshPackages   = "view:packages"
	iconProved        = "pass-filled"
	iconPartly        = "pass"
	iconUnchecked     = "circle-large-outline"
	iconUnknown       = "question"
	iconFailed        = "error"
	iconYanked        = "circle-slash"
	// kindFailing is how a notice of a failed re-check begins.
	kindFailing  = "failing"
	nodeAll      = "all"
	nodeLicences = "licences"
	nodeReport   = "report"
)

func registerPackages(server *Server) {
	server.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job:      Packages,
		Commands: map[string]Handler{commandWhy: server.why, commandOutdated: server.outdated},
	})

	if server.toml == nil {
		return
	}

	server.Register(Feature{
		Job: Packages, Langs: []string{langToml}, Lenses: server.toml.lenses,
		Views: map[string]func(context.Context, ViewAsk) (Page, error){
			viewPackages: server.toml.tree, viewPage: server.toml.page,
		},
		Hover: nil, Complete: nil, Actions: nil, Hints: nil, Changed: nil,
		Requests: nil, Commands: nil,
	})
}

// viewed gives the project of the asked folder, and no facts while it is first being read.
func (t *tomlFeature) viewed(uri string) (string, *tomlFacts) {
	root, ok := t.server.viewFolder(uri)
	if !ok {
		return "", nil
	}

	t.shown.Store(true)

	dir, facts := t.asked(filepath.Join(root, "rtly.toml"))
	if facts == nil {
		t.refresh(dir)
	}

	return dir, facts
}

func (t *tomlFeature) tree(_ context.Context, ask ViewAsk) (Page, error) {
	dir, facts := t.viewed(ask.URI) //nolint:contextcheck // the read outlives the request

	switch {
	case dir == "":
		return pageOf("Packages", "Open a folder with an rtly.toml."), nil
	case facts == nil:
		return pageOf("Packages", "Reading the project..."), nil
	case facts.strange != "":
		return pageOf("Packages", markdown("Nothing is read, since "+facts.strange)), nil
	}

	here := CommandArgs{ //nolint:exhaustruct_v5 // the rest is for other commands
		Folder: fileURI(dir),
	}
	note, asOf := facts.freshness()
	out := pageOf("Packages", note)
	out.AsOf = asOf

	switch ask.Node {
	case "":
		out.Nodes = facts.top(here, ask.URI)
	case nodeLicences:
		out.Nodes = facts.licences(here, ask.URI)
	case nodeReport:
		out.Nodes = facts.report()
	default:
		path := strings.Fields(ask.Node)
		for _, name := range facts.graph.Nodes[path[len(path)-1]].Deps {
			if !slices.Contains(path, name) {
				out.Nodes = append(out.Nodes, facts.node(ask.Node+" "+name, name, here, ask.URI))
			}
		}
	}

	return out, nil
}

// freshness says what is saved or missing, and the date of the oldest saved answer.
//
//nolint:cyclop,gocritic,revive // one case per kind of answer, and nonamedreturns forbids names
func (f *tomlFacts) freshness() (string, string) {
	var (
		oldest string
		unread int
	)

	for _, one := range f.packages { //nolint:gocritic // a map holds no pointer to take
		switch {
		case one.saved:
			read := one.Read.Format("2006-01-02 15:04")
			if oldest == "" || read < oldest {
				oldest = read
			}
		case one.unread || (f.offline && one.Page == nil):
			unread++
		default:
		}
	}

	var lines []string

	if f.offline {
		lines = append(lines, "Offline.")
	}

	if oldest != "" {
		lines = append(lines, "Saved answers are shown.")
	}

	if unread > 0 {
		lines = append(lines, "Missing for some packages: versions, warnings and proof state.")
	}

	return strings.Join(lines, " "), oldest
}

func (f *tomlFacts) top(here CommandArgs, uri string) []Node {
	var out []Node

	for _, name := range f.graph.Roots {
		out = append(out, f.node(name, name, here, uri))
	}

	acts := []Act{{Title: "Add a package", Command: commandAddPackage, Ask: "", Args: nil}}
	if within, some := f.compatible(here); some {
		acts = append(acts, serverAct("Update all within their ranges", CommandUpdate, within))
	}

	all := row(nodeAll, "All packages", "", append(acts,
		serverAct("Update all to the latest versions", CommandUpdate, latest(here)),
		serverAct("Fetch", CommandFetch, here),
		serverAct("Verify", CommandVerify, here))...)
	licences := row(nodeLicences, "Licences", "")
	licences.More = true
	report := row(nodeReport, "Yanked, deprecated and vulnerable", "")
	report.More = true

	return append(out, all, licences, report)
}

// breaks says that a dependency without a range would take a new major version, or below 1.0 a
// new minor one, or that what it would take is not known.
func (f *tomlFacts) breaks(name string) bool {
	row, locked := f.file.Find(name)
	if !locked || f.cfg.Ranges[name] != "" {
		return false
	}

	next := f.updates(name, "")

	return f.packages[name].Page == nil ||
		next != row.Version && !constraint.Match("^"+row.Version, next)
}

// compatible is the update that stays within every range. Where a dependency has none, it names
// those that are safe to update, since rtly update takes such a one to its newest version.
func (f *tomlFacts) compatible(here CommandArgs) (CommandArgs, bool) {
	var (
		safe []string
		open bool
	)

	for _, row := range f.file.Packages {
		switch {
		case !row.Direct:
		case f.cfg.Ranges[row.Name] != "":
			safe = append(safe, row.Name)
		default:
			open = true

			if !f.breaks(row.Name) && f.updates(row.Name, "") != row.Version {
				safe = append(safe, row.Name)
			}
		}
	}

	if open {
		here.Packages = safe
	}

	return here, !open || len(safe) > 0
}

// updateAct updates one package, and says so where that may break the code.
func (f *tomlFacts) updateAct(name string, args CommandArgs) Act {
	if f.breaks(name) {
		return serverAct("Update to the newest version, which may break your code",
			CommandUpdate, latest(args))
	}

	return serverAct("Update", CommandUpdate, args)
}

func latest(args CommandArgs) CommandArgs {
	args.Latest = true

	return args
}

func serverAct(title, command string, args CommandArgs) Act {
	return Act{Title: title, Command: command, Ask: "", Args: encoded(args)}
}

func openAct(title, node, uri string) Act {
	return Act{
		Title: title, Command: commandOpenPage, Ask: "",
		Args: encoded(ViewAsk{Position: nil, ID: viewPage, URI: uri, Node: node}),
	}
}

func encoded(value any) json.RawMessage {
	data, err := json.Marshal(value)
	if err != nil {
		return nil
	}

	return data
}

// node is one package of the tree, under the path of names in id.
func (f *tomlFacts) node(path, name string, here CommandArgs, uri string) Node {
	entry, locked := f.file.Find(name)
	if !locked {
		return row(path, plain(name), "not locked")
	}

	one := f.packages[name]
	marks := f.marks(name)
	detail := append(make([]string, 0, 1+len(marks)), entry.Version)

	detail = append(detail, marks...)

	named := here
	named.Packages = []string{name}
	acts := []Act{
		openAct("Open the package page", name+"@"+entry.Version, uri),
		f.updateAct(name, named),
	}

	if slices.Contains(f.cfg.Dependencies, name) {
		acts = append(acts, serverAct("Remove", CommandRemove, named))
	}

	out := row(path, plain(name), strings.Join(detail, ", "), acts...)
	words, icon := f.state(&entry)
	out.Icon = icon
	out.More = len(f.graph.Nodes[name].Deps) > 0

	why := []string{"Proof: " + words}
	if one.licence != "" {
		why = append(why, "Licence: "+plain(one.licence))
	}

	why = append(why, "Why it is here:")
	for _, chain := range f.graph.Why(name) {
		why = append(why, plain(chain))
	}

	out.Tip = strings.Join(why, "\n")

	return out
}

// state is that of the locked version in words and as an icon, only where the code in use
// is the signed one.
//
//nolint:gocritic,revive // nonamedreturns forbids the names they ask for
func (f *tomlFacts) state(entry *lock.Package) (string, string) {
	one := f.packages[entry.Name]
	yanked := one.yanked(entry.Version)

	if one.signed == nil || one.signed.Unsure() != "" || one.Standing == nil {
		if yanked {
			return "proof not known, yanked", iconYanked
		}

		return "proof not known", iconUnknown
	}

	got := *one.Standing
	if one.Page != nil {
		if version, found := one.Page.version(entry.Version); found {
			got = judge.WithReason(got, version.counted())
		}
	}

	status, _ := judge.Status(got, got.Trust)

	switch {
	case yanked:
		return status + ", yanked", iconYanked
	default:
		return status, proofIcon(got)
	}
}

func proofIcon(got judge.Standing) string {
	switch {
	case got.Proof == judge.NotAsked:
		return iconUnknown
	case got.Recheck == judge.RecheckFailed:
		return iconFailed
	case judge.AllProved(got.Recheck) && got.Note == "":
		return iconProved
	case judge.AllProved(got.Recheck), got.Recheck == judge.Partial,
		strings.HasPrefix(got.Recheck, judge.NotAll):
		return iconPartly
	default:
		return iconUnchecked
	}
}

// marks are the short words on one package's line.
func (f *tomlFacts) marks(name string) []string {
	var out []string

	for _, problem := range f.own(name, f.cfg.Ranges[name]) {
		if !slices.Contains(out, problem.kind) {
			out = append(out, problem.kind)
		}
	}

	entry, _ := f.file.Find(name)
	one := f.packages[name]

	if one.yanked(entry.Version) && !slices.Contains(out, codeYanked) {
		out = append(out, codeYanked)
	}

	if one.failed(entry.Version) && !slices.Contains(out, kindFailing) {
		out = append(out, "re-check failed")
	}

	if asked := f.askedVersions(name); len(asked) > 1 {
		out = append(out, "asked at "+plain(strings.Join(asked, " and ")))
	}

	if newer := f.offers(name, f.cfg.Ranges[name]); newer.inside != "" {
		out = append(out, newer.inside+" available")
	} else if newer.all != "" {
		out = append(out, newer.all+" outside the range")
	}

	return out
}

// askedVersions are the versions of one package that the installed manifests ask for.
func (f *tomlFacts) askedVersions(name string) []string {
	found := map[string]bool{}

	for idx := range f.file.Packages {
		deps, _ := graph.ManifestDeps(f.dir, &f.file.Packages[idx])
		for _, dep := range deps {
			if dep.Name == name && dep.Version != "" {
				found[dep.Version] = true
			}
		}
	}

	return slices.Sorted(maps.Keys(found))
}

func (f *tomlFacts) licences(here CommandArgs, uri string) []Node {
	groups := map[string][]Node{}

	for _, entry := range f.file.Packages {
		licence := plain(f.packages[entry.Name].licence)
		if licence == "" && !f.linked {
			licence = plain(graph.License(f.dir, entry.Name, entry.Version))
		}

		if licence == "" {
			licence = "Licence not known"
		}

		node := f.node(nodeLicences+" "+entry.Name, entry.Name, here, uri)
		node.More = false
		groups[licence] = append(groups[licence], node)
	}

	out := make([]Node, 0, len(groups))

	for _, licence := range slices.Sorted(maps.Keys(groups)) {
		group := row(licence, licence, "")
		group.Children = groups[licence]
		out = append(out, group)
	}

	return out
}

func (f *tomlFacts) report() []Node {
	out := make([]Node, 0, len(f.file.Packages))

	for _, entry := range f.file.Packages {
		for at, problem := range f.own(entry.Name, "") {
			id := entry.Name + " " + problem.kind + " " + strconv.Itoa(at)
			out = append(out, row(id, problem.text, ""))
		}
	}

	for name, mark := range f.doubted() {
		said := slices.ContainsFunc(f.own(name, ""), func(one tomlProblem) bool {
			return one.kind == codeYanked || one.kind == kindFailing
		})
		if !said && mark.Code != codePartial && mark.Code != codeAdvisory {
			out = append(out, row(mark.Message, mark.Message, ""))
		}
	}

	slices.SortFunc(out, func(a, b Node) int { return strings.Compare(a.Label, b.Label) })

	if len(out) == 0 {
		out = append(out, row("none", "Nothing reported for the locked versions", ""))
	}

	return out
}
