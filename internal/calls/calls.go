// Package calls finds which functions of the locked packages a project's own code calls.
package calls

import (
	"cmp"
	"fmt"
	"io/fs"
	"maps"
	"slices"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/diff"
)

type Package struct {
	Files   fs.FS
	Name    string
	Version string
}

// The contract of a function: Written is one that the package does not claim as proved.
const (
	Proved  = "proved"
	Written = "not proved"
	Missing = "none"
	Unread  = "not known"
)

type Function struct {
	of       string
	Name     string `json:"function"`
	Contract string `json:"contract"`
	First    string `json:"first"`
	covers   string
	// Declaration is the function as its package writes it, empty when several could be meant.
	Declaration string `json:"-"`
	Calls       int    `json:"calls"`
	// Rechecked marks a contract that only the re-check proves.
	Rechecked bool `json:"-"`
	// shared marks a name that the file declares more than once, so a claim may mean another.
	shared    bool
	written   bool
	claimable bool
	Requires  bool `json:"-"`
}

// Package is the package and version that declares the function, as name@version.
func (f *Function) Package() string { return f.of }

// Open is a use of a package that could not be resolved to one function.
type Open struct {
	Name  string `json:"name"`
	First string `json:"first"`
	Uses  int    `json:"uses"`
}

type Used struct {
	Name      string     `json:"name"`
	Version   string     `json:"version"`
	Functions []Function `json:"functions"`
	Unlisted  bool       `json:"-"`
}

type Found struct {
	Used []Used
	Open []Open
	// Uses holds every call that Used counts, by file and place.
	Uses []Use
	// Lost counts the uses in Open. Methods counts all method calls, and Similar those with the
	// name of a dependency's method.
	Lost    int
	Methods int
	Similar int
}

func Scan(project fs.FS, pkgs []Package) (Found, error) {
	return (*Memo)(nil).Scan(project, pkgs)
}

// Scan is Scan for a project that is read again and again. It is not safe for two at once.
func (m *Memo) Scan(project fs.FS, pkgs []Package) (Found, error) {
	if m != nil {
		m.next = map[sourceKey]*source{}
		defer func() { m.last = m.next }()
	}

	own, err := crates(project, nil, m)
	if err != nil {
		return Found{}, fmt.Errorf("read the project: %w", err)
	}

	loaded := slices.Clone(own)

	for idx := range pkgs {
		more, readErr := crates(pkgs[idx].Files, &pkgs[idx], m)
		if readErr != nil {
			return Found{}, fmt.Errorf("read %s: %w", pkgs[idx].Name, readErr)
		}

		loaded = append(loaded, more...)
	}

	tally := &counter{
		universe: newUniverse(loaded), rows: map[string]*Function{}, owners: map[string]*Package{},
		found: Found{Used: nil, Open: nil, Uses: nil, Lost: 0, Methods: 0, Similar: 0},
		open:  map[string]int{}, memo: map[asked]found{}, counted: "",
	}

	for _, item := range own {
		tally.universe.open(item)
	}

	tally.named(own)

	for _, made := range inOrder(own) {
		tally.scan(made)
	}

	tally.outside(own)

	return tally.result(), nil
}

func newUniverse(loaded []*crate) *universe {
	out := &universe{
		byName: map[string][]*crate{}, offered: map[string]bool{}, provided: map[string]bool{},
		steps: 0,
	}

	for _, fits := range []func(*crate) bool{sources, tests, written} {
		for _, item := range loaded {
			if fits(item) && (!item.made || out.byName[item.name] == nil) {
				out.byName[item.name] = append(out.byName[item.name], item)
			}
		}
	}

	return out
}

// named opens every package that the project's words name, before any method is counted.
func (u *universe) named(own []*crate) {
	for _, item := range own {
		for _, unit := range item.sources {
			for _, one := range unit.tokens {
				if one.kind != word {
					continue
				}

				for _, meant := range u.byName[one.text] {
					u.open(meant)
				}
			}
		}
	}
}

func sources(item *crate) bool { return !item.test && !item.made }

func tests(item *crate) bool { return item.test && !item.made }

func written(item *crate) bool { return item.made }

// inOrder lists the project's functions by file, and those of a file in two crates once.
func inOrder(own []*crate) []*function {
	var out []*function

	for _, item := range own {
		if !item.test {
			out = append(out, item.funcs...)
		}
	}

	slices.SortStableFunc(out, func(left, right *function) int {
		return cmp.Or(
			cmp.Compare(left.source.file, right.source.file),
			cmp.Compare(left.body.from, right.body.from),
		)
	})

	return slices.CompactFunc(out, func(left, right *function) bool {
		return left.body.end > 0 && left.body == right.body && left.source.file == right.source.file
	})
}

func (u *universe) link(item *crate) {
	for _, block := range item.impls {
		u.steps = 0
		got := u.resolve(block.scope, nil, block.owner.path, map[step]bool{})
		block.owner.typ = got.typ

		for _, made := range block.funcs {
			if got.typ != nil {
				got.typ.methods[made.name] = append(got.typ.methods[made.name], made)
			}
		}
	}

	for _, made := range item.funcs {
		if item.pkg == nil || made.owner == nil {
			continue
		}

		if made.method {
			u.offered[made.name] = true
		}

		if made.owner.typ != nil && made.owner.typ.trait {
			u.provided[made.name] = true
		}
	}
}

func (c *counter) result() Found {
	byPackage := map[string]*Used{}

	for _, key := range slices.Sorted(maps.Keys(c.rows)) {
		pkg := c.owners[key]
		if byPackage[pkg.Name] == nil {
			byPackage[pkg.Name] = &Used{
				Name: pkg.Name, Version: pkg.Version, Functions: nil, Unlisted: false,
			}
		}

		byPackage[pkg.Name].Functions = append(byPackage[pkg.Name].Functions, *c.rows[key])
	}

	for _, name := range slices.Sorted(maps.Keys(byPackage)) {
		c.found.Used = append(c.found.Used, *byPackage[name])
	}

	sortUses(c.found.Uses)

	return c.found
}

// Judge fills in the contracts from a package's claims and puts the proved functions last.
func (u *Used) Judge(claimed []claims.Property) {
	proved, open := map[string]bool{}, map[string]bool{}

	for idx := range claimed {
		covers := plain(claimed[idx].Covers)
		if claimed[idx].Status == diff.StatusProved {
			proved[covers] = true
		} else {
			open[covers] = true
		}
	}

	for idx := range u.Functions {
		item := &u.Functions[idx]
		item.Contract = item.contract(proved[item.covers], open[item.covers])
	}

	slices.SortStableFunc(u.Functions, func(left, right Function) int {
		return cmp.Compare(rank(left.Contract), rank(right.Contract))
	})
}

// contract judges a function by what is claimed under the name it covers.
func (f *Function) contract(proved, open bool) string {
	switch {
	case !f.written:
		return Missing
	case proved && f.shared:
		return Unread
	case proved && !open && f.claimable:
		return Proved
	default:
		return Written
	}
}

func rank(contract string) int {
	return slices.Index([]string{Missing, Written, Unread, Proved}, contract)
}

//nolint:gocritic,revive // nonamedreturns forbids the names it asks for
func (u *Used) Count() (int, int) {
	proved, others := 0, 0

	for _, item := range u.Functions {
		if item.Contract == Proved {
			proved += item.Calls
		} else {
			others += item.Calls
		}
	}

	return proved, others
}
