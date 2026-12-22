package pack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing/fstest"
	"time"

	"github.com/rattlery/core/archive"
)

const (
	namesShown = 20
	// Bazel runs this file in place of itself, so the checker refuses a package that holds it.
	launcher = "tools/bazel"
	lockFile = "MODULE.bazel.lock"
)

var (
	quoted   = regexp.MustCompile(`"([^"\s]+)"`)
	comments = regexp.MustCompile(`(?m)#.*$`)
)

// Git runs git in dir.
func Git(ctx context.Context, dir string, args ...string) ([]byte, error) {
	//nolint:gosec // fixed commands, dir is an argument
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	// Git hooks export GIT_DIR, which would point git at the calling repo instead of dir.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "GIT_DIR=") || strings.HasPrefix(kv, "GIT_WORK_TREE=") ||
			strings.HasPrefix(kv, "GIT_INDEX_FILE=") || strings.HasPrefix(kv, "GIT_COMMON_DIR=")
	})

	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git: %w", err)
	}

	return out, nil
}

// ignoredBy lists what git ignores below dir. A folder that is itself ignored keeps everything.
//
//nolint:contextcheck,nolintlint // packing and readiness take no context
func ignoredBy(dir string) map[string]bool {
	out := map[string]bool{}
	ctx := context.Background()

	_, err := Git(ctx, dir, "check-ignore", "-q", ".")
	if err == nil {
		return out
	}

	raw, err := Git(ctx, dir, "ls-files", "-z", "--others", "--ignored", "--exclude-standard")
	if err != nil {
		return out
	}

	for name := range strings.SplitSeq(string(raw), "\x00") {
		if name != "" && name != ManifestFile {
			out[name] = true
		}
	}

	return out
}

// newLock tells whether git sees the lock file and does not track it, as after a first build.
//
//nolint:contextcheck,nolintlint // packing and readiness take no context
func newLock(dir string) bool {
	out, err := Git(context.Background(), dir, "ls-files", "--others", "--", lockFile)

	return err == nil && len(out) > 0
}

func isIgnored(ignored map[string]bool, name string) bool {
	if ignored[name] {
		return true
	}

	for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
		if ignored[parent+"/"] {
			return true
		}
	}

	return false
}

func holdable(name string) bool {
	probe := fstest.MapFS{name: &fstest.MapFile{Data: nil, Mode: 0, ModTime: time.Time{}, Sys: nil}}

	return !errors.Is(archive.Write(io.Discard, probe), archive.CodeBadPath)
}

func buildFile(name string) bool {
	base := path.Base(name)

	return base == "BUILD" || base == "BUILD.bazel" || base == "MODULE.bazel" ||
		path.Ext(base) == ".bzl"
}

type needs struct {
	dir     string
	doubted map[string]bool
	needed  map[string]bool
	queue   []string
}

func (n *needs) take(name string) {
	if !n.doubted[name] || n.needed[name] {
		return
	}

	n.needed[name] = true

	if buildFile(name) {
		n.queue = append(n.queue, name)
	}
}

// neededBy finds the doubted files that the Bazel build of the sure ones reads.
func neededBy(dir string, sure []File, doubted map[string]bool) map[string]bool {
	found := &needs{dir: dir, doubted: doubted, needed: map[string]bool{}, queue: nil}
	folders := map[string]bool{".": true}

	for _, file := range sure {
		for parent := path.Dir(file.Path); parent != "."; parent = path.Dir(parent) {
			folders[parent] = true
		}

		if buildFile(file.Path) {
			found.queue = append(found.queue, file.Path)
		}
	}

	for name := range doubted {
		if buildFile(name) && folders[path.Dir(name)] {
			found.take(name)
		}
	}

	for len(found.queue) > 0 {
		next := found.queue[0]
		found.queue = found.queue[1:]
		found.read(next)
	}

	return found.needed
}

func (n *needs) read(name string) {
	file := filepath.Join(n.dir, filepath.FromSlash(name))

	raw, err := os.ReadFile(file) //nolint:gosec // the project
	if err != nil {
		return
	}

	text := comments.ReplaceAllString(string(raw), "")
	folder := path.Dir(name)

	for _, match := range quoted.FindAllStringSubmatch(text, -1) {
		n.follow(folder, match[1])
	}

	if !strings.Contains(text, "rattle_") {
		return
	}

	for doubt := range n.doubted {
		if proofSource(folder, doubt) {
			n.take(doubt)
		}
	}
}

func (n *needs) follow(folder, label string) {
	rest, absolute := strings.CutPrefix(label, "//")
	if !absolute {
		n.take(path.Join(folder, strings.TrimPrefix(label, ":")))

		return
	}

	pkg, target, _ := strings.Cut(rest, ":")
	for _, name := range []string{target, "BUILD", "BUILD.bazel"} {
		if name != "" {
			n.take(path.Join(pkg, name))
		}
	}
}

func proofSource(folder, name string) bool {
	if !slices.Contains([]string{".rt", ".rs", ".antt"}, path.Ext(name)) {
		return false
	}

	if folder != "." {
		rest, below := strings.CutPrefix(name, folder+"/")
		if !below {
			return false
		}

		name = rest
	}

	top, _, _ := strings.Cut(name, "/")

	return slices.Contains([]string{"src", "specs", "lemmas", "proofs"}, top)
}

type omitted struct {
	ignored, kept, unholdable []string
	launcher, lock            bool
}

// Notes says which files the archive leaves out, and which it keeps although git ignores them.
func Notes(dir string) []string {
	_, left, err := list(dir)
	if err != nil {
		return nil
	}

	var out []string

	for _, note := range []struct {
		lead  string
		names []string
	}{
		{"left out of the archive, since git ignores them", left.ignored},
		{"kept in the archive although git ignores them, since the build needs them", left.kept},
		{"left out of the archive, since a package cannot hold these names and no build needs them", left.unholdable},
	} {
		if len(note.names) > 0 {
			out = append(out, note.lead+": "+shown(note.names))
		}
	}

	if left.launcher {
		out = append(out, "left "+launcher+" out of the archive, since Bazel would run it for "+
			"everyone who builds the package: your own build still uses it")
	}

	if left.lock {
		out = append(out, "left "+lockFile+" out of the archive, since git does not track it: "+
			"commit it to publish it")
	}

	return out
}

func shown(names []string) string {
	slices.Sort(names)

	if len(names) <= namesShown {
		return strings.Join(names, ", ")
	}

	return fmt.Sprintf(
		"%s and %d more",
		strings.Join(names[:namesShown], ", "),
		len(names)-namesShown,
	)
}

// settle keeps what git ignores only when the build needs it.
func (w *walker) settle() (omitted, error) {
	out := omitted{ignored: nil, kept: nil, unholdable: nil, launcher: w.launcher, lock: w.lock}

	doubted := map[string]bool{}
	for _, file := range w.doubted {
		doubted[file.Path] = true
	}

	needed := neededBy(w.dir, w.files, doubted)

	for _, file := range w.doubted {
		switch {
		case !holdable(file.Path) && needed[file.Path]:
			return out, fmt.Errorf("%s: the build needs this file and a package cannot hold its "+
				"name, so rename it: %w", file.Path, archive.CodeBadPath)
		case needed[file.Path]:
			out.kept = append(out.kept, file.Path)
			w.files = append(w.files, file)
		case isIgnored(w.ignored, file.Path):
			out.ignored = append(out.ignored, file.Path)
		default:
			out.unholdable = append(out.unholdable, file.Path)
		}
	}

	return out, nil
}
