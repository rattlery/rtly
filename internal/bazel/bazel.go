// Package bazel keeps MODULE.bazel, .bazelrc and .bazelignore in step with rtly.
package bazel

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/pkgdir"
	"github.com/rattlery/rtly/internal/starlark"
	"github.com/rattlery/rtly/internal/swap"
	"golang.org/x/mod/semver"
)

const (
	moduleFile = "MODULE.bazel"
	rcFile     = ".bazelrc"
	IgnoreFile = ".bazelignore"
	centralURL = "https://bcr.bazel.build"
	HubBCR     = "https://rattlery.dev/bcr"
	modulePart = "rtly_"
	filePerm   = swap.FilePerm
)

var (
	depCall    = regexp.MustCompile(`(?s)\bbazel_dep\s*\(([^)]*)\)`)
	depLine    = regexp.MustCompile(`(?s)\bbazel_dep\s*\(([^)]*)\)[ \t]*\r?\n?`)
	nameAttr   = regexp.MustCompile(`\bname\s*=\s*["']([^"']*)["']`)
	versionRef = regexp.MustCompile(`\bversion\s*=\s*["']([^"']*)["']`)
	versionArg = regexp.MustCompile(`\bversion\s*=\s*[^,\s](?:[^,]*[^,\s])?`)
	labelRef   = regexp.MustCompile(`["'](@(rtly_[\w.-]+)//[^"']*)["']`)
	devValue   = regexp.MustCompile(`\bdev_dependency\s*=\s*([^,\s](?:[^,]*[^,\s])?)`)
	devDrop    = regexp.MustCompile(
		`,\s*dev_dependency\s*=\s*True\b|\bdev_dependency\s*=\s*True\s*,\s*`,
	)
	moduleRef = regexp.MustCompile(`\bmodule_name\s*=\s*"(rtly_[^"]*)"`)

	ErrPins       = errors.New("MODULE.bazel does not match rtly.lock")
	ErrLinkedRC   = errors.New(".bazelrc is a link that leaves the project")
	errLinkedFile = errors.New("is a link that leaves the project")
)

func IsProject(dir string) bool {
	//nolint:gosec // only asks whether the file is there
	_, err := os.Lstat(filepath.Join(dir, moduleFile))

	return err == nil
}

func ModuleName(pkg string) string {
	owner, name := lock.SplitName(pkg)
	if name == "" {
		return modulePart + owner
	}

	return manifest.ModuleName(owner, name)
}

func PackageName(module string) string {
	rest, ours := strings.CutPrefix(module, modulePart)
	if !ours {
		return ""
	}

	first, _, _ := strings.Cut(rest, "_")
	if !manifest.HasHost(first) {
		return lock.Moved(strings.Replace(rest, "_", "/", 1))
	}

	parts := strings.Split(strings.ReplaceAll(rest, "__", "\x00"), "_")

	return strings.ReplaceAll(strings.Join(parts, "/"), "\x00", "_")
}

func moduleOf(dir, pkg string) string {
	file, err := lock.Read(dir)
	if err == nil {
		row, found := file.Find(pkg)
		if found {
			return row.ModuleName()
		}
	}

	short, _ := lock.Modules(pkg)
	if strings.Contains(moduleText(dir), strconv.Quote(short)) {
		return short
	}

	return ModuleName(pkg)
}

// EachDep calls found for every Rattlery package that a module file depends on.
func EachDep(module string, found func(pkg, version string)) {
	for _, call := range depCall.FindAllStringSubmatch(module, -1) {
		pkg := PackageName(nameOf(call[1]))
		if pkg != "" {
			found(pkg, pinOf(call[1]))
		}
	}
}

func RegistryURL(base string) string {
	if base == hub.DefaultURL {
		return HubBCR
	}

	return base + "/bcr"
}

func RegistryLines() []string {
	return []string{
		"common --registry=" + RegistryURL(hub.BaseURL()),
		"common --registry=" + centralURL,
	}
}

func Add(dir, pkg, version string) error {
	module := moduleOf(dir, pkg)

	err := rewriteModule(dir, func(text string) string {
		return setDep(text, module, version)
	})
	if err != nil {
		return err
	}

	lines, err := MissingLines(dir)
	if err != nil || len(lines) == 0 {
		return err
	}

	return appendLines(filepath.Join(dir, rcFile), lines)
}

// SetDev marks the bazel_dep of pkg as for development only, or takes the mark away,
// and says whether the file changed.
func SetDev(dir, pkg string, dev bool) (bool, error) {
	module := moduleOf(dir, pkg)
	changed := false

	err := rewriteModule(dir, func(text string) string {
		out := markDev(text, module, dev)
		changed = out != text

		return out
	})

	return changed, err
}

func markDev(text, module string, dev bool) string {
	code := starlark.Uncommented(text)

	var out []byte

	last := 0

	for _, call := range depCall.FindAllStringSubmatchIndex(code, -1) {
		args := code[call[2]:call[3]]
		if nameOf(args) != module {
			continue
		}

		var (
			start, end int
			next       string
		)

		value := devValue.FindStringSubmatchIndex(args)

		switch {
		case !dev:
			at := devDrop.FindStringIndex(args)
			if at == nil {
				continue
			}

			start, end = at[0], at[1]
		case value != nil:
			start, end, next = value[2], value[3], "True"
		default:
			start = len(strings.TrimRight(args, " \t\r\n,"))
			end, next = start, ", dev_dependency = True"
		}

		out = append(out, text[last:call[2]+start]+next...)
		last = call[2] + end
	}

	return string(append(out, text[last:]...))
}

// Update moves an existing bazel_dep of the package and adds nothing.
func Update(dir, pkg, version string) error {
	if !IsProject(dir) {
		return nil
	}

	module := moduleOf(dir, pkg)

	return rewriteModule(dir, func(text string) string {
		out, _ := rewriteDep(text, module, version)

		return out
	})
}

// MissingLines lists what Add appends to .bazelrc. The central registry is added only when
// the file names no registry besides ours, so a mirror is left as the only source.
func MissingLines(dir string) ([]string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, rcFile)) //nolint:gosec // the project folder
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", rcFile, err)
	}

	hubLine := RegistryLines()[0]
	haveHub, haveOther := false, false

	for line := range strings.SplitSeq(string(raw), "\n") {
		line = strings.TrimSpace(line)

		switch {
		case line == hubLine:
			haveHub = true
		case !strings.HasPrefix(line, "#") && strings.Contains(line, "--registry"):
			haveOther = true
		default:
		}
	}

	var missing []string

	if !haveHub {
		missing = append(missing, hubLine)
	}

	if !haveOther {
		missing = append(missing, "common --registry="+centralURL)
	}

	return missing, nil
}

func rewriteModule(dir string, change func(string) string) error {
	path := filepath.Join(dir, moduleFile)

	raw, err := os.ReadFile(path) //nolint:gosec // the project folder
	if err != nil {
		return fmt.Errorf("read %s: %w", moduleFile, err)
	}

	return writeFile(path, change(string(raw)))
}

func Remove(dir, pkg string) error {
	path := filepath.Join(dir, moduleFile)

	raw, err := os.ReadFile(path) //nolint:gosec // the project folder
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("read %s: %w", moduleFile, err)
	}

	return writeFile(path, dropDep(string(raw), moduleOf(dir, pkg)))
}

func DropRegistries(dir string) error {
	return dropLines(filepath.Join(dir, rcFile), RegistryLines()[:1])
}

// Ignore lists in .bazelignore each of folders that is there, so //... stays out of it.
// It returns the lines still to add when the file cannot be written.
func Ignore(dir string, folders ...string) ([]string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, IgnoreFile)) //nolint:gosec // the project folder
	listed := map[string]bool{}

	for line := range strings.SplitSeq(string(raw), "\n") {
		entry := strings.TrimPrefix(strings.TrimSpace(line), "./")
		listed[strings.TrimRight(entry, "/")] = true
	}

	var missing []string

	for _, folder := range folders {
		_, statErr := os.Stat(filepath.Join(dir, folder))
		if statErr == nil && !listed[folder] {
			missing = append(missing, folder)
		}
	}

	switch {
	case len(missing) == 0:
		return nil, nil
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return missing, fmt.Errorf("read %s: %w", IgnoreFile, err)
	}

	text := string(raw)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}

	text = keptEndings(filepath.Join(dir, IgnoreFile), text+strings.Join(missing, "\n")+"\n")

	return missing, writeInProject(dir, IgnoreFile, []byte(text))
}

// WriteRC writes .bazelrc, and never through a link that leaves the project.
func WriteRC(dir string, data []byte) error {
	return writeInProject(dir, rcFile, data)
}

func writeInProject(dir, name string, data []byte) error {
	path := filepath.Join(dir, name)
	if !pkgdir.Linked(path) && swap.File(path, data, filePerm) == nil {
		return nil
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}

	defer func() { _ = root.Close() }() //nolint:errcheck // only written through

	err = swap.Tracked(path, func() error { return root.WriteFile(name, data, filePerm) })
	if err == nil {
		return nil
	}

	if pkgdir.Linked(filepath.Join(dir, name)) {
		if name == rcFile {
			return fmt.Errorf("%w: %w", ErrLinkedRC, err)
		}

		return fmt.Errorf("%s %w: %w", name, errLinkedFile, err)
	}

	return fmt.Errorf("write %s: %w", name, err)
}

// keptEndings gives text the CRLF endings of the file it replaces, where that file has no other.
func keptEndings(path, text string) string {
	old, err := os.ReadFile(path) //nolint:gosec // the project folder

	lines := bytes.Count(old, []byte("\n"))
	if err != nil || lines == 0 || bytes.Count(old, []byte("\r\n")) != lines {
		return text
	}

	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
}

func writeFile(path, text string) error {
	text = keptEndings(path, text)

	if filepath.Base(path) == rcFile {
		return WriteRC(filepath.Dir(path), []byte(text))
	}

	err := swap.File(path, []byte(text), filePerm)
	if err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}

	return nil
}

// wayTo also names the old lines, since rtly lock leaves a newer one whose version cannot be had.
func wayTo(pins map[string]string, file lock.File) string {
	var newer []string

	for _, pkg := range file.Packages {
		got := pins[pkg.ModuleName()]
		if got != "" && semver.Compare("v"+got, "v"+pkg.Version) > 0 {
			newer = append(newer, fmt.Sprintf(
				"bazel_dep(name = %q, version = %q)", pkg.ModuleName(), pkg.Version,
			))
		}
	}

	if len(newer) == 0 {
		return "run rtly lock"
	}

	return "run rtly lock. If it cannot take a line, set it back to " + strings.Join(newer, " and ")
}

func Check(dir string, file lock.File) error {
	raw, err := os.ReadFile(filepath.Join(dir, moduleFile)) //nolint:gosec // the project folder
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("read %s: %w", moduleFile, err)
	}

	pins := map[string]string{}

	for _, call := range depCall.FindAllStringSubmatch(starlark.Uncommented(string(raw)), -1) {
		pins[nameOf(call[1])] = pinOf(call[1])
	}

	var bad []string

	anyDirect := slices.ContainsFunc(file.Packages, func(p lock.Package) bool { return p.Direct })

	for _, pkg := range file.Packages {
		if anyDirect && !pkg.Direct {
			continue
		}

		got, found := pins[pkg.ModuleName()]

		if !found {
			bad = append(bad, pkg.Name+" has no bazel_dep")
		} else if got != pkg.Version {
			bad = append(
				bad,
				fmt.Sprintf("%s is pinned to %q, rtly.lock has %s", pkg.Name, got, pkg.Version),
			)
		}
	}

	if len(bad) > 0 {
		return fmt.Errorf("%w: %s: %s", ErrPins, strings.Join(bad, "; "), wayTo(pins, file))
	}

	return nil
}

func Unlisted(listing *pack.Listing, pkgs []string) []string {
	dir := listing.Dir

	raw, err := os.ReadFile(filepath.Join(dir, moduleFile)) //nolint:gosec // the project folder
	if err != nil {
		return nil
	}

	listed := map[string]bool{}
	for _, pkg := range pkgs {
		listed[moduleOf(dir, pkg)] = true
	}

	var named, out []string

	for _, call := range depCall.FindAllStringSubmatch(string(raw), -1) {
		named = append(named, nameOf(call[1]))
	}

	named = append(named, labelled(listing)...)

	for _, name := range named {
		if strings.HasPrefix(name, modulePart) && !listed[name] && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}

	return out
}

// Use is a line of a BUILD file that points into a module.
type Use struct {
	File  string
	Label string
	Line  int
}

// Uses lists the BUILD lines that point into module, once MODULE.bazel no longer declares it.
func Uses(dir, module string) []Use {
	raw, err := os.ReadFile(filepath.Join(dir, moduleFile)) //nolint:gosec // the project folder
	if err != nil {
		return nil
	}

	for _, call := range depCall.FindAllStringSubmatch(starlark.Uncommented(string(raw)), -1) {
		if nameOf(call[1]) == module {
			return nil
		}
	}

	var out []Use

	eachBuild(dir, func(file, text string) {
		for number, line := range strings.Split(text, "\n") {
			for _, label := range labelRef.FindAllStringSubmatch(line, -1) {
				if label[2] == module {
					out = append(out, Use{File: file, Line: number + 1, Label: label[1]})
				}
			}
		}
	})

	return out
}

// eachBuild calls read with the text of each BUILD file of the project, comments blanked.
func eachBuild(dir string, read func(file, text string)) {
	for _, file := range BuildFiles(dir) {
		full := filepath.Join(dir, filepath.FromSlash(file))

		build, err := os.ReadFile(full) //nolint:gosec // the project
		if err != nil {
			continue
		}

		read(file, starlark.Uncommented(string(build)))
	}
}

// labelled names the modules that the BUILD files of the package point into.
func labelled(listing *pack.Listing) []string {
	dir := listing.Dir
	files, _ := listing.Sources() //nolint:errcheck // the publish says what is wrong with a file

	shipped := map[string]bool{}
	for _, file := range files {
		shipped[file.Path] = true
	}

	var out []string

	eachBuild(dir, func(file, text string) {
		if !shipped[file] {
			return
		}

		for _, label := range labelRef.FindAllStringSubmatch(text, -1) {
			out = append(out, label[2])
		}
	})

	return out
}

func pinOf(args string) string {
	match := versionRef.FindStringSubmatch(args)
	if len(match) == 0 {
		return ""
	}

	return match[1]
}

func nameOf(args string) string {
	match := nameAttr.FindStringSubmatch(args)
	if len(match) == 0 {
		return ""
	}

	return match[1]
}

func setDep(text, module, version string) string {
	out, found := rewriteDep(text, module, version)
	if found {
		return out
	}

	if out != "" && !strings.HasSuffix(out, "\n") {
		out += "\n"
	}

	return out + fmt.Sprintf("bazel_dep(name = %q, version = %q)", module, version) + "\n"
}

func rewriteDep(text, module, version string) (string, bool) {
	code := starlark.Uncommented(text)
	pin := fmt.Sprintf("version = %q", version)

	var out []byte

	last, found := 0, false

	for _, call := range depCall.FindAllStringSubmatchIndex(code, -1) {
		args := code[call[2]:call[3]]
		if nameOf(args) != module {
			continue
		}

		found = true

		// Every other argument is the project's own and stays.
		after := call[2] + nameAttr.FindStringIndex(args)[1]
		start, end, next := after, after, ", "+pin

		if at := versionArg.FindStringIndex(args); at != nil {
			start, end, next = call[2]+at[0], call[2]+at[1], pin
		}

		out = append(out, text[last:start]+next...)
		last = end
	}

	out = append(out, text[last:]...)

	return string(out), found
}

func dropDep(text, module string) string {
	code := starlark.Uncommented(text)

	var out []byte

	last := 0

	for _, call := range depLine.FindAllStringSubmatchIndex(code, -1) {
		if nameOf(code[call[2]:call[3]]) == module {
			out = append(out, text[last:call[0]]...)
			last = call[1]
		}
	}

	out = append(out, text[last:]...)

	return string(out)
}

func appendLines(path string, lines []string) error {
	raw, err := os.ReadFile(path) //nolint:gosec // the project folder
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read %s: %w", rcFile, err)
	}

	text := string(raw)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}

	return writeFile(path, text+strings.Join(lines, "\n")+"\n")
}

func dropLines(path string, lines []string) error {
	raw, err := os.ReadFile(path) //nolint:gosec // the project folder
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("read %s: %w", rcFile, err)
	}

	var kept []string

	for l := range strings.SplitSeq(string(raw), "\n") {
		if !slices.Contains(lines, strings.TrimSpace(l)) {
			kept = append(kept, l)
		}
	}

	return writeFile(path, strings.Join(kept, "\n"))
}
