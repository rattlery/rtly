package claims

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/toolchain"
)

// Link is the path rtly puts in a project's override: a link there follows the toolchain.
const Link = ".rtly/rattle"

var (
	localOverride = regexp.MustCompile(`\blocal_path_override\s*\([^)]*\)`)
	ofRattle      = regexp.MustCompile(`\bmodule_name\s*=\s*["']rattle["']`)
	pathAttr      = regexp.MustCompile(`\bpath\s*=\s*["']([^"']*)["']`)
	lineComment   = regexp.MustCompile(`(?m)#.*$`)
)

type override struct {
	path           string
	line, from, to int
}

// rattleLine finds the override of rattle in dir's MODULE.bazel.
func rattleLine(dir string) (override, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, moduleFile)) //nolint:gosec // the project
	if err != nil {
		return override{path: "", line: 0, from: 0, to: 0}, false
	}

	// Comments become spaces, so every offset stays.
	code := lineComment.ReplaceAllFunc(raw, func(found []byte) []byte {
		return bytes.Repeat([]byte(" "), len(found))
	})

	for _, call := range localOverride.FindAllIndex(code, -1) {
		text := code[call[0]:call[1]]
		if !ofRattle.Match(text) {
			continue
		}

		at := pathAttr.FindSubmatchIndex(text)
		if at == nil {
			continue
		}

		from, end := call[0]+at[2], call[0]+at[3]

		return override{
			path: string(
				raw[from:end],
			),
			line: bytes.Count(raw[:from], []byte("\n")) + 1,
			from: from,
			to:   end,
		}, true
	}

	return override{path: "", line: 0, from: 0, to: 0}, false
}

// written tells that rtly toolchain install printed this path: a workspace of its own.
func written(home, path string) bool {
	rel, err := filepath.Rel(filepath.Join(home, "workspaces"), filepath.FromSlash(path))

	return err == nil && filepath.IsAbs(filepath.FromSlash(path)) && filepath.IsLocal(rel) &&
		filepath.Base(rel) == "rattle"
}

// Trusted tells that a resolved folder is a rattle module rtly installed, or the one in RATTLE_HOME.
func Trusted(folder string) bool {
	if own := OwnRattle(); own != "" && folder == folderOf("", own) {
		return true
	}

	home, err := toolchain.DefaultRoot()
	if err != nil {
		return false
	}

	rel, err := filepath.Rel(folderOf(home, "workspaces"), folder)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}

	installed, err := filepath.Match(filepath.Join("*", "rattle"), rel)

	return err == nil && installed
}

// ownPath tells that rtly wrote this override, as Link or as the workspace itself.
func ownPath(path string) bool {
	if path == Link {
		return true
	}

	home, err := toolchain.DefaultRoot()

	return err == nil && written(home, path)
}

func folderOf(dir, path string) string {
	folder := filepath.FromSlash(path)
	if !filepath.IsAbs(folder) {
		folder = filepath.Join(dir, folder)
	}

	resolved, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return folder
	}

	return resolved
}

// Uses tells that dir's override leads into folder.
func Uses(dir, folder string) bool {
	line, found := rattleLine(dir)
	if !found {
		return false
	}

	rel, err := filepath.Rel(folderOf(dir, folder), folderOf(dir, line.path))

	return err == nil && filepath.IsLocal(rel)
}

func overrideText(path string) string {
	return fmt.Sprintf("local_path_override(module_name = \"rattle\", path = %q)", path)
}

// BuildSteps is the command still needed before Bazel builds the project in dir, or
// empty, and whether the project uses Rattle at all.
func BuildSteps(dir string) (string, bool) {
	step, uses := installSteps(dir)
	if step == "" || !agent.LocalCompiler() {
		return step, uses
	}

	if OwnRattle() == "" {
		return "export RATTLE_HOME=<the folder that holds your Rattle build>", uses
	}

	return "", uses
}

func installSteps(dir string) (string, bool) {
	line, found := rattleLine(dir)

	switch {
	case !found && !NeedsOverride(dir):
		return "", false
	case servedRC(dir):
		return "", true
	case found && !ownPath(line.path):
		return "rtly toolchain install --bazelrc user.bazelrc", true
	case found:
		_, err := os.Stat(filepath.Join(folderOf(dir, line.path), moduleFile))
		if err == nil {
			return "", true
		}
	default:
	}

	return "rtly toolchain install", true
}

// servedRC tells that an rc file already hands Bazel the installed Rattle.
func servedRC(dir string) bool {
	want := OwnRattle()
	if want == "" {
		home, err := toolchain.DefaultRoot()
		if err != nil {
			return false
		}

		want, err = toolchain.Workspace(home)
		if err != nil || want == "" {
			return false
		}
	}

	_, served := bazel.ToolchainFile(dir, want)

	return served
}

// UseToolchain points dir's override at workspace through Link. It changes a line only when
// rtly wrote it, and says what it did or what is left to do.
func UseToolchain(dir, home, workspace, pin string) ([]string, error) {
	line, found := rattleLine(dir)

	if !found && !NeedsOverride(dir) {
		return nil, nil
	}

	if found && line.path != Link {
		notes, done := asItStands(dir, home, workspace, pin, line.path)
		if done {
			return notes, nil
		}
	}

	err := link(dir, workspace)
	if err != nil {
		return nil, fmt.Errorf("%w. The line for MODULE.bazel that works without the link is %s",
			err, overrideText(workspace))
	}

	notes := ignoreLink(dir)

	if !found || line.path == Link {
		return notes, nil
	}

	changed, err := relink(dir, line)

	return append(notes, changed...), err
}

// asItStands tells that the line stays, since the user wrote it.
func asItStands(dir, home, workspace, pin, path string) ([]string, bool) {
	if written(home, path) {
		return nil, false
	}

	if note := compare(dir, home, pin, workspace); note != "" {
		return []string{note}, true
	}

	return nil, true
}

// ignoreLink keeps bazel build //... out of the folder that holds Link.
func ignoreLink(dir string) []string {
	lines, err := bazel.Ignore(dir, filepath.Dir(Link))
	if err == nil {
		return nil
	}

	return []string{fmt.Sprintf("Warning: %v, so add this line to %s: %s",
		err, bazel.IgnoreFile, strings.Join(lines, " "))}
}

// Unlinked tells that dir's override names Link and no toolchain is behind it.
func Unlinked(dir string) bool {
	line, found := rattleLine(dir)
	if !found || line.path != Link {
		return false
	}

	_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(Link), "MODULE.bazel"))

	return err != nil
}

// relink puts Link in place of the path rtly wrote.
func relink(dir string, line override) ([]string, error) {
	name := filepath.Join(dir, moduleFile)

	raw, err := os.ReadFile(name) //nolint:gosec // the project
	if err == nil {
		//nolint:gosec // the project's own file, which keeps its mode
		err = os.WriteFile(
			name,
			slices.Concat(raw[:line.from], []byte(Link), raw[line.to:]),
			programPerm,
		)
	}

	if err != nil {
		return nil, fmt.Errorf("could not change %s line %d: %w", moduleFile, line.line, err)
	}

	return []string{fmt.Sprintf(
		"Changed %s line %d to path = %q, so it stays right after the next toolchain change. "+
			"Each machine that builds with it runs rtly toolchain install once",
		moduleFile, line.line, Link,
	)}, nil
}

// link makes dir's Link lead to workspace, and keeps git out of it.
func link(dir, workspace string) error {
	path := filepath.Join(dir, filepath.FromSlash(Link))

	info, err := os.Lstat(path)
	if err == nil && info.Mode()&os.ModeSymlink == 0 {
		return fmt.Errorf("%w: %s is not a link, so it was left as it is", errNotLinked, Link)
	}

	err = os.MkdirAll(filepath.Dir(path), buildDirPerm)
	if err != nil {
		return fmt.Errorf("%w: %w", errNotLinked, err)
	}

	fetch.IgnoreInstalled(dir)

	next := path + ".new"
	_ = os.Remove(next) //nolint:errcheck // usually not there

	err = os.Symlink(workspace, next)
	if err == nil {
		err = os.Rename(next, path)
	}

	if err != nil {
		return fmt.Errorf("%w: %w", errNotLinked, err)
	}

	return nil
}

var errNotLinked = errors.New("could not link " + Link)

// Mismatch says in one line that dir's override builds with another Rattle than the toolchain
// that is installed, or nothing.
func Mismatch(dir, home, pin string) string {
	want := OwnRattle()
	if want == "" && !agent.LocalCompiler() {
		var err error

		want, err = toolchain.Workspace(home)
		if err != nil {
			want = ""
		}
	}

	return compare(dir, home, pin, want)
}

// projectLine is the override of the Bazel workspace that dir is in, and that folder.
func projectLine(dir string) (string, override, bool) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", override{path: "", line: 0, from: 0, to: 0}, false
	}

	root, err := core.Workspace(abs)
	if err != nil {
		root = abs
	}

	line, found := rattleLine(root)

	return root, line, found
}

func compare(dir, home, pin, want string) string {
	root, line, found := projectLine(dir)
	if !found {
		return ""
	}

	ours := line.path == Link || written(home, line.path)
	folder := folderOf(root, line.path)
	where := fmt.Sprintf("%s line %d", moduleFile, line.line)

	// The notes below end in an install, which the user's own compiler rules out.
	if agent.LocalCompiler() {
		return ownNote(root, home, where, want, line)
	}

	_, statErr := os.Stat(filepath.Join(folder, "build", "rattle"))

	if statErr != nil && ours {
		return goneNote(root, line.path, where, want != "")
	}

	if settled(root, folder, want) {
		return ""
	}

	if ours {
		return stale(home, pin, where, folder, want)
	}

	_, served := bazel.ToolchainFile(root, want)
	if served || sameCompiler(folder, want) {
		return ""
	}

	return fmt.Sprintf("%s points rattle at %s, not at the installed toolchain. To use that one "+
		"and leave MODULE.bazel as it is, run rtly toolchain install --bazelrc user.bazelrc: it "+
		"writes lines marked # rtly into user.bazelrc and prints the line .bazelrc needs. "+
		"Delete those lines to undo", where, line.path)
}

// ownNote is all there is to say about an override while only the user's own compiler counts.
// settled tells that there is no other toolchain to name, or that the line leads to it.
func settled(root, folder, want string) bool {
	return want == "" || folder == folderOf(root, want)
}

func ownNote(root, home, where, want string, line override) string {
	_, err := os.Stat(filepath.Join(folderOf(root, line.path), "build", "rattle"))
	if err == nil || want != "" || (line.path != Link && !written(home, line.path)) {
		return ""
	}

	return where + " names a toolchain folder that is not here, so bazel cannot build: " + SetOwn
}

func goneNote(root, path, where string, installed bool) string {
	// rtly writes Link itself, and only x86-64 Linux has a toolchain to put there.
	if path == Link && !onLinux() {
		return ""
	}

	return where + " names a toolchain folder that is not here, so bazel cannot build: " +
		missingAdvice(root, path, installed)
}

func missingAdvice(root, path string, installed bool) string {
	locks := slices.ContainsFunc([]string{lock.FileName, config.FileName}, func(name string) bool {
		_, err := os.Stat(filepath.Join(root, name))

		return err == nil
	})
	if path == Link && locks && onLinux() {
		step := "rtly fetch"

		_, err := os.Stat(filepath.Join(root, lock.FileName))
		if err != nil {
			step = "rtly lock"
		}

		return cloneAdvice(step, lockedHere(root), installed)
	}

	return getToolchain()
}

func lockedHere(root string) bool {
	_, statErr := os.Stat(filepath.Join(root, lock.FileName))
	file, err := lock.Read(root)

	return statErr == nil && err == nil && fetch.AllInstalled(root, file)
}

func cloneAdvice(step string, packages, installed bool) string {
	switch {
	case installed:
		return "run " + step
	case packages:
		return "the Rattle toolchain is not installed, so run rtly toolchain install"
	default:
		return "the packages and the Rattle toolchain are not installed, " +
			"so run " + step + ", then rtly toolchain install"
	}
}

func onLinux() bool { return runtime.GOOS == "linux" && runtime.GOARCH == "amd64" }

func getToolchain() string {
	if !onLinux() {
		return "building needs x86-64 Linux"
	}

	return "run rtly toolchain install"
}

// stale is for a line of rtly's own, which a pin may keep on an older toolchain.
func stale(home, pin, where, folder, want string) string {
	have := toolchain.VersionOf(home, folder)
	if pin != "" && have == pin {
		return ""
	}

	return fmt.Sprintf("%s builds with Rattle toolchain %s, and %s is installed: "+
		"run rtly toolchain install here to switch this project",
		where, versionWord(have), versionWord(toolchain.VersionOf(home, want)))
}

func sameCompiler(folder, want string) bool {
	one, oneErr := fileHash(filepath.Join(folder, "build", "rattle"), "rattle")
	two, twoErr := fileHash(filepath.Join(want, "build", "rattle"), "rattle")

	return oneErr == nil && twoErr == nil && one == two
}

func versionWord(version string) string {
	if version == "" {
		return "another version"
	}

	return version
}
