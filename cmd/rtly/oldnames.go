package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/pkgdir"
	"github.com/rattlery/rtly/internal/say"
)

const oldLockLine = "rtly.lock still has the old names: rtly lock updates it."

var quotedName = regexp.MustCompile(`"([^"@]+)`)

type manifestName struct {
	Name string `json:"name"`
}

type manifestNames struct {
	Name string         `json:"name"`
	Deps []manifestName `json:"deps"`
}

func namesInFile(file string, data []byte) []string {
	if filepath.Base(file) == pack.ManifestFile {
		return namesInManifest(data)
	}

	var names []string

	for line := range strings.SplitSeq(string(data), "\n") {
		key, value, _ := strings.Cut(line, "=")

		switch key = strings.TrimSpace(key); {
		case filepath.Base(file) == lock.FileName && key == "name":
			name, err := strconv.Unquote(strings.TrimSpace(value))
			if err == nil {
				names = append(names, name)
			}
		case filepath.Base(file) == config.FileName && key == "dependencies":
			for _, found := range quotedName.FindAllStringSubmatch(value, -1) {
				names = append(names, found[1])
			}
		default:
		}
	}

	return names
}

func namesInManifest(data []byte) []string {
	var manifest manifestNames

	err := json.Unmarshal(data, &manifest)
	if err != nil {
		return nil
	}

	names := []string{manifest.Name}
	for _, dep := range manifest.Deps {
		names = append(names, dep.Name)
	}

	return names
}

func hasOldNames(file string, data []byte) bool {
	return slices.ContainsFunc(namesInFile(file, data), func(name string) bool {
		return lock.Moved(name) != name
	})
}

func hasFullNames(file string, data []byte) bool {
	return slices.ContainsFunc(namesInFile(file, data), func(name string) bool {
		return strings.HasPrefix(name, lock.ShortHost)
	})
}

func oldNameFiles(args []string) map[string][]byte {
	dirs := []string{"."}

	if args[0] == cmdInit {
		for _, arg := range args[1:] {
			info, err := os.Stat(arg)
			if err == nil && info.IsDir() {
				dirs = append(dirs, arg)
			}
		}
	}

	out := map[string][]byte{}

	for _, dir := range dirs {
		for _, name := range []string{lock.FileName, config.FileName, pack.ManifestFile} {
			file := filepath.Join(dir, name)

			data, err := os.ReadFile(file) //nolint:gosec // the project folder
			if err == nil && hasOldNames(file, data) {
				out[file] = data
			}
		}
	}

	return out
}

// sayRewritten names the files that had short names and were rewritten with full ones.
func sayRewritten(out io.Writer, before map[string][]byte) {
	var files []string

	for file, old := range before {
		data, err := os.ReadFile(file) //nolint:gosec // the project folder
		if err == nil && !bytes.Equal(old, data) && hasFullNames(file, data) {
			files = append(files, filepath.ToSlash(file))
		}
	}

	if len(files) == 0 {
		return
	}

	slices.Sort(files)

	them := "them"
	if len(files) == 1 {
		them = "it"
	}

	say.Printf(
		out,
		"Rewrote %s with full names: commit %s. rtly older than 0.13 cannot read %s "+
			"(colleagues and CI: rtly self update).\n",
		strings.Join(files, " and "), them, them,
	)
}

func sameButNames(before, after []byte) bool {
	old, oldErr := lock.Parse(before)
	next, nextErr := lock.Parse(after)

	return oldErr == nil && nextErr == nil && bytes.Equal(old.Encode(), next.Encode())
}

func movesInstalled(args []string) bool {
	if slices.Contains(args, flagCheck) || slices.Contains(args, flagDryRun) {
		return false
	}

	if args[0] == cmdAudit {
		return slices.Contains(args, flagFix)
	}

	return slices.Contains([]string{
		cmdAdd, cmdRemove, cmdUpdate, cmdLock, cmdFetch, cmdVendor, cmdVerify,
	}, args[0])
}

// adoptOld moves what an rtly before 0.13 installed to the full name, and drops its old folders.
func adoptOld() {
	file, err := lock.Read(".")
	if err != nil {
		return
	}

	for _, row := range file.Packages {
		short, found := strings.CutPrefix(row.Name, lock.ShortHost)
		if found {
			adopt(short, row.Name, row.Version)
		}
	}
}

func adopt(short, full, version string) {
	account, name := lock.SplitName(short)
	owner := filepath.Join(packagesDir, account)
	old := filepath.Join(owner, name)

	if pkgdir.Linked(owner) || pkgdir.Linked(old) {
		return
	}

	entries, err := os.ReadDir(old)
	if err != nil {
		return
	}

	fullOwner, _ := lock.SplitName(full)
	next := filepath.Join(packagesDir, filepath.FromSlash(full), version)

	if pkgdir.Unlink(".", fullOwner, name, version) != nil {
		return
	}

	_, err = os.Stat(next)
	if err != nil {
		if os.MkdirAll(filepath.Dir(next), newDirPerm) != nil ||
			os.Rename(filepath.Join(old, version), next) != nil {
			return
		}
	}

	removeVersions(account, name, entries)

	// Both fail, as they must, when something rtly did not make is still inside.
	_ = os.Remove(old)   //nolint:errcheck // not empty
	_ = os.Remove(owner) //nolint:errcheck // not empty
}

func removeVersions(account, name string, entries []os.DirEntry) {
	for _, entry := range entries {
		if entry.IsDir() && lock.VersionRE.MatchString(entry.Name()) {
			_ = pkgdir.Remove(".", account, name, entry.Name()) //nolint:errcheck // a leftover only
		}
	}
}

// tended runs a command and takes what an older rtly left in the project along.
func tended(args []string, stderr io.Writer, run func() error) error {
	oldFiles := oldNameFiles(args)

	moves := movesInstalled(args)
	if moves {
		adoptOld()
	}

	err := run()

	if moves {
		adoptOld()
	}

	sayRewritten(stderr, oldFiles)

	return err
}
