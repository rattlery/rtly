package toolchain

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/rattlery/rtly/internal/fetch"
)

// OwnOnly is said where only the user's own compiler may be used and a download is asked for.
const OwnOnly = "rtly is set to use only your own compiler, so it downloads none: set RATTLE_HOME to your build, " +
	"or turn off --local-compiler, RTLY_LOCAL_COMPILER or local_compiler in rtly/config.toml"

var errOwnOnly = fetch.Fail(ErrRefused, OwnOnly)

// Packaged tells that path leads into a toolchain rtly installed, or into a workspace made from one.
func Packaged(path string) bool {
	root, err := DefaultRoot()
	if err != nil {
		return false
	}

	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}

	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}

	for dir := resolved; strings.HasPrefix(dir, base+string(filepath.Separator)); dir = filepath.Dir(dir) {
		_, err = os.Stat(filepath.Join(dir, versionFile)) //nolint:gosec // below ~/.rattle
		if err == nil || readMarker(dir).SHA256 != "" {
			return true
		}
	}

	return false
}

// OwnPrograms gives the user's rattle and antt, from the build in home or else from PATH.
// A program that is missing is "".
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func OwnPrograms(home string) (string, string) { //nolint:revive // rattle, then antt
	find := func(name string, built ...string) string {
		if home != "" {
			build := append([]string{home, "rattle", "build"}, built...)

			path, err := exec.LookPath(filepath.Join(build...))
			if err == nil && !Packaged(path) {
				return path
			}
		}

		for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
			if !filepath.IsAbs(dir) {
				continue
			}

			path, err := exec.LookPath(filepath.Join(dir, name))
			if err == nil && !Packaged(path) {
				return path
			}
		}

		return ""
	}

	return find(toolRattle, toolRattle), find(toolAntt, "cargo", "release", toolAntt)
}
