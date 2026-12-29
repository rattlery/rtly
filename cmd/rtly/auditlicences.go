package main

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

type licenceWarning struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	License string `json:"license"`
}

func noteLicences(deps env, file lock.File) int {
	cfg, err := config.Load(".")
	if err != nil || len(cfg.AllowedLicenses) == 0 {
		return 0
	}

	warnings := []licenceWarning{}

	for _, pkg := range file.Packages {
		licence := graph.License(".", pkg.Name, pkg.Version)
		if licence != "" && licenceAllowed(cfg.AllowedLicenses, licence) {
			continue
		}

		warnings = append(warnings, licenceWarning{pkg.Name, pkg.Version, licence})

		text := "has licence " + licence + ", which allowed_licenses in rtly.toml does not accept"
		if licence == "" {
			text = "has no known licence"

			_, err = os.Stat(graph.Folder(".", pkg.Name, pkg.Version))
			if err != nil {
				text += ", as it is not installed: run rtly fetch"
			}
		}

		say.Printf(deps.stdout, "Warning: %s@%s %s\n", pkg.Name, pkg.Version, text)
	}

	deps.put("license_warnings", warnings)

	return len(warnings)
}

type expression struct {
	allowed []string
	tokens  []string
	next    int
	broken  bool
}

// licenceAllowed reads an SPDX expression, where WITH binds before AND, and AND before OR.
func licenceAllowed(allowed []string, text string) bool {
	spaced := strings.NewReplacer("(", " ( ", ")", " ) ").Replace(text)
	read := &expression{allowed: allowed, tokens: strings.Fields(spaced), next: 0, broken: false}
	covered := read.either()

	return covered && !read.broken && read.next == len(read.tokens)
}

func (e *expression) skip(word string) bool {
	if e.next < len(e.tokens) && e.tokens[e.next] == word {
		e.next++

		return true
	}

	return false
}

func (e *expression) take() string {
	if e.next == len(e.tokens) {
		e.broken = true

		return ""
	}

	e.next++

	return e.tokens[e.next-1]
}

func (e *expression) either() bool {
	covered := e.all()
	for e.skip("OR") {
		covered = e.all() || covered
	}

	return covered
}

func (e *expression) all() bool {
	covered := e.one()
	for e.skip("AND") {
		covered = e.one() && covered
	}

	return covered
}

func (e *expression) one() bool {
	if e.skip("(") {
		covered := e.either()

		return e.skip(")") && covered
	}

	licence := e.take()
	if e.skip("WITH") {
		exception := e.take()

		return slices.Contains(e.allowed, licence+" WITH "+exception) ||
			idAllowed(e.allowed, licence)
	}

	return idAllowed(e.allowed, licence)
}

var versionedLicence = regexp.MustCompile(`^(.+?)-(\d+(?:\.\d+)*)$`)

type licenceRange struct {
	family  string
	version []int
	later   bool
}

func rangeOf(id string) licenceRange {
	base, plus := strings.CutSuffix(id, "+")
	base, later := strings.CutSuffix(base, "-or-later")
	base = strings.TrimSuffix(base, "-only")
	out := licenceRange{family: base, version: nil, later: plus || later}

	if parts := versionedLicence.FindStringSubmatch(base); parts != nil {
		out.family = parts[1]

		for part := range strings.SplitSeq(parts[2], ".") {
			number, _ := strconv.Atoi(part) //nolint:errcheck // the pattern lets digits through
			out.version = append(out.version, number)
		}
	}

	return out
}

func idAllowed(allowed []string, id string) bool {
	want := rangeOf(id)

	return slices.ContainsFunc(allowed, func(entry string) bool {
		if strings.Contains(entry, " WITH ") {
			return false
		}

		have := rangeOf(entry)
		order := slices.Compare(have.version, want.version)

		return have.family == want.family &&
			(order == 0 || order > 0 && want.later || order < 0 && have.later)
	})
}
