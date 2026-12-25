package assistants

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/claude-plugin/skills"
	"github.com/rattlery/rtly/internal/swap"
)

// sharedSkill is the folder most agents read skills from.
func sharedSkill(h Home) string { return h.in(".agents", "skills", serverName) }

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

			out[strings.TrimPrefix(path, serverName+"/")], err = fs.ReadFile(skills.Files, path)

			return err
		},
	)
	if err != nil {
		panic(err) // the files are built into the program
	}

	return out
}

// staleSkills are the folders of the agent that lack the skill of this rtly.
func (a Agent) staleSkills(h Home) []string {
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

func writeSkills(folders []string, dry bool) ([]string, error) {
	if dry {
		return folders, nil
	}

	for _, folder := range folders {
		for name, data := range skillFiles() {
			path := filepath.Join(folder, name)

			err := os.MkdirAll(filepath.Dir(path), swap.DirPerm)
			if err != nil {
				return nil, wrap("make the skill folder", err)
			}

			err = swap.File(path, data, swap.FilePerm)
			if err != nil {
				return nil, wrap("write the skill", err)
			}
		}
	}

	return folders, nil
}

// removeSkills deletes the files rtly ships, and the folders that are empty without them.
func removeSkills(folders []string, dry bool) ([]string, error) {
	var gone []string

	for _, folder := range folders {
		_, err := os.Stat(filepath.Join(folder, "SKILL.md"))
		if err != nil {
			continue
		}

		gone = append(gone, folder)

		if dry {
			continue
		}

		inner := []string{folder}

		for name := range skillFiles() {
			path := filepath.Join(folder, name)

			err = os.Remove(path)
			if err != nil && !os.IsNotExist(err) {
				return nil, wrap("remove the skill", err)
			}

			inner = append(inner, filepath.Dir(path))
		}

		slices.SortFunc(inner, func(a, b string) int { return len(b) - len(a) })

		for _, dir := range slices.Compact(inner) {
			_ = os.Remove(dir) //nolint:errcheck // it stays when the user keeps files in it
		}
	}

	return gone, nil
}
