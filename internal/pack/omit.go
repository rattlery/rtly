package pack

import (
	"bytes"
	"context"
	"encoding/json"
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
	userRC   = "user.bazelrc"
)

var (
	quoted   = regexp.MustCompile(`"([^"\s]+)"`)
	comments = regexp.MustCompile(`(?m)#.*$`)
)

// Git runs git in dir.
func Git(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return gitWith(ctx, dir, nil, args...)
}

func gitWith(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	args = append([]string{"-c", "core.fsmonitor=false", "-C", dir}, args...)
	//nolint:gosec // fixed commands, dir is an argument
	cmd := exec.CommandContext(ctx, "git", args...)
	// Git hooks export GIT_DIR, which would point git at the calling repo instead of dir.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "GIT_DIR=") || strings.HasPrefix(kv, "GIT_WORK_TREE=") ||
			strings.HasPrefix(kv, "GIT_INDEX_FILE=") || strings.HasPrefix(kv, "GIT_COMMON_DIR=")
	})
	// A crafted .git/config can name a command that a lazy fetch of a missing object runs.
	cmd.Env = append(cmd.Env, "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=none")
	cmd.Env = append(cmd.Env, env...)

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
	out, _ := ignoredAndWhy(dir)

	return out
}

// ignoredAndWhy also gives git's reason where a repository is here and git cannot say.
//
//nolint:contextcheck,nolintlint,gocritic // no context here, and nonamedreturns forbids names
func ignoredAndWhy(dir string) (map[string]bool, string) {
	ctx := context.Background()
	dir = target(dir)

	out, err := listIgnored(ctx, dir)
	if err != nil && inRepository(dir) {
		return out, gitSaid(err)
	}

	if len(out) == 0 {
		return out, ""
	}

	_, err = Git(ctx, dir, "check-ignore", "-q", ".")
	if err == nil {
		return map[string]bool{}, ""
	}

	delete(out, ManifestFile)

	return out, ""
}

// gitSaid is git's own first fatal line, or why it did not run.
func gitSaid(err error) string {
	const longest = 200

	said := err.Error()

	failed, ok := errors.AsType[*exec.ExitError](err)
	if ok && len(failed.Stderr) > 0 {
		lines := strings.Split(strings.TrimSpace(string(failed.Stderr)), "\n")
		said = lines[max(0, slices.IndexFunc(lines, func(line string) bool {
			return strings.HasPrefix(line, "fatal:")
		}))]
	}

	said = strings.TrimRight(strings.TrimSpace(said), ".")
	if len(said) > longest {
		said = strings.ToValidUTF8(said[:longest], "") + "..."
	}

	return said
}

func listIgnored(ctx context.Context, dir string) (map[string]bool, error) {
	raw, err := Git(ctx, dir, "ls-files", "-z", "--others", "--ignored", "--exclude-standard")
	if err != nil {
		return map[string]bool{}, err
	}

	return nameSet(raw), nil
}

func nameSet(raw []byte) map[string]bool {
	out := map[string]bool{}

	for name := range strings.SplitSeq(string(raw), "\x00") {
		if name != "" {
			out[name] = true
		}
	}

	return out
}

// nested adds what a repository or submodule below the package ignores by its own .gitignore.
//
//nolint:contextcheck,nolintlint // packing and readiness take no context
func (w *walker) nested(full, slash string) {
	if isIgnored(w.ignored, slash+"/") {
		return
	}

	_, err := os.Lstat(filepath.Join(full, ".git"))
	if err != nil {
		return
	}

	ignored, err := listIgnored(context.Background(), full)
	if err != nil && w.unread == "" {
		w.unread = "in " + slash + ": " + gitSaid(err)
	}

	for name := range ignored {
		w.ignored[slash+"/"+name] = true
	}
}

// newLock tells whether the lock file is Bazel's own: git does not track it, or no repository is here.
//
//nolint:contextcheck,nolintlint // packing and readiness take no context
func newLock(dir string) bool {
	out, err := Git(context.Background(), dir, "ls-files", "--others", "--", lockFile)
	if err == nil {
		return len(out) > 0
	}

	return !inRepository(dir)
}

func inRepository(dir string) bool {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return true
	}

	for ; ; abs = filepath.Dir(abs) {
		_, err = os.Stat(filepath.Join(abs, ".git"))
		if err == nil || abs == filepath.Dir(abs) {
			return err == nil
		}
	}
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

func Holdable(name string) bool {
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
	if !slices.Contains(proofExts, path.Ext(name)) {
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

	return SourceFolder(top)
}

// SourceFolder says whether a package keeps its proof source under this top folder.
func SourceFolder(top string) bool {
	return slices.Contains([]string{"src", "specs", "lemmas", "proofs"}, top)
}

var homeOverride = regexp.MustCompile(
	`\blocal_path_override\s*\([^)]*?\bpath\s*=\s*["'](?:/home/|/Users/|/root/)`,
)

// HomePaths warns of each MODULE.bazel override among files that names a home folder.
func HomePaths(dir string, files []File) []string {
	var out []string

	for _, file := range files {
		if path.Base(file.Path) != "MODULE.bazel" {
			continue
		}

		name := filepath.Join(dir, filepath.FromSlash(file.Path))

		raw, err := os.ReadFile(name) //nolint:gosec // a file of the project
		if err != nil {
			continue
		}

		text := comments.ReplaceAllString(string(raw), "")

		for _, found := range homeOverride.FindAllStringIndex(text, -1) {
			out = append(out, fmt.Sprintf("%s line %d names a folder in your home directory. "+
				"The file is uploaded as it is, so anyone can read that path: remove the line "+
				"before publishing to keep it private", file.Path, strings.Count(text[:found[1]], "\n")+1))
		}
	}

	return out
}

type omitted struct {
	// unread is git's reason for not saying what .gitignore names.
	unread                    string
	ignored, kept, unholdable []string
	launcher, userRC          bool
}

// Ignored tells whether git ignores the file name of dir.
func Ignored(dir, name string) bool {
	return isIgnored(ignoredBy(dir), name)
}

// Notes says which files the archive leaves out, and which it keeps although git ignores them.
// The names in dropped are left out by the caller, so they are not listed as kept.
func Notes(dir string, dropped ...string) []string { return NewListing(dir).Notes(dropped...) }

// Notes is the package function Notes for a walk already taken.
func (l *Listing) Notes(dropped ...string) []string {
	dir := l.Dir

	files, left, err := l.walk()
	if err != nil {
		return nil
	}

	out := cutNotes(dir)
	if why := licenceNote(dir, files); why != "" {
		out = append(out, why)
	}

	if dotted := dotFiles(files); len(dotted) > 0 {
		out = append(out, "published with the package, although their names start with a dot, "+
			"so put no secrets in them: "+shown(dotted))
	}

	left.kept = slices.DeleteFunc(slices.Clone(left.kept), func(name string) bool {
		return slices.Contains(dropped, name)
	})

	left.ignored, left.unholdable = slices.Clone(left.ignored), slices.Clone(left.unholdable)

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

	if left.userRC {
		out = append(out, "left "+userRC+" out of the archive, since Bazel keeps a person's own "+
			"settings in it, such as paths on their machine")
	}

	if links := textLinks(dir, files); len(links) > 0 {
		out = append(out, textLinkNote(links))
	}

	keys := privateKeys(dir, files)
	if left.unread != "" {
		return append(out, unreadNote(left.unread, keys, namedByGitignore(dir, files, keys)))
	}

	return append(out, secretNotes(keys)...)
}

// textLinks finds the files git tracks as links that a checkout without symlinks wrote as text.
//
//nolint:contextcheck,nolintlint // packing and readiness take no context
func textLinks(dir string, files []File) []string {
	var texts []string

	for _, file := range files {
		if holdsTarget(filepath.Join(dir, filepath.FromSlash(file.Path))) {
			texts = append(texts, file.Path)
		}
	}

	if len(texts) == 0 {
		return nil
	}

	raw, err := Git(context.Background(), dir, "ls-files", "-z", "--stage")
	if err != nil {
		return nil
	}

	tracked := map[string]bool{}

	for entry := range strings.SplitSeq(string(raw), "\x00") {
		meta, name, _ := strings.Cut(entry, "\t")
		if strings.HasPrefix(meta, "120000 ") {
			tracked[name] = true
		}
	}

	return slices.DeleteFunc(texts, func(name string) bool { return !tracked[name] })
}

// holdsTarget tells a link's path from a copy put in its place, which git still tracks as a link.
func holdsTarget(name string) bool {
	const longest = 4096

	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > longest {
		return false
	}

	body, err := os.ReadFile(name) //nolint:gosec // a file of the project

	return err == nil && !bytes.ContainsRune(body, '\n') &&
		(!bytes.HasPrefix(body, []byte("{")) || !json.Valid(body))
}

func textLinkNote(links []string) string {
	const fix = "Check out with core.symlinks=true, or replace "

	if len(links) == 1 {
		return links[0] + " is a link in git but a text file here, so the archive holds only " +
			"the link's target path. " + fix + "it with a copy"
	}

	return "links in git but text files here, so the archive holds only their target paths. " +
		fix + "them with copies: " + shown(links)
}

func unreadNote(unread string, keys, named []string) string {
	why := "files that .gitignore names could not be left out of the archive, since git " +
		"failed (" + unread + ")"
	if len(keys) > 0 {
		why += ". These look like private keys and would be published: " + shown(keys)
	}

	if len(named) > 0 {
		why += ". .gitignore names these, so they would be published: " + shown(named)
	}

	if len(keys)+len(named) > 0 {
		why += ". To leave one out, move it out of the package folder"
	}

	return why
}

func namedByGitignore(dir string, files []File, skip []string) []string {
	empty, err := os.MkdirTemp("", "rtly-git-")
	if err != nil {
		return nil
	}

	defer func() { _ = os.RemoveAll(empty) }() //nolint:errcheck // a temporary folder

	listed, err := ignoredByOwnRepo(dir, empty)
	if err != nil {
		return nil
	}

	var out []string

	for _, file := range files {
		if file.Path != ManifestFile && !slices.Contains(skip, file.Path) &&
			isIgnored(listed, file.Path) {
			out = append(out, file.Path)
		}
	}

	return out
}

// An empty repository in empty reads dir's .gitignore files when dir's own repository is broken.
func ignoredByOwnRepo(dir, empty string) (map[string]bool, error) {
	listed, err := listedFromEmpty(dir, empty, nil)
	if err == nil {
		return listed, nil
	}

	// A broken config of the user's own may be why git failed.
	return listedFromEmpty(dir, empty, []string{
		"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
	})
}

//nolint:contextcheck,nolintlint // packing and readiness take no context
func listedFromEmpty(dir, empty string, own []string) (map[string]bool, error) {
	ctx := context.Background()

	_, err := gitWith(ctx, empty, own, "init", "-q")
	if err != nil {
		return nil, err
	}

	raw, err := gitWith(
		ctx,
		target(dir),
		own,
		"--git-dir="+filepath.Join(empty, ".git"),
		"--work-tree=.",
		"ls-files",
		"-z",
		"--others",
		"--ignored",
		"--exclude-per-directory=.gitignore",
	)
	if err != nil {
		return nil, err
	}

	return nameSet(raw), nil
}

func secretNotes(keys []string) []string {
	if len(keys) > 0 {
		return []string{"these look like private keys and would be published: " + shown(keys) +
			". To leave one out, move it out of the package folder, or add it to .gitignore " +
			"(if git tracks it, also run git rm --cached)"}
	}

	return nil
}

// keyHead is how much of a file is read to find a key header, enough to pass a certificate chain.
const keyHead = 64 << 10

var (
	privateHeader = regexp.MustCompile(`(?m)^-{5}BEGIN [A-Z0-9 ]*PRIVATE KEY`)
	pemHeader     = regexp.MustCompile(`(?m)^-{5}BEGIN `)
)

func privateKeys(dir string, files []File) []string {
	var out []string

	for _, file := range files {
		if looksPrivate(filepath.Join(dir, filepath.FromSlash(file.Path))) {
			out = append(out, file.Path)
		}
	}

	return out
}

func looksPrivate(name string) bool {
	file, err := os.Open(name) //nolint:gosec // the project
	if err != nil {
		return false
	}

	defer func() { _ = file.Close() }() //nolint:errcheck // read only

	head, err := io.ReadAll(io.LimitReader(file, keyHead))
	if err != nil {
		return false
	}

	if privateHeader.Match(head) {
		return true
	}

	switch strings.ToLower(filepath.Base(name)) {
	case "id_rsa", "id_ed25519", "id_ecdsa", "id_dsa":
		return true
	}

	switch strings.ToLower(filepath.Ext(name)) {
	case ".p12", ".pfx":
		return true
	case ".pem", ".key":
		// A certificate or a public key has a header of its own.
		return !pemHeader.Match(head)
	default:
		return false
	}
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
	out := omitted{
		ignored: nil, kept: nil, unholdable: nil, unread: w.unread,
		launcher: w.launcher, userRC: w.userRC,
	}

	doubted := map[string]bool{}
	for _, file := range w.doubted {
		doubted[file.Path] = true
	}

	needed := neededBy(w.dir, w.files, doubted)

	for _, file := range w.doubted {
		switch {
		case !Holdable(file.Path) && needed[file.Path]:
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
