package toolchain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/selfupdate"
)

const (
	recordFile  = ".files.json"
	versionFile = ".version"
	unknown     = "unknown"
	toolAntt    = "antt"
	toolRattle  = "rattle"
	workPrefix  = ".work-"
)

// record is what install wrote: a repeat install compares sizes and times with it.
type record struct {
	Files   map[string]string `json:"files"`
	Package string            `json:"package"`
}

func signature(path string) string {
	info, err := os.Lstat(path)
	if err != nil {
		return ""
	}

	if info.Mode()&fs.ModeSymlink != 0 {
		target, linkErr := os.Readlink(path)
		if linkErr != nil {
			return ""
		}

		return "-> " + target
	}

	return fmt.Sprintf("%d %d %o", info.Size(), info.ModTime().UnixNano(), info.Mode().Perm())
}

// files gives every file and link below dir, without the ones install writes itself.
func files(dir string) ([]string, error) {
	var out []string

	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() &&
			!slices.Contains([]string{recordFile, packageFile, versionFile}, entry.Name()) {
			out = append(out, path)
		}

		return err
	})
	if err != nil {
		return nil, fmt.Errorf("walk: %w", err)
	}

	return out, nil
}

// remember writes the record. Without one the next install unpacks again and compares.
func remember(root, slot, space, sum string) {
	dirs := []string{slot}
	if space != "" {
		dirs = append(dirs, filepath.Dir(space))
	}

	rec := record{Package: sum, Files: map[string]string{}}

	for _, dir := range dirs {
		paths, err := files(dir)
		if err != nil {
			return
		}

		for _, path := range paths {
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				return
			}

			rec.Files[filepath.ToSlash(rel)] = signature(path)
		}
	}

	data, err := json.Marshal(rec)
	if err == nil {
		name := filepath.Join(slot, recordFile)
		_ = os.WriteFile(name, data, filePerm) //nolint:errcheck // as above
	}
}

// intact is the slot that holds the package sum exactly as install left it, or empty.
func intact(root, sum string) string {
	for _, slot := range slots(root) {
		data, err := os.ReadFile(filepath.Join(slot, recordFile)) //nolint:gosec // our own folder
		if err != nil {
			continue
		}

		var rec record

		if json.Unmarshal(data, &rec) != nil || rec.Package != sum || len(rec.Files) == 0 {
			continue
		}

		changed := slices.ContainsFunc(slices.Collect(maps.Keys(rec.Files)), func(rel string) bool {
			return signature(filepath.Join(root, filepath.FromSlash(rel))) != rec.Files[rel]
		})
		if !changed {
			return slot
		}
	}

	return ""
}

// same tells whether every file of fresh is in target with the same bytes and mode.
func same(fresh, target string) bool {
	paths, err := files(fresh)
	if err != nil {
		return false
	}

	return !slices.ContainsFunc(paths, func(path string) bool {
		rel, relErr := filepath.Rel(fresh, path)

		return relErr != nil || !sameFile(path, filepath.Join(target, rel))
	})
}

func sameFile(one, two string) bool {
	first, firstErr := os.Lstat(one)
	second, secondErr := os.Lstat(two)

	if errors.Join(firstErr, secondErr) != nil || first.Mode() != second.Mode() {
		return false
	}

	if first.Mode()&fs.ModeSymlink != 0 {
		return signature(one) == signature(two)
	}

	a, firstErr := os.ReadFile(one)  //nolint:gosec // our own folder
	b, secondErr := os.ReadFile(two) //nolint:gosec // our own folder

	return errors.Join(firstErr, secondErr) == nil && bytes.Equal(a, b)
}

// Entries sorts what toolchains/ holds. Others is what something else put there, such as cargo rattle.
type Entries struct{ Versions, Work, Others []string }

func Split(root string) Entries {
	var got Entries

	parent := filepath.Join(root, "toolchains")

	entries, err := os.ReadDir(parent)
	if err != nil {
		return got
	}

	for _, entry := range entries {
		path := filepath.Join(parent, entry.Name())

		switch {
		case strings.HasPrefix(entry.Name(), workPrefix):
			got.Work = append(got.Work, path)
		case entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") && readMarker(path).SHA256 != "":
			got.Versions = append(got.Versions, path)
		default:
			got.Others = append(got.Others, path)
		}
	}

	return got
}

func slots(root string) []string {
	return Split(root).Versions
}

// Linked is bin/<tool> under root when it leads into a toolchain rtly installed, else empty.
func Linked(root, tool string) string {
	if agent.LocalCompiler() {
		return ""
	}

	path := filepath.Join(root, "bin", tool)

	target, err := os.Readlink(path)
	if err != nil || !slices.Contains(slots(root), filepath.Dir(filepath.Dir(target))) {
		return ""
	}

	_, err = os.Stat(path)
	if err != nil {
		return ""
	}

	return path
}

func folders(parent string) []string {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return nil
	}

	var out []string

	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			out = append(out, filepath.Join(parent, entry.Name()))
		}
	}

	return out
}

func readMarker(slot string) Marker {
	var marker Marker

	data, err := os.ReadFile(filepath.Join(slot, packageFile)) //nolint:gosec // our own folder
	if err != nil || json.Unmarshal(data, &marker) != nil {
		return Marker{Name: "", Version: "", SHA256: ""}
	}

	return marker
}

// Present is one installed version.
type Present struct {
	Version string
	Dirs    []string
	Linked  bool
}

// VersionOf is the toolchain version a workspace folder was made from, or empty.
func VersionOf(root, workspace string) string {
	dir := filepath.Dir(workspace)

	data, err := os.ReadFile(filepath.Join(dir, versionFile)) //nolint:gosec // beside a workspace
	if err == nil {
		return strings.TrimSpace(string(data))
	}

	for _, slot := range slots(root) {
		marker := readMarker(slot)
		if marker.SHA256 != "" && spaceDir(root, marker.SHA256) == dir {
			return marker.Version
		}
	}

	return ""
}

func linkedSlot(root string) string {
	for _, tool := range []string{toolAntt, toolRattle} {
		target, err := os.Readlink(filepath.Join(root, "bin", tool))
		if err == nil {
			return filepath.Dir(filepath.Dir(target))
		}
	}

	return ""
}

// List gives the installed versions, oldest first.
func List(root string) []Present {
	found := map[string]*Present{}
	add := func(version, dir string, linked bool) {
		if version == "" {
			version = unknown
		}

		got := found[version]
		if got == nil {
			got = &Present{Version: version, Dirs: nil, Linked: false}
			found[version] = got
		}

		got.Dirs = append(got.Dirs, dir)
		got.Linked = got.Linked || linked
	}

	used := linkedSlot(root)

	for _, slot := range slots(root) {
		add(readMarker(slot).Version, slot, slot == used)
	}

	for _, dir := range folders(filepath.Join(root, "workspaces")) {
		add(VersionOf(root, filepath.Join(dir, "rattle")), dir, false)
	}

	out := make([]Present, 0, len(found))
	for _, got := range found {
		out = append(out, *got)
	}

	slices.SortFunc(out, func(a, b Present) int {
		switch {
		case a.Version == b.Version:
			return 0
		case selfupdate.Newer(a.Version, b.Version):
			return 1
		default:
			return -1
		}
	})

	return out
}

// Remove deletes one version and the links in bin that pointed into it.
func Remove(root string, got Present) error {
	for _, dir := range got.Dirs {
		for _, tool := range []string{toolRattle, toolAntt} {
			path := filepath.Join(root, "bin", tool)

			target, err := os.Readlink(path)
			if err == nil && strings.HasPrefix(target, dir+string(filepath.Separator)) {
				err = os.Remove(path)
				if err != nil {
					return unwritable(path, err)
				}
			}
		}

		err := os.RemoveAll(dir)
		if err != nil {
			return unwritable(dir, err)
		}
	}

	return nil
}

// Ours tells whether bin/<tool> under root is a link into a toolchain rtly installed.
func Ours(root, tool string) bool {
	target, err := os.Readlink(filepath.Join(root, "bin", tool))

	return err == nil && slices.Contains(slots(root), filepath.Dir(filepath.Dir(target)))
}
