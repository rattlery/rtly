package foldertrust

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

// Shown is text as it is safe to print: quoted where a name in it could rewrite the line.
func Shown(text string) string {
	if strings.ContainsFunc(text, func(one rune) bool { return !unicode.IsPrint(one) }) {
		return strconv.Quote(text)
	}

	return text
}

// Warning is one more line about a folder that holds far more than a project, or empty.
func Warning(folder string) string {
	if !wide(folder) {
		return ""
	}

	return "Warning: this is a very wide folder. Every project in it may now run code."
}

// wide says that folder is a root, or is or holds the home, Downloads or temp folder.
func wide(folder string) bool {
	if folder == filepath.Dir(folder) {
		return true
	}

	info, err := os.Stat(folder)
	if err != nil {
		return false
	}

	held := []string{os.TempDir()}
	if filepath.Separator == '/' {
		held = append(held, "/tmp", "/var/tmp")
	}

	home, err := os.UserHomeDir()
	if err == nil {
		held = append(held, home, filepath.Join(home, "Downloads"))
	}

	for _, one := range held {
		found, err := resolve(one)
		if err == nil && within(found, info) {
			return true
		}
	}

	return false
}

// within says that path is the folder, or lies in it.
func within(path string, folder os.FileInfo) bool {
	for above := path; ; above = filepath.Dir(above) {
		info, err := os.Lstat(above)
		if err == nil && os.SameFile(info, folder) {
			return true
		}

		if above == filepath.Dir(above) {
			return false
		}
	}
}
