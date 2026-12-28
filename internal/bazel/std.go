package bazel

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/config"
)

const (
	stdFile   = ".rtly/std.bazelrc"
	stdImport = "try-import %workspace%/" + stdFile
	stdShown  = "~/.cache/rtly/std/"
)

var (
	diskRC   = regexp.MustCompile(`(?m)^[^#\n]*--disk_cache\b`)
	remoteRC = regexp.MustCompile(`(?m)^[^#\n]*--remote_cache\b`)
	// Bazel ranks these above common lines, and reads the home rc after the project's.
	beatsStd = regexp.MustCompile(`(?m)^[ \t]*(build|test)[ \t][^#\n]*--(no)?disk_cache\b`)
)

var stdLine = regexp.MustCompile(`(?m)^build --disk_cache=` + regexp.QuoteMeta(stdShown) +
	`([^/\s]+)\r?$`)

// StdDir is the folder for one toolchain's proved standard library, or "" without a home
// folder. With version "" it is the folder that holds them all.
func StdDir(version string) string {
	home, err := AccountHome()
	if err != nil || home == "" {
		return ""
	}

	return filepath.Join(home, ".cache", "rtly", "std", version)
}

// StdVersion is the toolchain version whose standard library the project's rc files take, or "".
func StdVersion(dir string) string {
	text, err := os.ReadFile(filepath.Join(dir, rcFile)) //nolint:gosec // the project folder
	if err != nil || !slices.Contains(rcLines(text), stdImport) {
		return ""
	}

	found := stdLine.FindSubmatch(rcContent(filepath.Join(dir, stdFile)))
	if len(found) < 2 || !config.ValidVersion(string(found[1])) {
		return ""
	}

	return string(found[1])
}

func rcLines(text []byte) []string {
	return strings.Split(strings.ReplaceAll(string(text), "\r", ""), "\n")
}

// OtherCaches is what the user's rc files already say about caches.
type OtherCaches struct{ Disk, Remote, Beaten bool }

// UseStd makes the project's builds use the library of version.
func UseStd(dir, version string) (OtherCaches, error) {
	var none OtherCaches

	root, err := os.OpenRoot(dir)
	if err != nil {
		return none, fmt.Errorf("write %s: %w", stdFile, err)
	}

	defer func() { _ = root.Close() }() //nolint:errcheck // only written through

	// No size limit: a trim could cut the library while its marker still calls it whole.
	lines := "build --disk_cache=" + stdShown + version + "\n" +
		"test --disk_cache=" + stdShown + version + "\n"

	err = root.MkdirAll(filepath.Dir(stdFile), dirPerm)
	if err == nil {
		err = root.WriteFile(stdFile, []byte(lines), filePerm)
	}

	if err != nil {
		return none, fmt.Errorf("write %s: %w", stdFile, err)
	}

	text, err := readNamed(root.ReadFile, rcFile)
	if err != nil {
		return none, err
	}

	rest := withoutStd(text)
	own := otherCaches(unmarked(rest))

	ending := "\n"
	if strings.Contains(string(rest), "\r\n") {
		ending = "\r\n"
	}

	// Last, so that it wins over the lines above it.
	out := string(rest)
	if out != "" && !strings.HasSuffix(out, "\n") {
		out += ending
	}

	// A backslash would take this line as more of the last one.
	if strings.HasSuffix(strings.TrimRight(out, "\r\n"), `\`) {
		out += ending
	}

	return own, WriteRC(dir, []byte(out+stdImport+ending))
}

func otherCaches(project []byte) OtherCaches {
	home := homeRC()
	all := slices.Concat(project, []byte("\n"), home, []byte("\n"), rcContent(systemRC))

	return OtherCaches{
		Disk:   diskRC.Match(all),
		Remote: remoteRC.Match(all),
		Beaten: beatsStd.Match(home),
	}
}

func homeRC() []byte {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}

	return rcContent(filepath.Join(home, rcFile))
}

func withoutStd(text []byte) []byte {
	var out []byte

	for line := range strings.SplitAfterSeq(string(text), "\n") {
		if strings.TrimRight(line, "\r\n") != stdImport {
			out = append(out, line...)
		}
	}

	return out
}

// DropStd takes the project's line and file away again.
func DropStd(dir string) error {
	text, err := os.ReadFile(filepath.Join(dir, rcFile)) //nolint:gosec // the project folder
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read %s: %w", rcFile, err)
	}

	if rest := withoutStd(text); len(rest) != len(text) {
		err = WriteRC(dir, rest)
		if err != nil {
			return err
		}
	}

	err = os.Remove(filepath.Join(dir, stdFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", stdFile, err)
	}

	return nil
}
