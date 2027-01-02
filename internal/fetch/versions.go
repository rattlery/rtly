package fetch

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/constraint"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
	"golang.org/x/mod/semver"
)

type Ask struct {
	Name    string
	At      string
	Version string
}

func (a Ask) String() string {
	if a.Name == "" {
		return "you ask for " + a.Version
	}

	return a.Name + "@" + a.At + " asks for " + a.Version
}

type tree struct {
	client *Client
	asks   map[string][]Ask
	ranges map[string]string
	kept   map[string]bool
	picked map[string]Result
	dir    string
	root   string
	order  []string
	file   lock.File
}

// Older orders versions as Bazel does, so 2.0.0-rc.1 is newer than 1.0.0.
func Older(left, right string) bool { return semver.Compare("v"+left, "v"+right) < 0 }

func HighestAsk(dir string, file lock.File, name string) Ask {
	return HighestAsks(dir, file)[name]
}

func HighestAsks(dir string, file lock.File) map[string]Ask {
	best := map[string]Ask{}

	for _, row := range file.Packages {
		deps, _ := graph.ManifestDeps(dir, &row)
		for _, dep := range deps {
			have, found := best[dep.Name]
			if !found || Older(have.Version, dep.Version) {
				best[dep.Name] = Ask{Name: row.Name, At: row.Version, Version: dep.Version}
			}
		}
	}

	return best
}

func Mixed(dir string, file lock.File) bool {
	return slices.ContainsFunc(file.Packages, func(row lock.Package) bool {
		deps, _ := graph.ManifestDeps(dir, &row)

		return slices.ContainsFunc(deps, func(dep graph.Dep) bool {
			got, found := file.Find(dep.Name)

			return found && got.Version != dep.Version
		})
	})
}

func AllInstalled(dir string, file lock.File) bool {
	return !slices.ContainsFunc(file.Packages, func(row lock.Package) bool {
		_, ok := graph.ManifestDeps(dir, &row)

		return !ok
	})
}

func (c *Client) InstallLocked(ctx context.Context, dir string, file lock.File) error {
	// Only what gets installed is checked, and only that needs the key list.
	missing := slices.DeleteFunc(slices.Clone(file.Packages), func(row lock.Package) bool {
		_, ok := graph.ManifestDeps(dir, &row)

		return ok
	})
	c.WarmKeys(ctx, LockSpecs(missing))

	for _, row := range file.Packages {
		_, ok := graph.ManifestDeps(dir, &row)
		if ok {
			continue
		}

		got, err := c.install(ctx, dir, row.Name+"@"+row.Version)
		if err != nil {
			return err
		}

		if _, off := c.OffLog(ctx, dir, &row); off {
			continue
		}

		c.sayMoved(ctx, dir, file, &got.Package)
	}

	return nil
}

type Lifted struct {
	Ask Ask
	Row lock.Package
}

func BuiltHigher(dir string, file lock.File) []Lifted {
	if !bazel.IsProject(dir) {
		return nil
	}

	var out []Lifted

	asks := HighestAsks(dir, file)

	for _, row := range file.Packages {
		ask := asks[row.Name]
		if ask.Version != "" && Older(row.Version, ask.Version) &&
			!bazel.Held(dir, row.Name, row.Version) {
			out = append(out, Lifted{Ask: ask, Row: row})
		}
	}

	return out
}

func (c *Client) newTree(dir string, file lock.File, root *Result) (*tree, error) {
	cfg, err := config.Load(dir)
	if err != nil {
		return nil, Fail(ErrUsage, err.Error())
	}

	maps.Copy(cfg.Ranges, c.Asked)

	old, found := file.Find(root.Name)
	leaving := root.Name

	if found && old.Version == root.Version {
		leaving = ""
	}

	kept, err := graph.KeptWithout(dir, leaving)
	if err != nil {
		return nil, fmt.Errorf("lock: %w", err)
	}

	out := &tree{
		client: c,
		asks:   map[string][]Ask{},
		ranges: cfg.Ranges,
		kept:   kept,
		picked: map[string]Result{root.Name: *root},
		dir:    dir,
		root:   root.Name,
		order:  []string{root.Name},
		file:   file,
	}

	for _, row := range file.Packages {
		if row.Name == root.Name || !kept[row.Name] {
			continue
		}

		deps, _ := graph.ManifestDeps(dir, &row)
		for _, dep := range deps {
			out.ask(&row, dep)
		}
	}

	return out, nil
}

func (t *tree) ask(parent *lock.Package, dep graph.Dep) {
	t.asks[dep.Name] = append(
		t.asks[dep.Name], Ask{Name: parent.Name, At: parent.Version, Version: dep.Version},
	)
}

func (t *tree) run(ctx context.Context) error {
	_, err := t.settle(ctx, t.root)
	if err != nil {
		return err
	}

	queue := []string{t.root}

	for len(queue) > 0 {
		parent := t.picked[queue[0]].Package
		queue = queue[1:]

		deps, _ := graph.ManifestDeps(t.dir, &parent)
		t.client.WarmKeys(ctx, depSpecs(deps))

		for _, dep := range deps {
			path := parent.Name + "@" + parent.Version + " -> " + dep.Name + "@" + dep.Version
			if dep.Version == "" {
				return Fail(ErrRefused, path+": a dependency must name its version")
			}

			t.ask(&parent, dep)

			moved, err := t.settle(ctx, dep.Name)
			if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}

			if moved {
				queue = append(queue, dep.Name)
			}
		}
	}

	return nil
}

// depSpecs leaves out a name that does not parse, which settling it then says.
func depSpecs(deps []graph.Dep) []Spec {
	specs := make([]Spec, 0, len(deps))

	for _, dep := range deps {
		spec, err := ParseSpec(dep.Name)
		if err == nil {
			specs = append(specs, spec)
		}
	}

	return specs
}

func (t *tree) settle(ctx context.Context, name string) (bool, error) {
	version := t.pick(name)

	have, found := t.picked[name]
	if found && !Older(have.Version, version) {
		return false, nil
	}

	res, err := t.client.install(ctx, t.dir, name+"@"+version)
	if err != nil {
		return false, err
	}

	if !found {
		t.order = append(t.order, name)
	}

	res.Direct = have.Direct
	t.picked[name] = res

	return true, nil
}

func (t *tree) pick(name string) string {
	held, pinned := constraint.Pinned(t.ranges[name])
	if pinned && name == t.root {
		return t.picked[name].Version
	}

	if pinned {
		return held
	}

	best := t.highest(name)

	row, found := t.file.Find(name)
	if found && name != t.root && Older(best, row.Version) {
		return row.Version
	}

	return best
}

func (t *tree) highest(name string) string {
	best := ""

	for _, want := range t.asks[name] {
		if best == "" || Older(best, want.Version) {
			best = want.Version
		}
	}

	return best
}

func (t *tree) results() []Result {
	out := make([]Result, 0, len(t.order))
	for _, name := range t.order {
		out = append(out, t.picked[name])
	}

	return out
}

func serves(version, asked string) bool {
	order := semver.Compare("v"+version, "v"+asked)

	return order == 0 || order > 0 && constraint.Match("^"+asked, version)
}

func (t *tree) warn(got *lock.Package) {
	losers := t.unmet(got)
	if len(losers) == 0 {
		return
	}

	count := "two"
	if len(losers) > 1 {
		count = "different"
	}

	t.client.notef(
		"Warning: %s is needed in %s versions: %s and %s. rtly takes %s.",
		got.Name, count, strings.Join(losers, ", "), t.winner(got), got.Version,
	)
}

func (t *tree) unmet(got *lock.Package) []string {
	var out []string

	old, _ := t.file.Find(got.Name)
	same := old.Version == got.Version

	for _, want := range t.asks[got.Name] {
		settled := same && t.locked(want)
		if !settled && t.live(want) && !serves(got.Version, want.Version) &&
			!slices.Contains(out, want.String()) {
			out = append(out, want.String())
		}
	}

	_, typed := t.client.Asked[got.Name]
	rng := t.ranges[got.Name]

	if (!same || typed) && outside(rng, got.Version) {
		out = append(out, Ask{Name: "", At: "", Version: rng}.String())
	}

	return out
}

func outside(rng, version string) bool {
	_, pinned := constraint.Pinned(rng)

	return rng != "" && !pinned && !constraint.Match(rng, version)
}

func (t *tree) locked(want Ask) bool {
	row, found := t.file.Find(want.Name)

	return found && row.Version == want.At
}

func (t *tree) live(want Ask) bool {
	if res, walked := t.picked[want.Name]; walked {
		return res.Version == want.At
	}

	return true
}

func (t *tree) winner(got *lock.Package) string {
	if _, pinned := constraint.Pinned(t.ranges[got.Name]); pinned {
		return "you pin it to " + got.Version
	}

	for _, want := range t.asks[got.Name] {
		if t.live(want) && want.Version == got.Version {
			return want.String()
		}
	}

	if got.Name == t.root {
		return Ask{Name: "", At: "", Version: got.Version}.String()
	}

	if row, _ := t.file.Find(got.Name); row.Version == got.Version {
		return "rtly.lock has " + got.Version
	}

	for _, want := range t.asks[got.Name] {
		if want.Version == got.Version {
			return want.String()
		}
	}

	return "rtly found " + got.Version
}
