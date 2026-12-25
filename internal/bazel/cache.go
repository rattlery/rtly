package bazel

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	cacheFile   = ".rtly/bazelrc"
	cacheImport = "try-import %workspace%/" + cacheFile
	// CacheShown is how the folder is written: Bazel expands the ~, so no home folder is committed.
	CacheShown = "~/.cache/rtly/bazel-disk"
	cacheLines = "common --disk_cache=" + CacheShown + "\n"
	// CacheLimitGB holds two toolchains' standard libraries, about 7 GB each, beside the projects' own outputs.
	CacheLimitGB = 20
	CacheLimit   = int64(CacheLimitGB) << 30
	trimStamp    = "rtly-trimmed"
	proofStamp   = "rtly-proved-"
	// A Bazel build touches what it reads, so an entry this old is in no build that runs now.
	cacheIdle = 24 * time.Hour
	systemRC  = "/etc/bazel.bazelrc"
	dirPerm   = 0o750
)

// CacheState says what ShareCache did with the project.
type CacheState int

const (
	CacheOff CacheState = iota
	CacheOn
	CacheNew
)

// RCEdit says whether ShareCache may change .bazelrc.
type RCEdit int

const (
	AddImport RCEdit = iota
	KeepRC
)

// Usage is what a disk cache holds.
type Usage struct {
	Files int
	Bytes int64
}

var ownCache = regexp.MustCompile(`(?m)^[^#\n]*--(disk_cache|remote_cache)\b`)

// AccountHome is the home Bazel expands ~ to, which HOME does not move. A test points it elsewhere.
var AccountHome = func() (string, error) { //nolint:gochecknoglobals // see above
	account, err := user.Current()
	if err != nil {
		return "", fmt.Errorf("find your home folder: %w", err)
	}

	return account.HomeDir, nil
}

// ShareCache points the project's Bazel at the disk cache all projects share, unless an rc file
// sets a cache already. It returns the line it adds to .bazelrc, also when it cannot write it.
// With KeepRC it leaves .bazelrc alone and only serves a project that imports the line already.
func ShareCache(dir string, change RCEdit) ([]string, CacheState, error) {
	text, err := os.ReadFile(filepath.Join(dir, rcFile)) //nolint:gosec // the project folder
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, CacheOff, fmt.Errorf("read %s: %w", rcFile, err)
	}

	imports := slices.Contains(
		strings.Split(strings.ReplaceAll(string(text), "\r", ""), "\n"),
		cacheImport,
	)

	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, CacheOff, fmt.Errorf("write %s: %w", cacheFile, err)
	}

	defer func() { _ = root.Close() }() //nolint:errcheck // only written through

	if setsCache(text, bytes.Clone) {
		return nil, CacheOff, dropCacheRC(root)
	}

	if change == KeepRC && !imports {
		return nil, CacheOff, nil
	}

	state, err := writeCacheRC(root)
	if err != nil || imports {
		return nil, state, err
	}

	// First, so that any line of the user's below it wins.
	return []string{cacheImport}, state, WriteRC(dir, append([]byte(cacheImport+"\n"), text...))
}

func dropCacheRC(root *os.Root) error {
	err := root.Remove(cacheFile)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", cacheFile, err)
	}

	return nil
}

func writeCacheRC(root *os.Root) (CacheState, error) {
	state := CacheOn

	_, err := root.Stat(cacheFile)
	if errors.Is(err, os.ErrNotExist) {
		state = CacheNew
	}

	err = root.MkdirAll(filepath.Dir(cacheFile), dirPerm)
	if err == nil {
		err = root.WriteFile(cacheFile, []byte(cacheLines), filePerm)
	}

	if err != nil {
		return CacheOff, fmt.Errorf("write %s: %w", cacheFile, err)
	}

	return state, nil
}

// setsCache looks in the project's rc text, the home rc and the system rc, each as seen by see.
func setsCache(project []byte, see func([]byte) []byte) bool {
	paths := []string{systemRC}

	home, err := os.UserHomeDir()
	if err == nil {
		paths = append(paths, filepath.Join(home, rcFile))
	}

	return ownCache.Match(project) || slices.ContainsFunc(paths, func(path string) bool {
		text, readErr := os.ReadFile(path) //nolint:gosec // an rc file Bazel reads too

		return readErr == nil && ownCache.Match(see(text))
	})
}

// CacheDir is the shared disk cache, or "" when the account has no home folder.
func CacheDir() string {
	home, err := AccountHome()
	if err != nil || home == "" {
		return ""
	}

	return filepath.Join(home, ".cache", "rtly", "bazel-disk")
}

// OwnCacheDir is CacheDir, or "" when the home or system rc file sets a cache or turns it off.
func OwnCacheDir() string {
	if setsCache(nil, bytes.Clone) {
		return ""
	}

	return CacheDir()
}

var (
	errOwner = errors.New("it belongs to another user")
	errOpen  = errors.New("anyone on this machine can write to it")
)

// distrust says why a folder of proofs cannot be trusted.
func distrust(mode fs.FileMode, owner, self int) error {
	if owner != self {
		return errOwner
	}

	if mode.Perm()&0o002 != 0 {
		return errOpen
	}

	return nil
}

// Writable makes the folders of a disk cache, checks who can write them and tries a file in each.
func Writable(dir string) error {
	for _, folder := range []string{dir, filepath.Join(dir, "ac"), filepath.Join(dir, "cas")} {
		err := os.MkdirAll(folder, dirPerm)
		if err != nil {
			return fmt.Errorf("make the folder: %w", err)
		}

		info, err := os.Stat(folder)
		if err != nil {
			return fmt.Errorf("look at the folder: %w", err)
		}

		owner, known := ownerOf(info)
		if known {
			err = distrust(info.Mode(), owner, os.Geteuid())
			if err != nil {
				return err
			}
		}

		probe, err := os.CreateTemp(folder, "rtly-probe-")
		if err != nil {
			return fmt.Errorf("write there: %w", err)
		}

		_, err = probe.WriteString("x")

		err = errors.Join(err, probe.Close(), os.Remove(probe.Name()))
		if err != nil {
			return fmt.Errorf("write there: %w", err)
		}
	}

	return nil
}

// ProofStamp marks in dir that a build with this toolchain has finished.
func ProofStamp(dir, toolchain string) string {
	sum := sha256.Sum256([]byte(toolchain))

	return filepath.Join(dir, proofStamp+hex.EncodeToString(sum[:8]))
}

type cacheEntry struct {
	used time.Time
	path string
	size int64
}

// cacheEntries lists Bazel's two stores. What cannot be read is left out.
func cacheEntries(dir string) []cacheEntry {
	var entries []cacheEntry

	for _, store := range []string{"ac", "cas"} {
		//nolint:errcheck // the callback returns no error
		_ = filepath.WalkDir(
			filepath.Join(dir, store),
			func(path string, found fs.DirEntry, err error) error {
				if err != nil || !found.Type().IsRegular() {
					return nil //nolint:nilerr // left out
				}

				info, err := found.Info()
				if err == nil {
					entries = append(
						entries,
						cacheEntry{used: info.ModTime(), path: path, size: info.Size()},
					)
				}

				return nil
			},
		)
	}

	return entries
}

func usageOf(entries []cacheEntry) Usage {
	usage := Usage{Files: len(entries), Bytes: 0}
	for _, one := range entries {
		usage.Bytes += one.size
	}

	return usage
}

// CacheUse counts what the disk cache in dir holds.
func CacheUse(dir string) Usage { return usageOf(cacheEntries(dir)) }

// trimDue marks dir as trimmed now, unless it was in the last day or does not exist.
func trimDue(dir string, now time.Time) bool {
	stamp := filepath.Join(dir, trimStamp)

	info, err := os.Stat(stamp)
	if err == nil && now.Sub(info.ModTime()) < cacheIdle {
		return false
	}

	err = os.WriteFile(stamp, nil, filePerm)
	if err == nil {
		err = os.Chtimes(stamp, now, now)
	}

	return err == nil
}

// TrimCache removes the entries used longest ago until dir holds limit bytes, at most once a day.
func TrimCache(dir string, limit int64, now time.Time) {
	if !trimDue(dir, now) {
		return
	}

	entries := cacheEntries(dir)
	total := usageOf(entries).Bytes

	slices.SortFunc(entries, func(a, b cacheEntry) int {
		return cmp.Or(a.used.Compare(b.used), strings.Compare(a.path, b.path))
	})

	for _, one := range entries {
		if total <= limit || now.Sub(one.used) < cacheIdle {
			return
		}

		// A build that read it since the walk has touched it.
		info, err := os.Lstat(one.path)
		if err == nil && info.ModTime().Equal(one.used) && os.Remove(one.path) == nil {
			total -= one.size
		}
	}
}

// ClearCache empties the disk cache in dir and says what it held.
func ClearCache(dir string) (Usage, error) {
	usage := CacheUse(dir)

	stamps, err := filepath.Glob(filepath.Join(dir, proofStamp+"*"))
	if err != nil {
		return usage, fmt.Errorf("clean the Bazel cache: %w", err)
	}

	names := []string{"ac", "cas", "gc", "tmp", trimStamp}
	for _, stamp := range stamps {
		names = append(names, filepath.Base(stamp))
	}

	for _, name := range names {
		err := os.RemoveAll(filepath.Join(dir, name))
		if err != nil {
			return usage, fmt.Errorf("clean the Bazel cache: %w", err)
		}
	}

	return usage, nil
}
