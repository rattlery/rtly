package lsp

import (
	"github.com/rattlery/rtly/internal/constraint"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/judge"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	failing  = "failing its re-check"
	notKnown = "advisories and warnings not known"
)

// why says what speaks against taking a version, or nothing. Only a version that the page and
// the index both list, with every warning read, has nothing against it.
func (p *tomlPackage) why(version string) string {
	fault, indexed := p.Faults[version]

	switch {
	case fault.Why != "":
		return fault.Why
	case !indexed || p.Page == nil || !lock.VersionRE.MatchString(version):
		return notKnown
	}

	listed, found := p.Page.version(version)

	switch {
	case !found:
		return notKnown
	case listed.Yanked:
		return "yanked"
	case judge.StandingOf(listed.Tier, listed.Via, listed.Recheck).Recheck == judge.RecheckFailed:
		return failing
	default:
		return ""
	}
}

// best is the newest version with nothing against it that fits rng. Without a range,
// prereleases are left out.
func (p *tomlPackage) best(rng string) string {
	return p.newest(rng, func(version string) bool { return p.why(version) == "" })
}

func (p *tomlPackage) fits(rng, version string) bool {
	if rng == "" {
		return p.pre || !prerelease(version)
	}

	return constraint.Match(rng, version)
}

func (p *tomlPackage) newest(rng string, wanted func(string) bool) string {
	out := ""

	if p.Page == nil {
		return out
	}

	for _, one := range p.Page.Versions {
		if p.fits(rng, one.Version) && wanted(one.Version) &&
			(out == "" || fetch.Older(out, one.Version)) {
			out = one.Version
		}
	}

	return out
}

// listed is the newest version of the index under rng that is not yanked.
func (p *tomlPackage) listed(rng string) string {
	out := ""

	for version, fault := range p.Faults {
		if !fault.Yanked && (rng == "" || constraint.Match(rng, version)) &&
			(out == "" || fetch.Older(out, version)) {
			out = version
		}
	}

	return out
}

// updates is what rtly update, or rtly add without a version, would lock under rng.
func (f *tomlFacts) updates(name, rng string) string {
	one := f.packages[name]
	out := one.listed(rng)

	row, locked := f.file.Find(name)
	if !locked {
		return out
	}

	if out == "" || !fetch.Older(row.Version, out) {
		return row.Version
	}

	_, pinned := constraint.Pinned(rng)
	asked := f.asks[name].Version

	if !pinned && asked != "" && fetch.Older(out, asked) {
		return asked
	}

	return out
}

// fix is where a project goes from a yanked or advised version, inside rng if it can.
func (f *tomlFacts) fix(name, rng string) string {
	one := f.packages[name]

	row, locked := f.file.Find(name)
	if !locked || !one.Faults[row.Version].Gone {
		return ""
	}

	newer := func(rng string) string {
		found := one.best(rng)
		if found == "" || !fetch.Older(row.Version, found) {
			return ""
		}

		return found
	}

	if inside := newer(rng); inside != "" {
		return inside
	}

	return newer("")
}

// tomlNewer is the newest version inside the range, and a newer one past it.
type tomlNewer struct{ inside, all string }

// offers are the versions newer than the locked one that have nothing against them. Without a
// range every version is inside.
func (f *tomlFacts) offers(name, rng string) tomlNewer {
	var out tomlNewer

	row, locked := f.file.Find(name)
	if !locked {
		return out
	}

	one := f.packages[name]
	newer := func(found string) string {
		if found == "" || !fetch.Older(row.Version, found) {
			return ""
		}

		return found
	}

	if rng == "" {
		out.inside = newer(one.best(""))

		return out
	}

	out.inside = newer(one.best(rng))
	if all := newer(one.best("")); all != out.inside && !constraint.Match(rng, all) {
		out.all = all
	}

	return out
}
