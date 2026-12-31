package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rattlery/core/tier"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/doctor"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/judge"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pkgdir"
	"golang.org/x/sync/errgroup"
)

const (
	siteURL = "https://rattlery.dev/packages/"
	// reuseFor is how long a full answer is taken again, so that saving asks the hub little.
	reuseFor = 10 * time.Minute
	hubReads = 4
)

// tomlFacts is what was last read of one project. Requests are answered from it alone.
type tomlFacts struct {
	when     time.Time
	asks     map[string]fetch.Ask
	packages map[string]tomlPackage
	under    sync.Map
	dir      string
	strange  string
	graph    graph.Graph
	file     lock.File
	cfg      config.Config
	linked   bool
	offline  bool
	// pre says that pre-releases are offered too.
	pre bool
}

//nolint:govet // the embedded answers go first, as embeddedstructfieldcheck asks
type tomlPackage struct {
	tomlKept

	asked, link, licence, below, changed string
	// folder holds the installed files, and stamp is how they were when they were compared.
	folder, stamp string
	saved, unread bool
	pre           bool
	signed        *judge.Package
	sum           string
}

type tomlPage struct {
	Deprecated *tomlDeprecation `json:"deprecated"`
	License    string           `json:"license"`
	Versions   []tomlVersion    `json:"versions"`
}

type tomlDeprecation struct {
	Message   string `json:"message"`
	Successor string `json:"successor"`
}

type tomlVersion struct {
	Recheck  *judge.Recheck `json:"recheck"`
	Version  string         `json:"version"`
	Tier     string         `json:"tier"`
	Via      string         `json:"via"`
	Disputed string         `json:"disputed"`
	Yanked   bool           `json:"yanked"`
}

func (v *tomlVersion) counted() *judge.Recheck {
	return judge.Counting(v.Tier, v.Via, v.Disputed, v.Recheck)
}

func (p *tomlPage) version(want string) (tomlVersion, bool) {
	index := slices.IndexFunc(p.Versions, func(one tomlVersion) bool { return one.Version == want })
	if index < 0 {
		return tomlVersion{
			Recheck: nil, Version: "", Tier: "", Via: "", Disputed: "", Yanked: false,
		}, false
	}

	return p.Versions[index], true
}

// tomlKept is what is saved of one package, so a later session can answer with its date.
type tomlKept struct {
	// down is why the page could not be read just now, and is never saved.
	down     string
	Read     time.Time              `json:"read"`
	Page     *tomlPage              `json:"page"`
	Standing *judge.Standing        `json:"standing"`
	Faults   map[string]fetch.Fault `json:"faults"`
	Notices  []string               `json:"notices"`
}

// add takes from a partial read what speaks against a version, and versions not saved before.
func (k *tomlKept) add(faults map[string]fetch.Fault) {
	if k.Faults == nil {
		k.Faults = map[string]fetch.Fault{}
	}

	for version, fault := range faults {
		if _, known := k.Faults[version]; !known && fault.Why == "" {
			fault.Why = notKnown
		}

		if fault.Why != "" {
			k.Faults[version] = fault
		}
	}
}

// gather reads the project's files, then asks of each package. A full answer of a short while
// ago is taken again.
func (t *tomlFeature) gather(ctx context.Context, dir string, before *tomlFacts) *tomlFacts {
	facts := new(tomlFacts)
	facts.dir, facts.when = dir, time.Now()
	facts.packages = map[string]tomlPackage{}
	facts.pre = t.pre()

	facts.strange = pkgdir.Strange(dir)
	if facts.strange != "" {
		return facts
	}

	// A file that does not read, such as a half-typed one, leaves its part empty.
	facts.cfg, _ = config.Load(dir) //nolint:errcheck // see above
	facts.file, _ = lock.Read(dir)  //nolint:errcheck // see above
	// Both read the installed manifests.
	facts.linked = pkgdir.AnyLink(dir)
	if !facts.linked {
		facts.graph, _ = graph.Load(dir) //nolint:errcheck // see above
		facts.asks = fetch.HighestAsks(dir, facts.file)
	}

	client, err := t.connect(dir)
	if err != nil {
		return facts
	}

	client.Warnings, client.Notes, client.Reuse = io.Discard, io.Discard, true
	facts.offline = client.Offline

	names := facts.askedOf()
	sorted := slices.Sorted(maps.Keys(names))
	found := make([]tomlPackage, len(sorted))

	var group errgroup.Group

	group.SetLimit(hubReads)

	for index, name := range sorted {
		group.Go(func() error {
			defer t.server.rescue(nil)

			t.reads <- struct{}{}
			defer func() { <-t.reads }()

			found[index] = gatherOne(ctx, client, dir, facts, before, name, names[name])

			return nil
		})
	}

	_ = group.Wait() //nolint:errcheck // a failed read is kept as not known

	for at, name := range sorted {
		facts.packages[name] = found[at]
	}

	return facts
}

// askedOf has the packages the hub is asked about, each with its locked version: those that
// rtly.toml names and those that are installed. A long lock file asks nothing by itself.
func (f *tomlFacts) askedOf() map[string]string {
	names := map[string]string{}
	for _, name := range f.cfg.Dependencies {
		names[name] = ""
	}

	for idx := range f.file.Packages {
		row := &f.file.Packages[idx]

		_, named := names[row.Name]
		if !named && !f.linked {
			_, err := os.Stat(graph.Folder(f.dir, row.Name, row.Version))
			named = err == nil
		}

		if named {
			names[row.Name] = row.Version
		}
	}

	return names
}

func gatherOne(
	ctx context.Context, client *fetch.Client, dir string, facts, before *tomlFacts,
	name, locked string,
) tomlPackage {
	var one tomlPackage

	if !validName(name) {
		return one
	}

	if strings.TrimRight(client.HubURL, "/") == doctor.DefaultAPI {
		one.link = siteURL + name
	}

	one.asked = locked + " " + facts.cfg.Ranges[name]
	one.pre = facts.pre

	if old, ok := before.fresh(name, one.asked); ok && before.offline == facts.offline {
		one.tomlKept = old
	} else {
		one.tomlKept, one.saved, one.unread = ask(ctx, client, name, locked)
	}

	if one.Page != nil {
		one.licence = one.Page.License
	}

	if locked == "" {
		return one
	}

	if one.licence == "" && !facts.linked {
		one.licence = graph.License(dir, name, locked)
	}

	one.below = belowFloor(facts, &one, locked)

	one.compareFiles(ctx, client, dir, facts, before, name, locked)

	return one
}

// compareFiles sets what the installed files and the signed claims tell of the locked version.
func (p *tomlPackage) compareFiles(
	ctx context.Context, client *fetch.Client, dir string, facts, before *tomlFacts,
	name, locked string,
) {
	row, _ := facts.file.Find(name)

	if !facts.linked {
		folder := graph.Folder(dir, name, locked)

		_, err := os.Stat(folder)
		if err == nil {
			p.folder, p.stamp = folder, stampOf(folder)
		}
	}

	if p.folder != "" {
		p.changed = judge.Compared(ctx, client, dir, &row)
	}

	p.sum = row.SHA256

	p.signed = before.signedFor(name, p)
	if p.signed == nil {
		signed := judge.Load(fetch.LeaveProject(ctx), client, dir, &row)
		p.signed = &signed
	}
}

// signedFor is what an earlier reading established of the same installed version, which Unsure
// still checks against the files of now. A nil receiver has none.
func (f *tomlFacts) signedFor(name string, now *tomlPackage) *judge.Package {
	if f == nil {
		return nil
	}

	old := f.packages[name]

	same := old.asked == now.asked && old.sum == now.sum && old.stamp == now.stamp
	if !same || time.Since(f.when) > reuseFor || old.signed == nil || !old.signed.Matched() {
		return nil
	}

	// Its files are checked again, but rows that are no longer those it checked need a new one.
	if strings.Contains(old.signed.Unsure(), judge.Relocked) {
		return nil
	}

	return old.signed
}

// fresh is an earlier answer that still stands for the same question. A nil receiver has none.
func (f *tomlFacts) fresh(name, asked string) (tomlKept, bool) {
	var none tomlKept

	if f == nil {
		return none, false
	}

	old, found := f.packages[name]
	if !found || old.asked != asked || old.saved || old.unread || time.Since(old.Read) > reuseFor {
		return none, false
	}

	return old.tomlKept, true
}

// ask gives what the hub says of a package, whether that is a saved answer, and whether the hub
// left part of it unsaid. A part left unsaid never takes away what was saved.
//
//nolint:revive // the answer and its two marks
func ask(ctx context.Context, client *fetch.Client, name, locked string) (tomlKept, bool, bool) {
	path := "/lsp/read/" + name + "@" + locked

	var before tomlKept

	body, found := client.LastAnswer(path)
	found = found && json.Unmarshal(body, &before) == nil
	now, unread := readHub(ctx, client, name, locked)

	switch {
	case found && client.Offline:
		return before, true, false
	case found && unread:
		before.down = now.down
		before.add(now.Faults)
		before.Notices = slices.Compact(slices.Sorted(slices.Values(
			append(before.Notices, now.Notices...))))

		return before, true, true
	case unread:
		return now, false, true
	case client.Offline:
		return now, false, false
	}

	body, err := json.Marshal(now)
	if err == nil {
		client.SaveAnswer(path, body)
	}

	return now, false, false
}

// readHub is one read of a package, and whether part of it could not be read.
func readHub(ctx context.Context, client *fetch.Client, name, locked string) (tomlKept, bool) {
	var (
		now       tomlKept
		noticeErr error
	)

	page, pageErr := readPage(ctx, client, name)
	faults, faultErr := client.Faults(ctx, name)
	now.Read, now.Page, now.Faults = time.Now(), page, faults

	if locked != "" {
		now.Notices, _, noticeErr = client.Notices(ctx, name, locked)
		now.Standing = standingOf(ctx, client, page, name, locked)
	}

	unread := slices.ContainsFunc([]error{pageErr, faultErr, noticeErr}, func(err error) bool {
		return err != nil && !errors.Is(err, fetch.ErrRefused)
	})

	if unread && pageErr != nil && !errors.Is(pageErr, fetch.ErrRefused) {
		now.down = pageErr.Error()
	}

	// Without every warning no version counts as sound.
	if unread && faultErr != nil {
		now.Faults = nil
	}

	return now, unread
}

// standingOf is what the page shows of the locked version, or nil when it does not list it.
func standingOf(
	ctx context.Context, client *fetch.Client, page *tomlPage, name, locked string,
) *judge.Standing {
	if page == nil {
		return nil
	}

	version, found := page.version(locked)
	if !found {
		return nil
	}

	got := judge.StandingOf(version.Tier, version.Via, version.counted())
	judge.Enforce(ctx, client, name, locked, &got)

	return &got
}

func readPage(ctx context.Context, client *fetch.Client, name string) (*tomlPage, error) {
	body, err := client.Package(ctx, name)
	if err != nil {
		return nil, err //nolint:wrapcheck // only tested for its kind
	}

	page := new(tomlPage)

	err = json.Unmarshal(body, page)
	if err != nil {
		return nil, err //nolint:wrapcheck // only tested for its kind
	}

	return page, nil
}

// belowFloor says that the locked version is below the project's min_tier, or nothing.
func belowFloor(facts *tomlFacts, one *tomlPackage, locked string) string {
	floor, known := tier.Parse(facts.cfg.MinTier)
	if !known || one.Page == nil {
		return ""
	}

	version, found := one.Page.version(locked)
	if !found {
		return ""
	}

	check := version.Recheck
	unsigned := one.Standing != nil && one.Standing.Note != ""
	disputed := slices.ContainsFunc(one.Notices, isDispute)

	have, err := tier.Of(tier.Facts{
		Kind: kindOf(version.Via),
		Rechecked: !unsigned && check != nil && check.Status == judge.RecheckDone &&
			check.Proved >= check.Total,
		Disputed: disputed,
	})
	if err != nil || have.Meets(floor) {
		return ""
	}

	return "tier " + string(have) + ", below min_tier " + facts.cfg.MinTier + " in rtly.toml"
}

func kindOf(via string) tier.Kind {
	switch via {
	case judge.ViaImport:
		return tier.KindImport
	case judge.ViaCI:
		return tier.KindCI
	default:
		return tier.KindLogin
	}
}

func isDispute(line string) bool { return strings.HasPrefix(line, "disputed") }
