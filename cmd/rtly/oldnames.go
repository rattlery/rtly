package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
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
	"github.com/rattlery/rtly/internal/swap"
)

var errNotPlain = errors.New("not a plain file")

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
	data, err := swap.Text(data)

	return err == nil && slices.ContainsFunc(namesInFile(file, data), func(name string) bool {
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
func sayRewritten(out io.Writer, verb string, before map[string][]byte) {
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
		"%s %s with full names: commit %s. rtly older than 0.13 cannot read %s "+
			"(colleagues and CI: rtly self update).\n",
		verb, strings.Join(files, " and "), them, them,
	)
}

// sayUnread names a manifest that rtly lock had to leave with short names.
func sayUnread(out io.Writer) {
	data, err := pack.ReadManifest(".")
	if err == nil && hasOldNames(pack.ManifestFile, data) {
		say.Printf(out, "Warning: %s still has short names, and rtly cannot read it: "+
			"write them in full by hand.\n", pack.ManifestFile)
	}
}

// sayOldLock ends a command that only reads with the command that writes the full names.
func sayOldLock(command string, out io.Writer) {
	if !slices.Contains([]string{cmdList, cmdTree, cmdAudit}, command) {
		return
	}

	data, err := os.ReadFile(lock.FileName)
	if err == nil && hasOldNames(lock.FileName, data) {
		say.Printf(out, "%s\n", oldLockLine)
	}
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

	if args[0] == cmdAudit || args[0] == cmdTidy {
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

	if slices.ContainsFunc([]string{packagesDir, owner, old}, pkgdir.Linked) {
		return
	}

	// Only the version rtly.lock names is known to be one that rtly installed.
	from := filepath.Join(old, version)

	info, err := os.Lstat(from)
	if err != nil || !info.IsDir() {
		return
	}

	fullOwner, _ := lock.SplitName(full)
	next := filepath.Join(packagesDir, filepath.FromSlash(full), version)

	if pkgdir.Unlink(".", fullOwner, name, version) != nil {
		return
	}

	_, err = os.Stat(next)
	if err != nil {
		if os.MkdirAll(filepath.Dir(next), newDirPerm) != nil || os.Rename(from, next) != nil {
			return
		}
	} else if sameTree(from, next) {
		_ = pkgdir.Remove(".", account, name, version) //nolint:errcheck // a leftover only
	}

	// Both fail, as they must, when something rtly did not make is still inside.
	_ = os.Remove(old)   //nolint:errcheck // not empty
	_ = os.Remove(owner) //nolint:errcheck // not empty
}

func sameTree(left, right string) bool {
	one, oneErr := treeOf(left)
	two, twoErr := treeOf(right)

	return oneErr == nil && twoErr == nil && maps.Equal(one, two)
}

// treeOf maps each path below dir to its content, and fails on anything but files and folders.
func treeOf(dir string) (map[string]string, error) {
	found := map[string]string{}
	files := os.DirFS(dir)

	visit := func(path string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case entry.IsDir():
			found[path+"/"] = ""

			return nil
		case !entry.Type().IsRegular():
			return errNotPlain
		}

		data, err := fs.ReadFile(files, path)
		found[path] = string(data)

		return err //nolint:wrapcheck // only compared with nil
	}

	return found, fs.WalkDir(files, ".", visit) //nolint:wrapcheck // only compared with nil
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

	sayRewritten(stderr, "Rewrote", oldFiles)

	return err
}
