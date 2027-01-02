package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
)

const (
	hintWait    = 20 * time.Second
	maxHints    = 30
	maxRecord   = 1 << 20
	maxLines    = 20
	maxFolders  = 5
	movedHeader = "Moving from %s. It stays as it is.\n"
)

//nolint:gochecknoglobals // tests point it at their own server
var maracaSeeds = "https://maraca.dev/api/v1/seeds/"

var seedName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,99}$`)

// takeOver moves a project of another tool over. It gives nil where there is none, and reports
// whether the user wants to go on.
func takeOver(
	ctx context.Context, deps env, dir string, args []string, bad error,
) (*initman.Takeover, bool, error) {
	move, err := initman.PlanTakeover(ctx, dir)
	if err != nil && !errors.Is(err, initman.ErrForeign) {
		return nil, false, refuse(err.Error())
	}

	if move == nil {
		sayNoMove(deps, dir, err)

		return nil, true, nil
	}

	if bad != nil {
		return nil, false, bad
	}

	sayPlan(deps, move)

	if sayOthers(deps, move) && !slices.Contains(args, flagYes) && canAsk(deps) &&
		!writeThem(deps.stdin, deps.stdout) {
		say.Printf(deps.stdout, "Nothing was written.\n")

		return nil, false, nil
	}

	err = move.Apply()
	if err != nil {
		return nil, false, refuse(err.Error())
	}

	noteIgnored(ctx, deps, move)

	return move, true, nil
}

// noteIgnored makes exceptions for the new files git leaves out, and notes those it still does.
func noteIgnored(ctx context.Context, deps env, move *initman.Takeover) {
	args := []string{"check-ignore", "--"}

	for _, pkg := range move.Packages {
		for _, one := range pkg.Writes {
			args = append(args, one.Path)
		}
	}

	before := gitLeavesOut(ctx, move.Root, args)
	if len(before) == 0 {
		return
	}

	err := move.Unignore(before)
	if err != nil {
		warn(deps, []string{err.Error()})
	}

	names := gitLeavesOut(ctx, move.Root, args)
	if len(names) < len(before) {
		move.Open = append(move.Open, "git ignored new files, so .gitignore now has an exception "+
			"for them: a plain git add takes them")
	}

	for index, name := range names {
		names[index] = initman.Shown(name)
	}

	if len(names) > 0 {
		move.Open = append(
			move.Open,
			"git ignores new files, so a clone cannot build until you run: "+
				"git add -f "+strings.Join(names, " "),
		)
	}
}

// gitLeavesOut is empty where git ignores none of the files, which it says by failing.
func gitLeavesOut(ctx context.Context, root string, args []string) []string {
	out, err := pack.Git(ctx, root, args...)
	if err != nil {
		return nil
	}

	return strings.FieldsFunc(string(out), func(r rune) bool { return r == '\n' || r == '\r' })
}

// sayNoMove keeps a file that cannot be taken over from stopping init.
func sayNoMove(deps env, dir string, err error) {
	if err != nil {
		warn(deps, []string{err.Error()})
	}

	sayNotRead(deps, initman.UnreadIn(dir))

	if found := initman.ProjectsBelow(dir); len(found) > 0 {
		for index, name := range found {
			found[index] = initman.Shown(name)
		}

		say.Printf(
			deps.stdout,
			"Rattle projects are in subfolders: %s. Run rtly init in one of them.\n",
			strings.Join(capped(found, maxFolders), ", "),
		)
	}
}

func capped(lines []string, most int) []string {
	if len(lines) <= most {
		return lines
	}

	return append(slices.Clone(lines[:most]), fmt.Sprintf("and %d more", len(lines)-most))
}

func sayNotRead(deps env, files []string) {
	if len(files) > 0 {
		say.Printf(deps.stdout, "Seen and not read: %s\n", strings.Join(files, ", "))
	}
}

func own(move *initman.Takeover) *initman.Package { return move.Packages[len(move.Packages)-1] }

func writtenNames(pkg *initman.Package) string {
	names := make([]string, 0, len(pkg.Writes))
	for _, one := range pkg.Writes {
		names = append(names, initman.Shown(path.Base(one.Path)))
	}

	return strings.Join(names, ", ")
}

func sayPlan(deps env, move *initman.Takeover) {
	if move.Tool == "" {
		say.Printf(deps.stdout, "Found BUILD files and no MODULE.bazel. They stay as they are.\n")
	} else {
		say.Printf(deps.stdout, movedHeader, move.Tool)
	}

	if files := move.Files(); len(files.Created)+len(files.Changed) == 0 {
		say.Printf(deps.stdout, "There are no build files to write.\n")
	}

	for _, skipped := range move.Skipped {
		say.Printf(deps.stdout, "%s is there too and was not read.\n", skipped)
	}

	mine := own(move)

	var lines []string

	for _, pkg := range move.Packages {
		for _, crate := range pkg.Crates {
			kind := "library"
			if crate.Binary {
				kind = "program"
			}

			lines = append(lines, fmt.Sprintf("%-18s %s  %s%s", crate.Name, kind,
				initman.Shown(path.Join(pkg.Dir, crate.Path)), wantNote(pkg)))
		}

		if pkg != mine && len(pkg.Writes) == 0 {
			lines = append(lines, initman.Shown(pkg.Dir)+" is used as it is")
		}
	}

	for _, line := range capped(lines, maxLines) {
		say.Printf(deps.stdout, "  %s\n", line)
	}
}

func wantNote(pkg *initman.Package) string {
	if pkg.Want == "" {
		return ""
	}

	return " (asked for " + initman.Shown(pkg.Want) + ", has " + initman.Shown(pkg.Version) + ")"
}

// sayOthers names the other folders that get files, and reports whether there are any.
func sayOthers(deps env, move *initman.Takeover) bool {
	mine := own(move)

	var others []string

	for _, pkg := range move.Packages {
		if pkg != mine && len(pkg.Writes) > 0 {
			others = append(others, "  "+initman.Shown(pkg.Dir)+": "+writtenNames(pkg)+", "+
				pack.ManifestFile)
		}
	}

	if len(others) > 0 {
		say.Printf(deps.stdout, "These folders of the repository get files too:\n%s\n",
			strings.Join(others, "\n"))
	}

	return len(others) > 0
}

func writeThem(stdin io.Reader, out io.Writer) bool {
	say.Printf(out, "Write them? [Y/n]: ")

	line, err := bufio.NewReader(stdin).ReadString('\n')

	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	case "":
		return err == nil
	default:
		return false
	}
}

// writeSiblings states each folder dependency in its own rattlery.json, so that it can be published.
func writeSiblings(
	ctx context.Context, deps env, move *initman.Takeover, given *initman.Options,
) {
	for _, pkg := range move.Packages[:len(move.Packages)-1] {
		dir := filepath.Join(move.Root, filepath.FromSlash(pkg.Dir))

		_, err := os.Lstat(filepath.Join(dir, pack.ManifestFile))
		if err == nil {
			continue
		}

		opts := &initman.Options{
			Toolchain: given.Toolchain, Newest: given.Newest, Released: nil, Name: "", Version: "",
			Description: "", License: "", Host: "", Keywords: nil, Notes: nil, CI: false,
			Prebuilt: false,
		}
		pkg.Prefill(dir, opts)

		err = initman.Infer(ctx, dir, opts)
		if err == nil {
			_, err = initman.Write(ctx, dir, opts)
		}

		if err != nil {
			move.Open = append(move.Open, fmt.Sprintf("%s has no %s yet: %s",
				initman.Shown(pkg.Dir), pack.ManifestFile, initman.Shown(err.Error())))

			continue
		}

		say.Printf(deps.stdout, "Wrote %s in %s: %s %s\n", pack.ManifestFile,
			initman.Shown(pkg.Dir), opts.Name, opts.Version)
	}
}

// sayLeft ends a move with what the user has to do and what was not carried over.
func sayLeft(ctx context.Context, deps env, dir string, move *initman.Takeover, failed error) {
	lines := slices.Clone(capped(move.Open, maxLines))
	lines = append(lines, capped(bareLines(ctx, deps, move), maxLines)...)

	if failed != nil {
		lines = append(lines, "before rtly publish works: "+failed.Error())
	}

	absent := len(claims.AbsentPackages(dir)) > 0
	sayAbsent(deps, dir)

	mine := own(move)
	switch {
	case len(mine.Writes) == 0:
	case absent:
		lines = append(lines, "rtly test"+trailingFolder(dir)+
			" fails until the packages named above are there")
	default:
		lines = append(lines, "build and prove: rtly test"+trailingFolder(dir))
	}

	if len(move.Packages) > 1 {
		lines = append(lines, "publish: rtly publish --all publishes the folders in order")
	}

	if len(lines) > 0 {
		say.Printf(deps.stdout, "Left to you:\n  %s\n", strings.Join(lines, "\n  "))
	}

	if len(move.Lost) > 0 {
		say.Printf(deps.stdout, "Not taken over: %s\n", strings.Join(move.Lost, ", "))
	}

	sayNotRead(deps, move.Unread)
}

// seedNames gives the names maraca.dev is asked about.
func seedNames(move *initman.Takeover) []string {
	if move.Tool != initman.MaracaFile {
		return nil
	}

	var out []string

	for _, dep := range move.Bare {
		if dep.Repo == "" && seedName.MatchString(dep.Name) && len(out) < maxHints {
			out = append(out, dep.Name)
		}
	}

	return out
}

func bareLines(ctx context.Context, deps env, move *initman.Takeover) []string {
	ctx, cancel := context.WithTimeout(ctx, hintWait)
	defer cancel()

	asked := seedNames(move)
	if agent.Offline() || deps.client == nil {
		asked = nil
	}

	if len(asked) > 0 {
		say.Printf(deps.stdout,
			"Asking maraca.dev and rattlery.dev where %d dependencies are (%s=1 stops this).\n",
			len(asked), agent.OfflineEnv)
	}

	out := make([]string, 0, len(move.Bare))

	for _, dep := range move.Bare {
		out = append(out, bareLine(ctx, deps, move.Tool, dep, asked))
	}

	return out
}

func bareLine(
	ctx context.Context, deps env, tool string, dep initman.Bare, asked []string,
) string {
	start := strings.TrimSpace(initman.Shown(dep.Name)+" "+shownWant(dep.Want)) + " was not added"

	switch {
	case dep.Repo != "":
		return start + ". Run: rtly add " + dep.Repo
	case !seedName.MatchString(dep.Name):
		return start + ": that is not a package name"
	case tool != initman.MaracaFile:
		return start + ": " + tool + " names no source. Look: rtly search " + dep.Name
	case slices.Contains(asked, dep.Name):
		return start + hint(ctx, deps, dep.Name)
	case len(asked) == maxHints:
		return start + fmt.Sprintf(" and was not looked up: only %d names are", maxHints)
	default:
		return start + " and was not looked up"
	}
}

func shownWant(want string) string {
	if want == "" {
		return ""
	}

	return initman.Shown(want)
}

// hint suggests the package of the owner that maraca.dev names. The record is what the publisher
// wrote, so it only ever suggests.
func hint(ctx context.Context, deps env, name string) string {
	const unknown = " and was not looked up"

	repo, err := seedRepository(ctx, name)
	if err != nil {
		return unknown
	}

	owner, _, found := strings.Cut(strings.TrimPrefix(repo, "github.com/"), "/")
	if !found {
		return ". It is not on rattlery.dev as far as rtly can tell"
	}

	full := "github.com/" + owner + "/" + strings.ReplaceAll(name, "_", "-")

	client, err := newFetch(deps)
	if err != nil {
		return unknown
	}

	_, err = client.Package(ctx, full)

	switch {
	case err == nil:
		return ". Maybe: rtly add " + full
	case fetch.NoSuchPackage(err):
		return ". It is not on rattlery.dev as " + full
	default:
		return unknown
	}
}

// seedRepository gives the GitHub repository of a seed as github.com/owner/name, or empty.
func seedRepository(ctx context.Context, name string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, maracaSeeds+name, http.NoBody)
	if err != nil {
		return "", fmt.Errorf("ask maraca.dev: %w", err)
	}

	resp, err := agent.Client(nil).Do(req)
	if err != nil {
		return "", fmt.Errorf("ask maraca.dev: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // only read

	if resp.StatusCode == http.StatusNotFound {
		return "", nil
	}

	var record struct {
		Repository string `json:"repository"`
	}

	err = json.NewDecoder(io.LimitReader(resp.Body, maxRecord)).Decode(&record)
	if err != nil || resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("ask maraca.dev: status %d: %w", resp.StatusCode, err)
	}

	return initman.RepoName(record.Repository), nil
}

// sayMoved ends a move with the files it made and changed, one line for each folder.
func sayMoved(deps env, move *initman.Takeover, manifests []string, shared initman.Changes) {
	files := move.Files()
	created := slices.Concat(files.Created, manifests)

	for _, file := range shared.Changed {
		if !slices.Contains(created, file) && !slices.Contains(files.Changed, file) {
			files.Changed = append(files.Changed, file)
		}
	}

	for _, file := range shared.Created {
		if !slices.Contains(created, file) {
			created = append(created, file)
		}
	}

	sayMovedFiles(deps, move.Top, "Created", created)
	sayMovedFiles(deps, move.Top, "Changed", files.Changed)
}

// shareMoved gives every moved folder the shared cache and says which .bazelrc files that wrote.
func shareMoved(deps env, move *initman.Takeover) initman.Changes {
	var (
		out         initman.Changes
		dirs, files []string
		before      [][]byte
	)

	// The project the reader is in comes first, so its line is the one said.
	for _, pkg := range slices.Backward(move.Packages) {
		file := path.Join(pkg.Dir, ".bazelrc")
		full := filepath.Join(move.Root, filepath.FromSlash(file))
		raw, _ := os.ReadFile(full) //nolint:errcheck,gosec // no file is no text
		dirs, files = append(dirs, filepath.Dir(full)), append(files, file)
		before = append(before, raw)
	}

	shareForInit(deps, dirs, bazel.AddImport)

	for i, file := range files {
		raw, err := os.ReadFile(filepath.Join(dirs[i], ".bazelrc"))

		switch {
		case err != nil || bytes.Equal(raw, before[i]):
		case before[i] == nil:
			out.Created = append(out.Created, file)
		default:
			out.Changed = append(out.Changed, file)
		}
	}

	return out
}

func sayMovedFiles(deps env, top, title string, files []string) {
	var folders []string

	inFolder := map[string][]string{}

	for _, file := range files {
		rel, err := filepath.Rel(filepath.FromSlash(top), filepath.FromSlash(file))
		if err != nil {
			rel = file
		}

		folder, name := path.Split(filepath.ToSlash(rel))
		if _, seen := inFolder[folder]; !seen {
			folders = append(folders, folder)
		}

		inFolder[folder] = append(inFolder[folder], initman.Shown(name))
	}

	lines := make([]string, 0, len(folders))

	for _, folder := range folders {
		line := strings.Join(inFolder[folder], ", ")
		if folder != "" {
			line = initman.Shown(folder) + " " + line
		}

		lines = append(lines, line)
	}

	if len(lines) > 0 {
		say.Printf(deps.stdout, "%s: %s\n", title, strings.Join(capped(lines, maxLines), "\n  "))
	}
}

// manifestsMissing lists the folders of the move that have no rattlery.json.
func manifestsMissing(move *initman.Takeover) []string {
	var out []string

	for _, pkg := range move.Packages {
		file := path.Join(pkg.Dir, pack.ManifestFile)

		_, err := os.Lstat(filepath.Join(move.Root, filepath.FromSlash(file)))
		if err != nil {
			out = append(out, file)
		}
	}

	return out
}

func sayAbsent(deps env, dir string) {
	absent := claims.AbsentPackages(dir)
	if len(absent) > 0 {
		deps.errlog.Println("Warning: the build fails as these files are, so nothing is claimed " +
			"yet:\n  - " + strings.Join(absent, "\n  - "))
	}
}
