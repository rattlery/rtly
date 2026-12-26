package assistants

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/claude-plugin/skills"
	"github.com/rattlery/rtly/internal/swap"
)

// sharedSkill is the folder most agents read skills from.
func sharedSkill(h *Home) string { return h.in(".agents", "skills", serverName) }

// skillFiles are the files of the skill by their path inside its folder.
func skillFiles() map[string][]byte {
	out := map[string][]byte{}

	err := fs.WalkDir(
		skills.Files,
		serverName,
		func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}

			data, err := fs.ReadFile(skills.Files, path)
			if err != nil {
				return wrap("read the skill", err)
			}

			out[strings.TrimPrefix(path, serverName+"/")] = data

			return nil
		},
	)
	if err != nil {
		panic(err) // the files are built into the program
	}

	return out
}

// staleSkills are the folders of the agent that lack the skill of this rtly.
func (a *Agent) staleSkills(h *Home) []string {
	folders := []string{sharedSkill(h)}
	if a.skills != nil {
		folders = append(folders, filepath.Join(a.skills(h), serverName))
	}

	return slices.DeleteFunc(folders, func(folder string) bool {
		for name, want := range skillFiles() {
			got, err := swap.Read(filepath.Join(folder, name))
			if err != nil || !bytes.Equal(got, want) {
				return false
			}
		}

		return true
	})
}

//nolint:revive // dry is the --dry-run flag
func writeSkills(
	folders []string,
	dry bool,
) ([]string, error) {
	if dry {
		return folders, nil
	}

	var written []string

	for _, folder := range folders {
		for name, data := range skillFiles() {
			path := filepath.Join(folder, name)

			err := os.MkdirAll(filepath.Dir(path), swap.DirPerm)
			if err != nil {
				return nil, wrap("make the skill folder", err)
			}

			backup, err := backUp(path, data, swap.FilePerm)
			if err != nil {
				return written, wrap("keep your skill file", err)
			}

			if backup != "" {
				written = append(written, backup)
			}

			err = swap.File(path, data, swap.FilePerm)
			if err != nil {
				return written, wrap("write the skill", err)
			}
		}

		written = append(written, folder)
	}

	return written, nil
}

// backUp copies a file that holds something else than rtly is about to write, and names the copy.
func backUp(path string, next []byte, perm fs.FileMode) (string, error) {
	old, err := swap.Read(path)
	if errors.Is(err, fs.ErrNotExist) || err == nil && bytes.Equal(old, next) {
		return "", nil
	}

	if err != nil {
		return "", wrap("read it", err)
	}

	name := path + ".bak"

	for number := 2; ; number++ {
		have, err := swap.Read(name)
		if errors.Is(err, fs.ErrNotExist) {
			return name, swap.File(name, old, perm) //nolint:wrapcheck // already worded
		}

		if err != nil {
			return "", wrap("read the earlier copy", err)
		}

		if bytes.Equal(have, old) {
			return name, nil
		}

		name = path + ".bak" + strconv.Itoa(number)
	}
}

// removeSkills deletes the files rtly wrote, and the folders that are empty without them.
// A folder whose SKILL.md is someone else's stays whole.
//
//nolint:revive,nonamedreturns // dry is the --dry-run flag, two lists of the same type
func removeSkills(
	folders []string,
	dry bool,
) (gone, left []string, err error) {
	files := skillFiles()

	for _, folder := range folders {
		main := filepath.Join(folder, "SKILL.md")

		got, err := swap.Read(main)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}

		if err != nil {
			return gone, left, wrap("read the skill", err)
		}

		if !bytes.Equal(got, files["SKILL.md"]) {
			left = append(left, main)

			continue
		}

		gone = append(gone, folder)

		if dry {
			continue
		}

		kept, err := removeFiles(folder, files)
		left = append(left, kept...)

		if err != nil {
			return gone, left, wrap("remove the skill", err)
		}
	}

	return gone, left, nil
}

func removeFiles(folder string, files map[string][]byte) ([]string, error) {
	var left []string

	inner := []string{folder}

	for name, want := range files {
		path := filepath.Join(folder, name)
		inner = append(inner, filepath.Dir(path))

		got, err := swap.Read(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}

		if err != nil {
			return left, wrap("read it", err)
		}

		if !bytes.Equal(got, want) {
			left = append(left, path)

			continue
		}

		err = os.Remove(path)
		if err != nil {
			return left, wrap("delete it", err)
		}
	}

	slices.SortFunc(inner, func(a, b string) int { return len(b) - len(a) })

	for _, dir := range slices.Compact(inner) {
		_ = os.Remove(dir) //nolint:errcheck // it stays when the user keeps files in it
	}

	return left, nil
}
