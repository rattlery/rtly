package bazel

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/swap"
)

const (
	rcMark     = " # rtly"
	rattleFlag = "--override_module=rattle="
	// An rc file is a few lines, and an import may name anything.
	rcMost = 1 << 20
)

var errRCPath = errors.New("a path with a line break cannot be written to an rc file")

// ToolchainRC is what WriteToolchainRC did.
type ToolchainRC struct {
	// Import is the line .bazelrc needs before Bazel reads the file, or empty.
	Import string
	// Beaten is the rc file whose older line wins over this one, or empty.
	Beaten string
	Lines  int
	Cache  bool
	// Outside tells that the file is not below the project.
	Outside bool
}

// WriteToolchainRC puts the lines that make Bazel use the toolchain's workspace into file and
// rewrites only the lines it marked before. A file below project is never written through a link
// that leaves it.
func WriteToolchainRC(project, file, workspace string) (ToolchainRC, error) {
	var none ToolchainRC

	if strings.ContainsAny(workspace, "\r\n") {
		return none, errRCPath
	}

	abs, err := filepath.Abs(file)
	if err != nil {
		return none, fmt.Errorf("write %s: %w", file, err)
	}

	root, err := os.OpenRoot(project)
	if err != nil {
		return none, fmt.Errorf("write %s: %w", file, err)
	}

	defer func() { _ = root.Close() }() //nolint:errcheck // only read and written through

	rel, inside := inProject(project, abs)

	read, name := os.ReadFile, abs
	if inside {
		read, name = root.ReadFile, rel
	}

	old, err := readNamed(read, name)
	if err != nil {
		return none, fmt.Errorf("read %s: %w", file, err)
	}

	lines := []string{"common " + rcWord(rattleFlag+workspace)}
	reads := bazelReads(project)

	cache := !setsCache(ownText(append(rcReads(project, abs), reads...)), unmarked)
	if cache {
		lines = append(lines, strings.TrimSuffix(cacheLines, "\n"))
	}

	// swap.File follows a link, and readNamed has refused one that leaves the project.
	err = swapChanged(abs, old, marked(old, lines))
	if err != nil {
		return none, fmt.Errorf("write %s: %w", file, err)
	}

	got := ToolchainRC{
		Lines: len(lines), Cache: cache, Outside: !inside,
		Import: missingImport(project, abs, reads), Beaten: "",
	}
	got.Beaten = beatenBy(project, abs, workspace, got.Import)

	return got, nil
}

func swapChanged(path string, old, data []byte) error {
	if bytes.Equal(data, old) {
		return nil
	}

	return swap.File(path, data, filePerm) //nolint:wrapcheck // worded by the caller
}

// readNamed is the text of the file the user named, or none when it is not there.
func readNamed(read func(string) ([]byte, error), name string) ([]byte, error) {
	old, err := read(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read: %w", err)
	}

	return old, nil
}

type rcText struct {
	path string
	text []byte
}

// rcReads is the files at paths and those they import, as Bazel follows them, there or not.
func rcReads(project string, paths ...string) []rcText {
	var out []rcText

	seen := map[string]bool{filepath.Join(project, cacheFile): true}

	for len(paths) > 0 {
		path := filepath.Clean(paths[0])
		paths = paths[1:]

		if seen[path] {
			continue
		}

		seen[path] = true

		text := rcContent(path)
		out = append(out, rcText{path: path, text: text})

		for _, line := range importLine.FindAllStringSubmatch(string(text), -1) {
			paths = append(paths, imported(project, line))
		}
	}

	return out
}

// rcContent is the text of the rc file at path, or none when it cannot be one.
func rcContent(path string) []byte {
	info, err := os.Stat(path) //nolint:gosec // an rc file Bazel reads too
	if err != nil || !info.Mode().IsRegular() || info.Size() > rcMost {
		return nil
	}

	text, err := os.ReadFile(path) //nolint:gosec // an rc file Bazel reads too
	if err != nil {
		return nil
	}

	return text
}

// imported is the file that a match of importLine names.
func imported(project string, match []string) string {
	named := strings.ReplaceAll(strings.Trim(match[2], `"'`), "%workspace%", project)

	return from(project, named)
}

// beatenBy is the rc file whose line wins over the one just written to abs, or empty.
func beatenBy(project, abs, workspace, missing string) string {
	added := ""
	if missing != "" {
		added = abs
	}

	last := lastOverride(project, added)
	if names(last.line, rattleFlag+workspace) {
		return ""
	}

	return last.file
}

type rcLine struct{ file, line string }

// lastOverride is the rc file and the line of rtly that Bazel reads last for rattle: it takes
// an import where it stands, and the home file after the project's. unread is a file that
// .bazelrc does not import yet.
func lastOverride(project, unread string) rcLine {
	var last rcLine

	open := map[string]bool{}

	var walk func(path string)

	walk = func(path string) {
		path = filepath.Clean(path)
		if open[path] {
			return
		}

		open[path] = true
		defer delete(open, path)

		for line := range strings.SplitSeq(string(rcContent(path)), "\n") {
			match := importLine.FindStringSubmatch(line)

			switch {
			case match != nil:
				walk(imported(project, match))
			case isMarked(line) && names(line, rattleFlag):
				last = rcLine{file: path, line: line}
			default:
			}
		}
	}

	walk(filepath.Join(project, rcFile))

	if unread != "" {
		walk(unread)
	}

	home, err := os.UserHomeDir()
	if err == nil {
		walk(filepath.Join(home, rcFile))
	}

	return last
}

// bazelReads is what Bazel reads for the project: its .bazelrc, the home one and their imports.
func bazelReads(project string) []rcText {
	paths := []string{filepath.Join(project, rcFile)}

	home, err := os.UserHomeDir()
	if err == nil {
		paths = append(paths, filepath.Join(home, rcFile))
	}

	return rcReads(project, paths...)
}

func ownText(reads []rcText) []byte {
	parts := make([][]byte, 0, len(reads))
	for _, one := range reads {
		parts = append(parts, unmarked(one.text))
	}

	return bytes.Join(parts, nil)
}

// names tells that line holds word, however rcWord wrote it.
func names(line, word string) bool {
	return strings.Contains(strings.ReplaceAll(line, `\\`, `\`), word)
}

// ToolchainFile is the file through which rtly's lines give the project its Rattle, or empty,
// and whether they name workspace.
func ToolchainFile(project, workspace string) (string, bool) {
	last := lastOverride(project, "")

	return last.file, names(last.line, rattleFlag+workspace)
}

// PointingAt is the rc files of the project that name a folder in dirs.
func PointingAt(project string, dirs []string) []string {
	paths := []string{}

	entries, err := os.ReadDir(project)
	if err == nil {
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".bazelrc") {
				paths = append(paths, filepath.Join(project, entry.Name()))
			}
		}
	}

	var out []string

	for _, one := range append(bazelReads(project), rcReads(project, paths...)...) {
		text := string(one.text)
		if slices.ContainsFunc(dirs, func(dir string) bool {
			return names(text, rattleFlag+dir+string(filepath.Separator))
		}) && !slices.Contains(out, one.path) {
			out = append(out, one.path)
		}
	}

	return out
}

func inProject(project, abs string) (string, bool) {
	rel, inside := below(project, abs)

	// A home folder is no project, and its .bazelrc is often a link to a dotfiles repository.
	home, err := os.UserHomeDir()
	if err == nil && project == home && !IsProject(project) {
		return rel, false
	}

	return rel, inside
}

// below gives abs as a path in dir, when it is written as one or its folder leads there.
func below(dir, abs string) (string, bool) {
	rel, err := filepath.Rel(dir, abs)
	if err == nil && filepath.IsLocal(rel) {
		return rel, true
	}

	realDir, dirErr := filepath.EvalSymlinks(dir)
	parent, parentErr := filepath.EvalSymlinks(filepath.Dir(abs))

	if dirErr != nil || parentErr != nil {
		return "", false
	}

	rel, err = filepath.Rel(realDir, filepath.Join(parent, filepath.Base(abs)))

	return rel, err == nil && filepath.IsLocal(rel)
}

// missingImport is the line .bazelrc lacks, or empty when Bazel reads file as it is.
func missingImport(project, abs string, reads []rcText) string {
	mine, mineErr := os.Stat(abs)

	for _, one := range reads {
		if one.path == abs {
			return ""
		}

		info, err := os.Stat(one.path)
		if err == nil && mineErr == nil && os.SameFile(info, mine) {
			return ""
		}
	}

	rel, inside := below(project, abs)
	if inside {
		return "try-import " + rcWord("%workspace%/"+filepath.ToSlash(rel))
	}

	return "try-import " + rcWord(filepath.ToSlash(abs))
}

// rcWord quotes what Bazel's rc syntax would split or cut.
func rcWord(word string) string {
	if !strings.ContainsAny(word, " \t#\"'\\") {
		return word
	}

	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(word) + `"`
}

func isMarked(line string) bool {
	return strings.HasSuffix(strings.TrimRight(line, "\r\n"), rcMark)
}

// unmarked is text without the lines rtly marked, and ends in a line break.
func unmarked(text []byte) []byte {
	var out []byte

	for line := range strings.SplitAfterSeq(string(text), "\n") {
		if !isMarked(line) {
			out = append(out, line...)
		}
	}

	return append(out, '\n')
}

// marked puts lines where rtly's lines were, or at the end. Every other byte stays.
func marked(old []byte, lines []string) []byte {
	ending := "\n"

	crlf := bytes.Count(old, []byte("\r\n"))
	if crlf > 0 && crlf == bytes.Count(old, []byte("\n")) {
		ending = "\r\n"
	}

	var block, out strings.Builder

	for _, line := range lines {
		_, _ = block.WriteString(line + rcMark + ending)
	}

	placed := placeOver(&out, old, block.String())

	if !placed {
		tail := strings.TrimRight(string(old), "\r\n")

		if len(old) > 0 && !bytes.HasSuffix(old, []byte("\n")) {
			_, _ = out.WriteString(ending)
		}

		// A backslash would take the first line of rtly as more of the last one.
		if strings.HasSuffix(tail, `\`) {
			_, _ = out.WriteString(ending)
		}

		_, _ = out.WriteString(block.String())
	}

	return []byte(out.String())
}

// placeOver writes old with block where the marked lines were, and tells whether there were any.
func placeOver(out *strings.Builder, old []byte, block string) bool {
	placed := false

	for line := range strings.SplitAfterSeq(string(old), "\n") {
		switch {
		case !isMarked(line):
			_, _ = out.WriteString(line)
		case !placed:
			placed = true

			_, _ = out.WriteString(block)
		default:
		}
	}

	return placed
}
