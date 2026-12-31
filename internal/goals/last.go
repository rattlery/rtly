package goals

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/swap"
)

const (
	dirPerm  = 0o700
	filePerm = 0o600
)

// Save keeps the report of the last run of the project at root.
func Save(root string, report *Report) error {
	name := lastFile(root)

	raw, err := json.Marshal(report) //nolint:musttag // tags would change what --json prints
	if err == nil {
		err = os.MkdirAll(filepath.Dir(name), dirPerm)
	}

	if err == nil {
		err = swap.File(name, raw, filePerm)
	}

	if err != nil {
		return fmt.Errorf("keep the goals of the run: %w", err)
	}

	return nil
}

// Last gives the report kept for dir or the nearest folder above it, and that folder.
func Last(dir string) (Report, string, bool) {
	var none Report

	dir, err := filepath.Abs(dir)
	if err != nil {
		return none, "", false
	}

	for {
		var report Report

		raw, err := swap.Read(lastFile(dir))
		if err == nil && json.Unmarshal(raw, &report) == nil { //nolint:musttag // see Save
			return report, dir, true
		}

		// A project's run is its own: that of a folder above it says nothing of this one.
		if bazel.IsProject(dir) || dir == filepath.Dir(dir) {
			return none, "", false
		}

		dir = filepath.Dir(dir)
	}
}

func lastFile(root string) string {
	full, err := filepath.EvalSymlinks(root)
	if err != nil {
		full = filepath.Clean(root)
	}

	if runtime.GOOS == "windows" {
		full = strings.ToLower(full)
	}

	sum := sha256.Sum256([]byte(full))

	return filepath.Join(fetch.DefaultCacheDir(), "goals", hex.EncodeToString(sum[:])+".json")
}
