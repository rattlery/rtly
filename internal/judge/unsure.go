package judge

import (
	"context"
	"fmt"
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
func (p *Package) Unsure() string {
	if strange := pkgdir.Strange(p.dir); strange != "" {
		return strange
	}

	if pkgdir.AnyLink(p.dir) {
		return Linked
	}

	why, _ := redirected(p.dir, &p.row)
	if len(why) > 0 {
		return strings.Join(why, "; ")
	}

	if p.unknown != "" {
		return p.unknown
	}

	return p.changed()
}

// changed holds the rows and files of now against those that were checked.
func (p *Package) changed() string {
	file, err := lock.Read(p.dir)
	if err != nil {
		return "rtly.lock could not be read: " + err.Error()
	}

	now, found := file.Find(p.row.Name)
	if !found {
		return Relocked
	}

	rows, missing := closure(p.dir, file, &now)
	if missing != "" {
		return missing
	}

	if len(rows) != len(p.held) {
		return Relocked
	}

	for idx := range rows {
		one := &p.held[idx]
		if !sameRow(&rows[idx], &one.row) ||
			graph.Folder(p.dir, rows[idx].Name, rows[idx].Version) != one.folder {
			return ofDependency(p.row.Name, one.row.Name, Relocked)
		}

		// By content, since a file written again can keep its size and its time.
		if !fetch.Installed(one.folder, one.data) {
			return ofDependency(p.row.Name, one.row.Name, Differs)
		}
	}

	return ""
}

func sameRow(now, then *lock.Package) bool {
	return now.Name == then.Name && now.Version == then.Version && now.SHA256 == then.SHA256 &&
		now.Index == then.Index && now.Signed == then.Signed
}

// Matched tells that the installed files were those of rtly.lock when Load compared them.
func (p *Package) Matched() bool { return p.matched }

// compare keeps the signed archive of the package and of each package it depends on.
func (p *Package) compare(ctx context.Context, client *fetch.Client) string {
	file, err := lock.Read(p.dir)
	if err != nil {
		return "rtly.lock could not be read: " + err.Error()
	}

	rows, missing := closure(p.dir, file, &p.row)

	for idx := range rows {
		data, why := signedArchive(ctx, client, p.dir, &rows[idx])
		if why == "" {
			why = logged(ctx, client, p.dir, &rows[idx])
		}

		if why != "" {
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

func ofDependency(of, name, why string) string {
	if name == of {
		return why
	}

	return "of its dependency " + name + ": " + why
}

// closure is row and what it depends on by the installed manifests, and names one not locked.
//
//nolint:gocritic // the rows and the reason
func closure(dir string, file lock.File, row *lock.Package) ([]lock.Package, string) {
	rows, missing := []lock.Package{*row}, ""

	for i := 0; i < len(rows); i++ {
		deps, _ := graph.ManifestDeps(dir, &rows[i])
		for _, dep := range deps {
			got, found := file.Find(dep.Name)
			if !found {
				missing = "its dependency " + dep.Name + " is not in rtly.lock: run rtly lock"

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

// Warning says that the project's settings may make the build use other code than the published
// one, or nothing. It takes no proof word back, and only counts where Unsure says nothing.
func (p *Package) Warning() string {
	_, warning := redirected(p.dir, &p.row)

	return warning
}

// redirected says what is known to make Bazel build other code than the locked one, and else what
// may do so.
//
//nolint:gocritic // the reasons and the warning
func redirected(dir string, row *lock.Package) ([]string, string) {
	const other = ", so your build may use other code."

	file, err := lock.Read(dir)
	if err != nil {
		return []string{"rtly.lock could not be read: " + err.Error()}, ""
	}

	rows, _ := closure(dir, file, row)
	modules := make([]string, 0, len(rows))
	versions := map[string]string{}

	for i := range file.Packages {
		versions[file.Packages[i].ModuleName()] = file.Packages[i].Version
	}

	var out []string

	for i := range rows {
		modules = append(modules, rows[i].ModuleName())
		out = append(out, overridden(dir, rows[i].Name)...)
	}

	found := bazel.Unknown(dir, versions, modules)
	pins, unpinned := pinned(dir, file, rows)
	out = slices.Concat(out, found.Replaced, pins, builtHigher(dir, file, rows))

	switch {
	case len(found.Unknown) > 0:
		return out, "This project has settings that can swap a package's code (" + found.Unknown[0] + ")" +
			other
	case unpinned != "":
		return out, "MODULE.bazel does not pin " + unpinned + other
	default:
		return out, ""
	}
}

// pinned says which of the rows MODULE.bazel pins to another version, and names one it does not pin.
//
//nolint:gocritic // the reasons and the name
func pinned(dir string, file lock.File, rows []lock.Package) ([]string, string) {
	if !bazel.IsProject(dir) {
		return nil, ""
	}

	var out []string

	unpinned := ""
	anyDirect := slices.ContainsFunc(
		file.Packages,
		func(one lock.Package) bool { return one.Direct },
	)

	for idx := range rows {
		name, version := rows[idx].Name, rows[idx].Version

		switch asked := bazel.Asks(dir, name); {
		case asked != "" && asked != version:
			out = append(
				out,
				fmt.Sprintf("MODULE.bazel pins %s to %q, rtly.lock has %s: run rtly lock",
					name, asked, version),
			)
		case asked == "" && (rows[idx].Direct || !anyDirect):
			unpinned = name
		default:
		}
	}

	return out, unpinned
}

// builtHigher says which of the rows Bazel builds at a higher version than the locked one.
func builtHigher(dir string, file lock.File, rows []lock.Package) []string {
	var out []string

	lifted := fetch.BuiltHigher(dir, file)
	for i := range lifted {
		got, ask := &lifted[i].Row, lifted[i].Ask
		if slices.ContainsFunc(rows, func(one lock.Package) bool { return one.Name == got.Name }) {
			out = append(
				out,
				fmt.Sprintf("Bazel builds %s %s and not %s from rtly.lock, since %s: "+
					"run rtly lock.", got.Name, ask.Version, got.Version, ask),
			)
		}
	}

	return out
}
