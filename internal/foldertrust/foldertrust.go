// Package foldertrust keeps the folders a person has trusted, in their own config folder.
package foldertrust

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/projlock"
)

const (
	fileName  = "trusted-folders.json"
	dirMode   = 0o700
	mostLinks = 40
)

var (
	errLoop      = errors.New("too many links on the way")
	errNotFolder = errors.New("not a folder")
)

// File is where the list is kept.
func File() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("finding your config folder: %w", err)
	}

	return filepath.Join(dir, "rtly", fileName), nil
}

// List is the trusted folders, none when there is no list yet.
func List() ([]string, error) {
	name, err := File()
	if err != nil {
		return nil, err
	}

	data, err := os.ReadFile(name) //nolint:gosec // rtly's own file
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	var folders []string
	if err == nil {
		err = json.Unmarshal(data, &folders)
	}

	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}

	return folders, nil
}

// Covers says that the folder is trusted, or lies inside one that is. Every doubt is a no.
func Covers(folder string) bool {
	folders, err := List()
	if err != nil {
		return false
	}

	found, err := resolve(folder)

	return err == nil && covering(found, folders) != ""
}

// Change is what Add or Remove did.
type Change struct {
	Folder string
	Cover  string
	Done   bool
}

// Add trusts a folder.
func Add(ctx context.Context, folder string) (Change, error) {
	none := Change{Folder: "", Cover: "", Done: false}

	found, err := resolve(folder)
	if err == nil {
		var info fs.FileInfo

		info, err = os.Lstat(found)
		if err == nil && !info.IsDir() {
			err = errNotFolder
		}
	}

	if err != nil {
		return none, shownError{fmt.Errorf("trust %s: %w", folder, err)}
	}

	release, err := alone(ctx)
	if err != nil {
		return none, err
	}

	defer release()

	folders, err := List()
	if err != nil {
		return none, err
	}

	if slices.ContainsFunc(folders, func(one string) bool { return same(one, found) }) {
		return Change{Folder: found, Cover: "", Done: false}, nil
	}

	return Change{Folder: found, Cover: "", Done: true}, save(append(folders, found))
}

// Remove takes a folder off the list.
func Remove(ctx context.Context, folder string) (Change, error) {
	none := Change{Folder: "", Cover: "", Done: false}

	found, err := resolve(folder)
	if err != nil {
		found, err = filepath.Abs(folder)
	}

	if err != nil {
		return none, shownError{fmt.Errorf("untrust %s: %w", folder, err)}
	}

	release, err := alone(ctx)
	if err != nil {
		return none, err
	}

	defer release()

	folders, err := List()
	if err != nil {
		return none, err
	}

	kept := slices.DeleteFunc(slices.Clone(folders), func(one string) bool {
		return one == found || same(one, found)
	})
	change := Change{Folder: found, Cover: covering(found, kept), Done: len(kept) < len(folders)}

	if !change.Done {
		return change, nil
	}

	return change, save(kept)
}

// alone holds off other writers, so that none saves a list it read before this change.
func alone(ctx context.Context) (func(), error) {
	name, err := File()
	if err != nil {
		return nil, err
	}

	err = os.MkdirAll(filepath.Dir(name), dirMode)
	if err != nil {
		return nil, fmt.Errorf("saving %s: %w", name, err)
	}

	release, err := projlock.Take(ctx, name+".lock", "rtly editor", func(string) {})
	if err != nil {
		return nil, fmt.Errorf("saving %s: %w", name, err)
	}

	return release, nil
}

type shownError struct{ err error }

func (e shownError) Error() string { return Shown(e.err.Error()) }

func (e shownError) Unwrap() error { return e.err }

// covering is the listed folder that found is or lies in. Folders are compared as the file system
// knows them, so letter case follows it and a shared prefix of names counts for nothing.
func covering(found string, folders []string) string {
	for _, folder := range folders {
		trusted, ok := listed(folder)
		if !ok {
			continue
		}

		if within(found, trusted) {
			return folder
		}
	}

	return ""
}

// listed is the folder of an entry, unless a link has taken its place since it was trusted.
func listed(folder string) (fs.FileInfo, bool) {
	found, err := resolve(folder)
	if err != nil || found != folder {
		return nil, false
	}

	info, err := os.Lstat(folder)

	return info, err == nil && info.IsDir()
}

func same(one, other string) bool {
	first, firstErr := os.Lstat(one)
	second, secondErr := os.Lstat(other)

	return firstErr == nil && secondErr == nil && os.SameFile(first, second)
}

// resolve follows every link on the way, also a Windows junction, which filepath.EvalSymlinks
// leaves standing.
func resolve(path string) (string, error) {
	if !filepath.IsAbs(path) || runtime.GOOS == "windows" {
		whole, err := filepath.Abs(path)
		if err != nil {
			return "", fmt.Errorf("resolve %s: %w", path, err)
		}

		path = whole
	}

	way := walk{done: root(path), rest: parts(path[len(filepath.VolumeName(path)):]), links: 0}

	for len(way.rest) > 0 {
		err := way.step()
		if err != nil {
			return "", fmt.Errorf("resolve %s: %w", path, err)
		}
	}

	return way.done, nil
}

type walk struct {
	done  string
	rest  []string
	links int
}

func (w *walk) step() error {
	part := w.rest[0]
	w.rest = w.rest[1:]

	switch part {
	case ".":
		return nil
	case "..":
		w.done = filepath.Dir(w.done)

		return nil
	default:
	}

	next := filepath.Join(w.done, part)

	target, err := linkTarget(next)

	switch {
	case err != nil:
		return err
	case target == "":
		w.done = next

		return nil
	default:
		return w.follow(target)
	}
}

func (w *walk) follow(target string) error {
	w.links++
	if w.links > mostLinks {
		return errLoop
	}

	switch {
	case filepath.IsAbs(target):
		w.done = root(target)
		target = target[len(filepath.VolumeName(target)):]
	case os.IsPathSeparator(target[0]):
		w.done = root(w.done)
	default:
	}

	w.rest = append(parts(target), w.rest...)

	return nil
}

func linkTarget(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("looking at it: %w", err)
	}

	if info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) == 0 {
		return "", nil
	}

	target, err := os.Readlink(path)

	switch {
	case err == nil:
		return target, nil
	case info.Mode()&fs.ModeSymlink != 0:
		return "", fmt.Errorf("reading a link: %w", err)
	default:
		// Not a link, such as a file a cloud folder has not downloaded.
		return "", nil
	}
}

func root(path string) string { return filepath.VolumeName(path) + string(os.PathSeparator) }

func parts(path string) []string {
	return strings.FieldsFunc(path, func(one rune) bool {
		return one == '/' || one == filepath.Separator
	})
}

func save(folders []string) error {
	name, err := File()
	if err != nil {
		return err
	}

	data, err := json.MarshalIndent(folders, "", "  ")
	if err == nil {
		err = os.MkdirAll(filepath.Dir(name), dirMode)
	}

	if err != nil {
		return fmt.Errorf("saving %s: %w", name, err)
	}

	temp, err := os.CreateTemp(filepath.Dir(name), fileName+".*")
	if err != nil {
		return fmt.Errorf("saving %s: %w", name, err)
	}

	_, err = temp.Write(append(data, '\n'))

	err = errors.Join(err, temp.Close())
	if err == nil {
		err = os.Rename(temp.Name(), name)
	}

	if err != nil {
		return fmt.Errorf("saving %s: %w", name, errors.Join(err, os.Remove(temp.Name())))
	}

	return nil
}
