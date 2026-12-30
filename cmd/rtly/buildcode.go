package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

const (
	buildKey      = "build_code"
	buildNewKey   = "build_code_new"
	buildSameKey  = "build_code_compared"
	buildShown    = 5
	buildKinds    = 3
	buildNameCut  = 80
	buildWhatCut  = 250
	runsCommands  = "runs commands when you build"
	usesOtherCode = "uses code that is not Rattle"
)

// cutText cleans text that comes from a package or from the hub.
func cutText(text string, limit int) string {
	out := make([]rune, 0, min(len(text), limit))

	for _, char := range text {
		if len(out) >= limit {
			return string(out) + "..."
		}

		switch {
		case unicode.IsSpace(char):
			out = append(out, ' ')
		case unicode.IsPrint(char):
			out = append(out, char)
		default:
		}
	}

	return say.Clean(string(out))
}

func tidyHits(hits []core.Hit) []core.Hit {
	hits = hits[:min(len(hits), core.MaxHits)]
	for idx := range hits {
		hit := &hits[idx]
		hit.File, hit.Step = cutText(hit.File, buildNameCut), cutText(hit.Step, buildNameCut)
		hit.What = cutText(hit.What, buildWhatCut)

		for at := range hit.Tags {
			hit.Tags[at] = cutText(hit.Tags[at], buildNameCut)
		}
	}

	return hits
}

func tidyCode(code *core.Code) *core.Code {
	code.Commands, code.Foreign = tidyHits(code.Commands), tidyHits(code.Foreign)
	code.Unread = tidyHits(code.Unread)

	return code
}

// largePackage is where reading an installed package takes add more than a second.
var largePackage int64 = 96 << 20 //nolint:gochecknoglobals // a test lowers it

func isLarge(dir string) bool {
	size := int64(0)
	//nolint:errcheck // a folder that cannot be listed is not large
	_ = filepath.WalkDir(dir,
		func(_ string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}

			info, err := entry.Info()
			if err == nil && !entry.IsDir() {
				size += info.Size()
			}

			if size > largePackage {
				return fs.SkipAll
			}

			return nil
		})

	return size > largePackage
}

// addedBuild is what add says an added package runs.
type addedBuild struct {
	code    *core.Code
	skipped bool
}

// readAdded asks the hub about a large package, so that add does not wait for its files.
func readAdded(ctx context.Context, client *fetch.Client, name, version string) addedBuild {
	if !isLarge(installDir(".", name, version)) {
		return addedBuild{code: installedCode(name, version), skipped: false}
	}

	code := hubCode(ctx, client, name, version)

	return addedBuild{code: code, skipped: code == nil}
}

func (b addedBuild) say(out io.Writer, name string) {
	sayBuild(out, name, b.code)

	if b.skipped {
		say.Printf(out, "%s is large, so add did not read what it runs when you build. "+
			"rtly info %s says it.\n", name, name)
	}
}

// installedCode reads the unpacked package in .rtly/pkgs, or gives nil.
func installedCode(name, version string) *core.Code {
	dir := installDir(".", name, version)

	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return nil
	}

	return readCode(dir)
}

// unpackedArchive unpacks a package into a temporary project, which drop removes. No project
// means it could not.
func unpackedArchive( //nolint:gocritic // nonamedreturns forbids naming the two results
	ctx context.Context, client *fetch.Client, name, version, sum string,
) (string, func()) {
	data, err := fetch.Download(ctx, client, strings.TrimPrefix(sum, "sha256:"))
	if err != nil {
		return "", nil
	}

	dir, err := os.MkdirTemp("", "rtly-info-*")
	if err != nil {
		return "", nil
	}

	drop := func() { _ = os.RemoveAll(dir) } //nolint:errcheck // a temporary folder

	err = fetch.Extract(data, installDir(dir, name, version))
	if err != nil {
		drop()

		return "", nil
	}

	return dir, drop
}

func installDir(project, name, version string) string {
	owner, short := lock.SplitName(name)

	return filepath.Join(project, ".rtly", "pkgs", owner, short, version)
}

func readCode(dir string) *core.Code {
	code := core.BuildCode(dir)

	return tidyCode(&code)
}

// codeOf reads the installed package, else its archive.
func codeOf(ctx context.Context, client *fetch.Client, name, version, sum string) *core.Code {
	if code := installedCode(name, version); code != nil {
		return code
	}

	dir, drop := unpackedArchive(ctx, client, name, version, sum)
	if dir == "" {
		return nil
	}

	defer drop()

	return readCode(installDir(dir, name, version))
}

// hubCode is the hub's reading of a version that is not unpacked here.
func hubCode(ctx context.Context, client *fetch.Client, name, version string) *core.Code {
	body, err := client.Package(ctx, name+"/"+version)
	if err != nil {
		return nil
	}

	var doc struct {
		Code *core.Code `json:"build_code"` //nolint:tagliatelle // the hub names it
	}

	if json.Unmarshal(body, &doc) != nil || doc.Code == nil || doc.Code.Rules == 0 {
		return nil
	}

	return tidyCode(doc.Code)
}

func inLibrary(hits []core.Hit) []core.Hit {
	return slices.DeleteFunc(slices.Clone(hits), func(hit core.Hit) bool {
		return hit.Where != core.InLibrary
	})
}

func hitPlace(hit *core.Hit) string {
	if hit.Line == 0 {
		return hit.File
	}

	return fmt.Sprintf("%s:%d", hit.File, hit.Line)
}

// firstPlace names the first hit and counts the others. Libraries sort first, so a cut list
// that holds only library hits has more of them.
func firstPlace(hits []core.Hit, kept, cut int) string {
	more := len(hits) - 1
	if len(hits) == kept {
		more += cut
	}

	if more > 0 {
		return fmt.Sprintf("%s and %d more", hitPlace(&hits[0]), more)
	}

	return hitPlace(&hits[0])
}

func sayBuild(out io.Writer, name string, code *core.Code) {
	if code == nil {
		return
	}

	if hits := inLibrary(code.Commands); len(hits) > 0 {
		say.Printf(out, "%s %s: %s.\n", name, runsCommands,
			firstPlace(hits, len(code.Commands), code.MoreCommands))
	}

	if hits := inLibrary(code.Foreign); len(hits) > 0 {
		say.Printf(out, "%s %s: %s.\n", name, usesOtherCode,
			firstPlace(hits, len(code.Foreign), code.MoreForeign))
	}

	sayUnreadBuild(out, name, code)
}

func sayUnreadBuild(out io.Writer, name string, code *core.Code) {
	if hits := inLibrary(code.Unread); len(hits) > 0 {
		say.Printf(out, "rtly could not read all build files of %s: %s.\n", name,
			firstPlace(hits, len(code.Unread), code.MoreUnread))
	}
}

// sayNeeded is said of a package that an update brought in.
func sayNeeded(out io.Writer, parent *lock.Package, name string, code *core.Code) {
	if code == nil {
		return
	}

	var does []string
	if len(inLibrary(code.Commands)) > 0 {
		does = append(does, runsCommands)
	}

	if len(inLibrary(code.Foreign)) > 0 {
		does = append(does, usesOtherCode)
	}

	if len(does) > 0 {
		say.Printf(out, "Warning: %s %s now needs %s, which %s.\n",
			parent.Name, parent.Version, name, strings.Join(does, " and "))
	}

	sayUnreadBuild(out, name, code)
}

// buildMove is what a moved package runs, beside what it ran before.
type buildMove struct {
	newer  *core.Code
	older  *core.Code
	change core.BuildChange
	ok     bool
}

func readMove(
	ctx context.Context, client *fetch.Client, old *lock.Package, version string,
) buildMove {
	move := buildMove{
		newer: installedCode(old.Name, version), older: nil, ok: false,
		change: core.BuildChange{Added: nil, Changed: nil, Foreign: nil, Unread: nil},
	}
	if move.newer == nil {
		move.newer = hubCode(ctx, client, old.Name, version)
	}

	if move.newer == nil {
		return move
	}

	move.older = codeOf(ctx, client, old.Name, old.Version, old.SHA256)
	if move.older != nil {
		move.change, move.ok = core.NewIn(move.older, move.newer)
		dropMoved(move.older, move.newer, &move.change)
	}

	return move
}

// commandOf is the whole command of a build step, or nothing when the reading cut or lacks it.
func commandOf(hit *core.Hit) string {
	_, command, found := strings.Cut(hit.What, " runs: ")
	if !found || strings.HasSuffix(command, "...") {
		return ""
	}

	return command
}

type buildStep struct{ file, step, command string }

// dropMoved takes out of change the steps that only moved or were renamed. The reading
// compares whole build files, so a step beside one that came or went looks changed.
func dropMoved(older, newer *core.Code, change *core.BuildChange) {
	now := map[buildStep]bool{}
	for _, hit := range inLibrary(newer.Commands) {
		now[buildStep{file: hit.File, step: hit.Step, command: ""}] = true
	}

	had, gone, touched := map[buildStep]bool{}, map[string]int{}, map[string]bool{}

	for _, hit := range inLibrary(older.Commands) {
		had[buildStep{file: hit.File, step: hit.Step, command: commandOf(&hit)}] = true

		if !now[buildStep{file: hit.File, step: hit.Step, command: ""}] {
			gone[commandOf(&hit)]++
			touched[hit.File] = true
		}
	}

	for idx := range change.Added {
		touched[change.Added[idx].File] = true
	}

	change.Added = slices.DeleteFunc(change.Added, func(hit core.Hit) bool {
		command := commandOf(&hit)
		if command == "" || gone[command] == 0 {
			return false
		}

		gone[command]--

		return true
	})
	change.Changed = slices.DeleteFunc(change.Changed, func(hit core.Hit) bool {
		command := commandOf(&hit)

		return command != "" && touched[hit.File] &&
			had[buildStep{file: hit.File, step: hit.Step, command: command}]
	})
}

func (m *buildMove) row(row map[string]any) {
	row[buildSameKey] = m.ok
	if m.newer != nil {
		row[buildKey] = m.newer
	}

	if m.ok {
		row[buildNewKey] = map[string][]core.Hit{
			"commands": m.change.Added, "changed": m.change.Changed,
			"foreign": m.change.Foreign, "unread": m.change.Unread,
		}
	}
}

// say words what is new. foreignSaid is the claims' line on foreign code, which joins it.
func (m *buildMove) say(out io.Writer, old *lock.Package, version, foreignSaid string) {
	m.sayCommands(out, old, version)
	m.sayForeign(out, old, version, foreignSaid)

	if hits := m.change.Unread; len(hits) > 0 {
		say.Printf(out, "Warning: rtly can no longer read %s of %s. It could in %s.\n",
			firstPlace(hits, 0, 0), old.Name, old.Version)
	}

	m.sayNotCompared(out, old, version)
}

func (m *buildMove) sayCommands(out io.Writer, old *lock.Package, version string) {
	switch hits := m.change.Added; {
	case len(hits) == 0:
	case len(inLibrary(m.older.Commands)) > 0:
		say.Printf(out, "Warning: %s %s also runs a new command when you build (%s).\n",
			old.Name, version, firstPlace(hits, 0, 0))
	default:
		say.Printf(out, "Warning: %s %s now runs a command when you build (%s). %s did not.\n",
			old.Name, version, firstPlace(hits, 0, 0), old.Version)
	}

	if hits := m.change.Changed; len(hits) > 0 {
		say.Printf(out, "Warning: %s %s changed a command that runs when you build (%s).\n",
			old.Name, version, firstPlace(hits, 0, 0))
	}
}

func (m *buildMove) sayForeign(out io.Writer, old *lock.Package, version, foreignSaid string) {
	switch hits := m.change.Foreign; {
	case len(hits) > 0 && foreignSaid != "":
		say.Printf(
			out,
			"Warning: %s %s now %s (%s), and its memory safety assumes that code is right.\n",
			old.Name,
			version,
			usesOtherCode,
			firstPlace(hits, 0, 0),
		)
	case len(hits) > 0:
		say.Printf(out, "Warning: %s %s now %s (%s). %s did not.\n",
			old.Name, version, usesOtherCode, firstPlace(hits, 0, 0), old.Version)
	case foreignSaid != "":
		say.Printf(out, "Warning: %s %s\n", old.Name, foreignSaid)
	default:
	}
}

// sayNotCompared stays quiet where the two were read by other rules.
func (m *buildMove) sayNotCompared(out io.Writer, old *lock.Package, version string) {
	switch {
	case m.newer == nil || m.ok:
	case m.older == nil:
		say.Printf(out, "No earlier copy of %s %s to compare build commands with.\n",
			old.Name, old.Version)
	case m.older.Rules == m.newer.Rules:
		say.Printf(out, "rtly could not compare what %s %s runs when you build with %s.\n",
			old.Name, version, old.Version)
	default:
	}
}

func printBuild(out io.Writer, code *core.Code) {
	if code == nil {
		return
	}

	switch {
	case len(code.Commands)+len(code.Foreign) > 0:
	case len(code.Unread) == 0:
		say.Printf(out, "Build: we found no build commands and no code in other languages "+
			"in this package's files.\n")
	default:
		say.Printf(out, "Build: none found in the files rtly could read.\n")
	}

	elsewhere := printBuildHits(
		out,
		"Runs commands when you build",
		code.Commands,
		code.MoreCommands,
	)
	elsewhere += printBuildHits(out, "Uses code that is not Rattle", code.Foreign, code.MoreForeign)
	elsewhere += printBuildHits(out, "Could not read", code.Unread, code.MoreUnread)

	if elsewhere > 0 {
		sayElsewhere(out, code)
	}
}

// sayElsewhere counts the files that only the download holds, and says what is in them.
func sayElsewhere(out io.Writer, code *core.Code) {
	files, kinds := map[string]bool{}, []string{}

	note := func(hits []core.Hit, kind string) {
		for _, hit := range hits {
			if hit.Where == core.InLibrary {
				continue
			}

			files[hit.File] = true

			if word := cmp.Or(kind, hit.What); !slices.Contains(kinds, word) {
				kinds = append(kinds, word)
			}
		}
	}

	note(code.Commands, "build command")
	note(code.Foreign, "")
	note(code.Unread, "could not be read")

	if len(kinds) > buildKinds {
		kinds = append(kinds[:buildKinds], "and more")
	}

	say.Printf(out, "Files no library needs: %d (%s)\n", len(files), strings.Join(kinds, ", "))
}

// printBuildHits lists what a library needs and counts the rest.
func printBuildHits(out io.Writer, label string, hits []core.Hit, cut int) int {
	lib := inLibrary(hits)

	total := len(lib)
	if total == len(hits) {
		total += cut
	}

	if total == 0 {
		return len(hits)
	}

	say.Printf(out, "%s: %s\n", label, places(total))

	for idx := range lib[:min(len(lib), buildShown)] {
		tags := ""
		if len(lib[idx].Tags) > 0 {
			tags = " (" + strings.Join(lib[idx].Tags, ", ") + ")"
		}

		say.Printf(out, "  %s  %s%s\n", hitPlace(&lib[idx]), lib[idx].What, tags)
	}

	if total > buildShown {
		say.Printf(out, "  and %d more (--json lists them)\n", total-buildShown)
	}

	return len(hits) - len(lib)
}

func places(n int) string {
	if n == 1 {
		return "1 place"
	}

	return fmt.Sprintf("%d places", n)
}
