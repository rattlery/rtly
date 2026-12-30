package lsp

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/judge"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	marksSource  = "rtly-marks"
	editedSource = "rtly-edited"
	codeYanked   = "yanked"
	codeUnproved = "unproved"
	uncovered    = "Its proof no longer covers it: "
)

// failed says that the hub's re-check could not confirm this version.
func (p *tomlPackage) failed(version string) bool {
	if p.Page == nil {
		return false
	}

	one, found := p.Page.version(version)

	return found && judge.StandingOf(one.Tier, one.Via, one.Recheck).Recheck == judge.RecheckFailed
}

func (p *tomlPackage) yanked(version string) bool {
	if p.Faults[version].Yanked {
		return true
	}

	if p.Page == nil {
		return false
	}

	one, found := p.Page.version(version)

	return found && one.Yanked
}

// doubted is the mark for a call into each locked package that has one.
func (f *tomlFacts) doubted() map[string]Diagnostic {
	out := map[string]Diagnostic{}

	for _, row := range f.file.Packages {
		one := f.packages[row.Name]
		what := plain(row.Name + " " + row.Version)
		mark := Diagnostic{
			Code:     "",
			Source:   DiagnosticName,
			Message:  "",
			Range:    Range{},
			Severity: severityWarning,
		}

		switch {
		case one.yanked(row.Version):
			mark.Code, mark.Message = codeYanked, what+" is yanked"
		case one.failed(row.Version):
			mark.Code = codeUnproved
			mark.Message = "Rattlery's re-check could not confirm the promises of " + what
		default:
			continue
		}

		out[row.Name] = mark
	}

	return out
}

// markCalls warns at each call into a yanked version, or one that its re-check did not confirm.
func (t *tomlFeature) markCalls(dir string) {
	facts := t.known(dir)
	open := t.server.openSources(dir)

	if facts == nil || len(open) == 0 {
		return
	}

	found := map[string][]Diagnostic{}

	if bad := facts.doubted(); len(bad) > 0 {
		project := t.calls.project(dir)
		project.mu.Lock()
		index, err := project.read(open)
		project.mu.Unlock()

		if err != nil {
			return
		}

		encoding := t.server.Encoding()

		for _, use := range index.found.Uses {
			mark, marked := bad[use.Package]
			text, shown := open[use.File]

			if !marked || !shown {
				continue
			}

			doc := Document{URI: "", Path: "", Text: text, Version: 0}
			mark.Range = Range{
				Start: doc.Position(use.Start, encoding), End: doc.Position(use.End, encoding),
			}
			found[use.File] = append(found[use.File], mark)
		}
	}

	for name := range open {
		uri := fileURI(filepath.Join(dir, filepath.FromSlash(name)))

		// A file that has no mark and had none is left alone.
		if len(found[name]) > 0 {
			t.flagged.Store(uri, true)
		} else if _, had := t.flagged.LoadAndDelete(uri); !had {
			continue
		}

		t.server.Publish(marksSource, uri, found[name])
	}
}

// marked marks the open sources in the background, and reads the project first where it must.
func (t *tomlFeature) marked(dir string) {
	if t.known(dir) == nil {
		_, err := os.Stat(filepath.Join(dir, lock.FileName))
		if err == nil {
			t.refresh(dir)
		}

		return
	}

	t.server.background(func(context.Context) { t.markCalls(dir) })
}

// installedAt gives the project of a file of an installed package.
func installedAt(path string) (string, bool) {
	root, _, found := strings.Cut(filepath.ToSlash(path), "/.rtly/pkgs/")

	return filepath.FromSlash(root), found
}

// edited warns on a file of an installed package that no longer is what was published. The
// package is compared with rtly.lock when the file is opened, and only then.
func (t *tomlFeature) edited(method, path string) {
	root, installed := installedAt(path)
	if !installed {
		return
	}

	uri := fileURI(path)
	warn := func(why string) {
		var found []Diagnostic
		if why != "" {
			found = []Diagnostic{{
				Code: codeUnproved, Source: DiagnosticName, Message: uncovered + why,
				Range: Range{}, Severity: severityWarning,
			}}
		}

		t.server.Publish(editedSource, uri, found)
	}

	doc, open := t.openAt(path)
	disk, err := os.ReadFile(path) //nolint:gosec // the file the editor has open

	switch {
	case open && err == nil && doc.Text != string(disk):
		warn("you edited this file of an installed package")
	case method == methodOpen:
		t.server.background(func(ctx context.Context) { warn(t.compared(ctx, root, path)) })
	}
}

func (t *tomlFeature) openAt(path string) (Document, bool) {
	t.server.mu.Lock()
	defer t.server.mu.Unlock()

	for _, doc := range t.server.open {
		if doc.Path == path {
			return doc, true
		}
	}

	return Document{}, false
}

// compared says that the installed files of the package that holds path differ, or nothing.
func (t *tomlFeature) compared(ctx context.Context, root, path string) string {
	file, err := lock.Read(root)
	if err != nil {
		return ""
	}

	for _, row := range file.Packages {
		if _, inside := within(graph.Folder(root, row.Name, row.Version), path); !inside {
			continue
		}

		client, err := t.connect(root)
		if err != nil {
			return ""
		}

		client.Warnings, client.Notes = io.Discard, io.Discard

		if judge.Compared(ctx, client, root, &row) == judge.Differs {
			return judge.Differs
		}
	}

	return ""
}
