package bazel_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/bazel"
)

const (
	imported = "try-import %workspace%/.rtly/bazelrc\n"
	cacheRC  = ".rtly/bazelrc"
)

func TestShareCache(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	dir := project(t, module, "build --jobs=4\n")

	for range 2 {
		_, _, err := bazel.ShareCache(dir, bazel.AddImport)
		if err != nil {
			t.Fatal(err)
		}
	}

	if got := read(t, dir, ".bazelrc"); got != imported+"build --jobs=4\n" {
		t.Fatalf("rc %q", got)
	}

	// A size limit here would also trim a disk_cache the user names on the command line.
	if got := read(t, dir, cacheRC); got != "common --disk_cache=~/.cache/rtly/bazel-disk\n" {
		t.Fatalf("cache rc %q", got)
	}
}

func TestShareCacheKeepsTheRCWhenAsked(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))

	dir := project(t, module, "build --jobs=4\n")
	lines, state, err := bazel.ShareCache(dir, bazel.KeepRC)
	_, statErr := os.Stat(filepath.Join(dir, cacheRC))

	if err != nil || len(lines) != 0 || state != bazel.CacheOff || !os.IsNotExist(statErr) {
		t.Fatal(lines, state, err, statErr)
	}

	put(t, dir, ".bazelrc", imported)

	for _, want := range []bazel.CacheState{bazel.CacheNew, bazel.CacheOn} {
		_, state, err = bazel.ShareCache(dir, bazel.KeepRC)
		if err != nil || state != want {
			t.Fatal(state, err)
		}
	}
}

func TestTrimCacheRemovesTheOldestFirst(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	now := time.Now()
	age := map[string]time.Duration{
		"cas/aa/oldest": 72 * time.Hour,
		"ac/bb/old":     48 * time.Hour,
		"cas/cc/fresh":  time.Hour,
		"cas/dd/newer":  time.Minute,
	}

	for name, old := range age {
		err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o750)
		if err != nil {
			t.Fatal(err)
		}

		put(t, dir, name, "1234")

		err = os.Chtimes(filepath.Join(dir, name), now.Add(-old), now.Add(-old))
		if err != nil {
			t.Fatal(err)
		}
	}

	left := func() int { return bazel.CacheUse(dir).Files }

	bazel.TrimCache(dir, 12, now)

	_, err := os.Stat(filepath.Join(dir, "cas", "aa", "oldest"))
	if !os.IsNotExist(err) || left() != 3 {
		t.Fatal("oldest not trimmed", left(), err)
	}

	// Once a day, and never what was used in the last day.
	bazel.TrimCache(dir, 0, now.Add(time.Minute))

	if left() != 3 {
		t.Fatal("trimmed twice in a day", left())
	}

	bazel.TrimCache(dir, 0, now.Add(25*time.Hour))

	if left() != 0 {
		t.Fatal("old entries stayed", left())
	}
}

func TestShareCacheLeavesTheUsersOwn(t *testing.T) {
	for name, own := range map[string]struct{ home, project string }{
		"disk in the project": {home: "", project: "build --disk_cache=/x\n"},
		"remote at home":      {home: "common --remote_cache=grpc://x\n", project: ""},
		"turned off":          {home: "common --disk_cache=\n", project: ""},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)

			dir := project(t, module, "")

			_, _, err := bazel.ShareCache(dir, bazel.AddImport)
			if err != nil {
				t.Fatal(err)
			}

			put(t, dir, ".bazelrc", imported+own.project)
			put(t, home, ".bazelrc", own.home)

			lines, _, err := bazel.ShareCache(dir, bazel.AddImport)
			_, statErr := os.Stat(filepath.Join(dir, cacheRC))

			if err != nil || len(lines) != 0 || !os.IsNotExist(statErr) {
				t.Fatalf("%v %v %v", lines, err, statErr)
			}
		})
	}
}
