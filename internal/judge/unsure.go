package judge

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pkgdir"
)

// Linked is why nothing under .rtly/pkgs counts where a link is in the way.
const Linked = "there is a link or an unreadable folder under .rtly/pkgs, which is not followed"

// Relocked is what Unsure says when rtly.lock no longer has the rows that were checked.
const Relocked = "rtly.lock changed since its files were checked"

type archived struct {
	folder string
	data   []byte
	row    lock.Package
}

// Unsure is the one decision whether the package may be called proved: it says why the code in use
// may differ from the signed version, or nothing. It reads the project again and asks no host.
func (p *Package) Unsure() string { return p.Why().text }

// Why is Unsure with its kind, which is that of the first reason.
func (p *Package) Why() Cause {
	if strange := pkgdir.Strange(p.dir); strange != "" {
		return cause(NotFollowed, strange)
	}

	if pkgdir.AnyLink(p.dir) {
		return cause(NotFollowed, Linked)
	}

	why, _ := redirected(p.dir, &p.row)
	if len(why) > 0 {
		texts := make([]string, 0, len(why))
		for _, one := range why {
			texts = append(texts, one.text)
		}

		first := why[0]
		first.text = strings.Join(texts, "; ")

		return first
	}

	if p.unknown.Kind != NoCause {
		return p.unknown
	}

	return p.changed()
}

// changed holds the rows and files of now against those that were checked.
func (p *Package) changed() Cause {
	file, err := lock.Read(p.dir)
	if err != nil {
		return cause(LockUnreadable, "rtly.lock could not be read: "+err.Error())
	}

	now, found := file.Find(p.row.Name)
	if !found {
		return cause(Moved, Relocked)
	}

	rows, missing := closure(p.dir, file, &now)
	if missing.Kind != NoCause {
		return missing
	}

	if len(rows) != len(p.held) {
		return cause(Moved, Relocked)
	}

	for idx := range rows {
		one := &p.held[idx]
		if !sameRow(&rows[idx], &one.row) ||
			graph.Folder(p.dir, rows[idx].Name, rows[idx].Version) != one.folder {
			return ofDependency(p.row.Name, one.row.Name, cause(Moved, Relocked))
		}

		// By content, since a file written again can keep its size and its time.
		if !fetch.Installed(one.folder, one.data) {
			return ofDependency(p.row.Name, one.row.Name, cause(Changed, Differs))
		}
	}

	var same Cause

	return same
}

func sameRow(now, then *lock.Package) bool {
	return now.Name == then.Name && now.Version == then.Version && now.SHA256 == then.SHA256 &&
		now.Index == then.Index && now.Signed == then.Signed
}

// Matched tells that the installed files were those of rtly.lock when Load compared them.
func (p *Package) Matched() bool { return p.matched }

// compare keeps the signed archive of the package and of each package it depends on.
func (p *Package) compare(ctx context.Context, client *fetch.Client) Cause {
	file, err := lock.Read(p.dir)
	if err != nil {
		return cause(LockUnreadable, "rtly.lock could not be read: "+err.Error())
	}

	rows, missing := closure(p.dir, file, &p.row)

	for idx := range rows {
		data, why := signedArchive(ctx, client, p.dir, &rows[idx])
		if why.Kind == NoCause {
			if unlogged := logged(ctx, client, p.dir, &rows[idx]); unlogged != "" {
				why = cause(ClaimsUnchecked, unlogged)
			}
		}

		if why.Kind != NoCause {
			return ofDependency(p.row.Name, rows[idx].Name, why)
		}

		p.held = append(p.held, archived{
			folder: graph.Folder(p.dir, rows[idx].Name, rows[idx].Version), row: rows[idx],
			data: data,
		})
	}

	return missing
}

// logged says why a row of rtly.lock is not the one in the signed log, or nothing.
func logged(ctx context.Context, client *fetch.Client, dir string, row *lock.Package) string {
	spec, _, err := locked(row.Name, row.Version, row)
	if err == nil {
		spec.Signed = row.Signed
		_, err = client.CheckLog(ctx, dir, &fetch.Want{
			Spec: spec, Version: row.Version, SHA256: strings.TrimPrefix(row.SHA256, "sha256:"),
			Size: -1, Index: row.Index,
		})
	}

	if err != nil {
		return "its row in rtly.lock could not be checked against the signed log: " + err.Error()
	}

	return ""
}

func ofDependency(of, name string, why Cause) Cause {
	if name != of {
		why.Dependency, why.text = name, "of its dependency "+name+": "+why.text
	}

	return why
}

// closure is row and what it depends on by the installed manifests, and names one not locked.
func closure(dir string, file lock.File, row *lock.Package) ([]lock.Package, Cause) {
	var missing Cause

	rows := []lock.Package{*row}

	for i := 0; i < len(rows); i++ {
		deps, _ := graph.ManifestDeps(dir, &rows[i])
		for _, dep := range deps {
			got, found := file.Find(dep.Name)
			if !found {
				missing = Cause{
					Kind: NotLocked, Dependency: dep.Name,
					text: "its dependency " + dep.Name + " is not in rtly.lock: run rtly lock",
				}

				continue
			}

			same := func(one lock.Package) bool { return one.Name == got.Name }
			if !slices.ContainsFunc(rows, same) {
				rows = append(rows, got)
			}
		}
	}

	return rows, missing
}

// Warning says whether the project's settings may make the build use other code than the published
// one. It takes no proof word back, and only counts where Unsure says nothing.
func (p *Package) Warning() OtherCode {
	_, warning := redirected(p.dir, &p.row)

	return warning
}

// redirected says what is known to make Bazel build other code than the locked one, and else what
// may do so.
func redirected(dir string, row *lock.Package) ([]Cause, OtherCode) {
	var unsaid OtherCode

	file, err := lock.Read(dir)
	if err != nil {
		why := cause(LockUnreadable, "rtly.lock could not be read: "+err.Error())

		return []Cause{why}, unsaid
	}

	rows, _ := closure(dir, file, row)
	modules := make([]string, 0, len(rows))
	versions := map[string]string{}

	for i := range file.Packages {
		versions[file.Packages[i].ModuleName()] = file.Packages[i].Version
	}

	var out []Cause

	for i := range rows {
		modules = append(modules, rows[i].ModuleName())

		for _, text := range overridden(dir, rows[i].Name) {
			out = append(out, about(row.Name, rows[i].Name, cause(Overridden, text)))
		}
	}

	found := bazel.Unknown(dir, versions, modules)
	for _, text := range found.Replaced {
		out = append(out, cause(Replaced, text))
	}

	pins, unpinned := pinned(dir, file, rows)
	out = slices.Concat(out, pins, builtHigher(dir, file, rows))

	switch {
	case len(found.Unknown) > 0:
		return out, OtherCode{Unpinned: "", File: ownFile(found.Unknown), May: true}
	default:
		return out, OtherCode{Unpinned: unpinned, File: "", May: unpinned != ""}
	}
}

var ownPlace = regexp.MustCompile(`^(?:line \d+ of )?` +
	`(tools/bazel|\.bazeliskrc|\.bazelversion|\.rtly/rattle|MODULE\.bazel|\.bazelrc)$`)

// ownFile is the first place with a file name of our own list, never text that the project chose.
func ownFile(places []string) string {
	for _, place := range places {
		if match := ownPlace.FindStringSubmatch(place); match != nil {
			return match[1]
		}
	}

	return ""
}

func about(of, name string, why Cause) Cause {
	if name != of {
		why.Dependency = name
	}

	return why
}

// pinned says which of the rows MODULE.bazel pins to another version, and names one it does not pin.
//
//nolint:gocritic // the reasons and the name
func pinned(dir string, file lock.File, rows []lock.Package) ([]Cause, string) {
	if !bazel.IsProject(dir) {
		return nil, ""
	}

	var out []Cause

	unpinned := ""
	anyDirect := slices.ContainsFunc(
		file.Packages,
		func(one lock.Package) bool { return one.Direct },
	)

	for idx := range rows {
		name, version := rows[idx].Name, rows[idx].Version

		switch asked := bazel.Asks(dir, name); {
		case asked != "" && asked != version:
			why := cause(OtherVersion, fmt.Sprintf(
				"MODULE.bazel pins %s to %q, rtly.lock has %s: run rtly lock",
				name,
				asked,
				version,
			))
			out = append(out, about(rows[0].Name, name, why))
		case asked == "" && (rows[idx].Direct || !anyDirect):
			unpinned = name
		default:
		}
	}

	return out, unpinned
}

// builtHigher says which of the rows Bazel builds at a higher version than the locked one.
func builtHigher(dir string, file lock.File, rows []lock.Package) []Cause {
	var out []Cause

	lifted := fetch.BuiltHigher(dir, file)
	for i := range lifted {
		got, ask := &lifted[i].Row, lifted[i].Ask
		if slices.ContainsFunc(rows, func(one lock.Package) bool { return one.Name == got.Name }) {
			why := cause(OtherVersion, fmt.Sprintf(
				"Bazel builds %s %s and not %s from rtly.lock, since %s: run rtly lock.",
				got.Name, ask.Version, got.Version, ask))
			out = append(out, about(rows[0].Name, got.Name, why))
		}
	}

	return out
}
