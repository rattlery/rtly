package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/record"
)

// The commands on what was reviewed. Each takes the folder, and the name of a file where it is
// about one.
const (
	commandAccept    = "rattlery.server.acceptState"
	commandProtect   = "rattlery.server.protectFile"
	commandUnprotect = "rattlery.server.unprotectFile"
)

const (
	nodeReviewed     = "reviewed"
	nodeProtected    = "protected"
	keptBaseline     = "baseline"
	keptProtected    = "protected"
	sourceProtect    = "protect"
	protectedChanged = "This file is protected, and it changed since it was protected."
)

var errNoSuchFile = errors.New("no such source file in the project")

// sourcesNow are the sources of a project as the editor has them.
func (r *recorder) sourcesNow(ctx context.Context, root string) map[string]string {
	found := diskSources(root)

	for _, doc := range r.server.documents(ctx) {
		if name := below(root, doc.Path); found[name] != "" {
			found[name] = doc.Text
		}
	}

	return found
}

// asked reads the argument of a command and the folder it may write the record of.
func (r *recorder) asked(raw json.RawMessage) (*projectArgs, string, error) {
	args, err := argsIn(raw)
	if err != nil {
		return nil, "", err
	}

	root, known := r.folder(args.Folder)
	if !known || !r.server.inWorkspace(args.Folder) {
		return nil, "", &Error{
			Code:    codeInvalidParams,
			Message: "the folder is not one open in the editor",
		}
	}

	return args, root, nil
}

// changed tells the editor that the record is not what it last asked for.
func (r *recorder) changed() { r.server.Refresh(viewPrefix + viewRecord) }

func (r *recorder) accept(ctx context.Context, raw json.RawMessage) (any, error) {
	_, root, err := r.asked(raw)
	if err != nil {
		return nil, err
	}

	state := record.Read(r.sourcesNow(ctx, root))
	state.At = time.Now()

	err = record.Of(root).Save(keptBaseline, &state)
	if err != nil {
		return nil, &Error{Code: codeInternal, Message: err.Error()}
	}

	r.changed()

	return map[string]any{"stated": len(state.Stated), "trusted": len(state.Trusted)}, nil
}

// differences are nil, false where no state was accepted yet.
func (r *recorder) differences(
	ctx context.Context, root string,
) ([]record.Difference, time.Time, error) {
	return differencesIn(root, r.sourcesNow(ctx, root))
}

func differencesIn(
	root string, sources map[string]string,
) ([]record.Difference, time.Time, error) {
	var before record.State

	found, err := record.Of(root).Load(keptBaseline, &before)
	if err != nil || !found {
		return nil, time.Time{}, err //nolint:wrapcheck // it says what it could not read
	}

	now := record.Read(sources)

	return record.Compare(&before, &now), before.At, nil
}

func (r *recorder) reviewed(ctx context.Context, root, uri string) Node {
	accept := projectAct("Accept as reviewed", commandAccept, "", argsOf(uri))
	changes, since, err := r.differences(ctx, root)

	var out Node

	switch {
	case err != nil:
		out = row(nodeReviewed, "Reviewed state", plain(err.Error()), accept)
	case since.IsZero():
		out = row(nodeReviewed, "Reviewed state", "none accepted yet", accept)
	case len(changes) == 0:
		out = row(nodeReviewed, "Reviewed state", "accepted "+since.Format(recordTime)+
			": no contract, axiom or hole changed since", accept)
	default:
		out = row(nodeReviewed, "Reviewed state", "accepted "+since.Format(recordTime)+
			": "+counted(len(changes), "change")+" since", accept)
	}

	for index := range changes {
		out.Children = append(out.Children, r.changeNode(root, index, &changes[index]))
	}

	return out
}

func (r *recorder) changeNode(root string, index int, one *record.Difference) Node {
	var said []string

	if one.Was != "" {
		said = append(said, "was "+one.Was)
	}

	if one.Now != "" {
		said = append(said, "now "+one.Now)
	}

	node := row(
		nodeReviewed+":"+strconv.Itoa(index), plain(one.Text), plain(strings.Join(said, ", ")),
	)
	node.Open = r.place(root, one.File, one.Line)

	if one.Weaker {
		node.Icon = "warning"
	}

	return node
}

// place is a line of a file of the project, counted from 1.
func (*recorder) place(root, name string, line int) *Location {
	if name == "" {
		return nil
	}

	start := Position{Line: max(0, line-1), Character: 0}

	return &Location{
		URI:   fileURI(filepath.Join(root, filepath.FromSlash(name))),
		Range: Range{Start: start, End: start},
	}
}

// protectedFiles are the sums of the protected files by their names.
func protectedFiles(root string) (map[string]string, error) {
	out := map[string]string{}
	_, err := record.Of(root).Load(keptProtected, &out)

	return out, err //nolint:wrapcheck // it says what it could not read
}

// protect and unprotect take the file in Name, as a path below the folder.
func (r *recorder) protect(ctx context.Context, raw json.RawMessage) (any, error) {
	return r.keepProtected(ctx, raw, func(files map[string]string, name, text string) bool {
		files[name] = record.Sum(text)

		return text != ""
	})
}

func (r *recorder) unprotect(ctx context.Context, raw json.RawMessage) (any, error) {
	return r.keepProtected(ctx, raw, func(files map[string]string, name, _ string) bool {
		_, known := files[name]
		delete(files, name)

		return known
	})
}

func (r *recorder) keepProtected(
	ctx context.Context, raw json.RawMessage,
	change func(files map[string]string, name, text string) bool,
) (any, error) {
	args, root, err := r.asked(raw)
	if err != nil {
		return nil, err
	}

	files, err := protectedFiles(root)
	if err != nil {
		return nil, &Error{Code: codeInternal, Message: err.Error()}
	}

	if !change(files, args.Name, r.sourcesNow(ctx, root)[args.Name]) {
		return nil, &Error{Code: codeInvalidParams, Message: errNoSuchFile.Error()}
	}

	err = record.Of(root).Save(keptProtected, files)
	if err != nil {
		return nil, &Error{Code: codeInternal, Message: err.Error()}
	}

	r.watch(ctx, root, args.Name)
	r.changed()

	return map[string][]string{keptProtected: slices.Sorted(maps.Keys(files))}, nil
}

// listen warns of a change to a protected file. Nothing is kept from being written.
func (r *recorder) listen(method, file string) {
	if (method != methodOpen && method != methodChange && method != methodSave &&
		method != methodWatched) || !isSource(file) {
		return
	}

	root, known := r.folder(fileURI(file))
	if known {
		r.watch(r.server.life, root, below(root, file))
	}
}

// watch sets or clears the warning on one file, and says once that it changed.
func (r *recorder) watch(ctx context.Context, root, name string) {
	files, err := protectedFiles(root)
	if err != nil {
		return
	}

	file := filepath.Join(root, filepath.FromSlash(name))
	changed := false

	if sum, protected := files[name]; protected {
		text, readErr := r.textOf(ctx, file)
		changed = errors.Is(readErr, fs.ErrNotExist) || readErr == nil && record.Sum(text) != sum
	}

	now := standsNot
	if changed {
		now = stands
	}

	warned := r.mark(file, now)

	switch {
	case changed:
		r.warn(ctx, file)

		if !warned {
			r.server.Notify(methodShowMessage, shownMessage{
				Type: logWarning, Message: name + ": " + protectedChanged,
			})
		}
	case warned:
		r.server.Publish(sourceProtect, fileURI(file), nil)
	default:
	}
}

// warning says whether a warning is to stand on a file.
type warning int

const (
	standsNot warning = iota
	stands
)

// mark notes whether a warning stands on the file, and says whether one stood before.
func (r *recorder) mark(file string, now warning) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	warned := r.warned[file]

	if now == stands {
		r.warned[file] = true
	} else {
		delete(r.warned, file)
	}

	return warned
}

func (r *recorder) warn(ctx context.Context, file string) {
	uri, start := fileURI(file), Position{Line: 0, Character: 0}

	for _, doc := range r.server.documents(ctx) {
		if doc.Path == file {
			uri = doc.URI
		}
	}

	r.server.Publish(sourceProtect, uri, []Diagnostic{{
		Code: "", Source: DiagnosticName, Message: protectedChanged,
		Range: Range{Start: start, End: start}, Severity: severityWarning,
	}})
}

func (r *recorder) textOf(ctx context.Context, file string) (string, error) {
	for _, doc := range r.server.documents(ctx) {
		if doc.Path == file {
			return doc.Text, nil
		}
	}

	text, err := os.ReadFile(file) //nolint:gosec // a protected file of the project

	return string(text), err
}

// guarded lists the protected files, and offers to protect the file asked about.
func (r *recorder) guarded(ctx context.Context, root, uri string) Node {
	files, err := protectedFiles(root)
	if err != nil {
		return row(nodeProtected, "Protected files", plain(err.Error()))
	}

	out := row(nodeProtected, "Protected files", "")

	if path, ok := PathOf(uri); ok && isSource(path) {
		if name := below(root, path); files[name] == "" {
			out.Acts = []Act{projectAct("Protect this file", commandProtect, "", about(uri, name))}
		}
	}

	sources := r.sourcesNow(ctx, root)

	for _, name := range slices.Sorted(maps.Keys(files)) {
		said := "unchanged"
		if text, there := sources[name]; !there || record.Sum(text) != files[name] {
			said = "changed"
		}

		node := row(nodeProtected+":"+name, plain(name), said,
			projectAct("Stop protecting", commandUnprotect, "", about(uri, name)))
		node.Open = r.place(root, name, 1)
		out.Children = append(out.Children, node)
	}

	return out
}

// about is the argument of a command about one file or function of a folder.
func about(folder, name string) *projectArgs {
	args := argsOf(folder)
	args.Name = name

	return args
}
