package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
)

const (
	cmdTest      = "test"
	cmdCheck     = "check"
	bazelName    = "bazel"
	anttSuffix   = ".antt"
	everything   = "//..."
	toolStopWait = 10 * time.Second
	noProgress   = "--noshow_progress"
	anttManifest = "antt-project.json"
	eventsFlag   = "--build_event_json_file="
)

var (
	errRattleHost = errors.New("rattle builds only on x86-64 Linux")
	colourCodes   = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
)

type testerKey struct{}

// tester runs bazel or antt in root and gives its exit code.
type tester func(ctx context.Context, root string, out io.Writer, argv []string) (int, error)

// job is one rtly test or rtly check.
type job struct {
	command, root string
	extra         []string
}

func testCmd(ctx context.Context, deps env, args []string) error {
	return runJob(ctx, deps, cmdTest, args)
}

func checkCmd(ctx context.Context, deps env, args []string) error {
	return runJob(ctx, deps, cmdCheck, args)
}

func runJob(ctx context.Context, deps env, command string, args []string) error {
	own := ownArgs(args)
	todo := job{command: command, root: "", extra: afterDashes(args, len(own))}

	if len(own) > 1 || len(own) == 1 && strings.HasPrefix(own[0], "-") {
		return usageError(command +
			" takes a project folder, and arguments for bazel or antt after --. " + usageOf(command))
	}

	err := rattleHost(ctx, command)
	if err != nil {
		return err
	}

	dir := "."
	if len(own) == 1 {
		dir = own[0]
	}

	abs, err := folderAt(command, dir)
	if err != nil {
		return err
	}

	root, inBazel := projectOf(abs)
	todo.root = root

	switch {
	case inBazel:
		todo.extra = fromRoot(todo.extra, root, abs)

		return runBazel(ctx, deps, todo)
	case root == "":
		return usageError("no Rattle project in " + dir + " or above " +
			"(no MODULE.bazel, antt-project.json or rattlery.json): rtly new <name> starts one")
	default:
		return runAntt(ctx, deps, todo)
	}
}

func afterDashes(args []string, own int) []string {
	if own < len(args) {
		return args[own+1:]
	}

	return nil
}

// fromRoot rewrites labels such as :a, which Bazel would read from the root it runs in.
func fromRoot(extra []string, root, dir string) []string {
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == "." {
		rel = ""
	}

	out := slices.Clone(extra)

	for at, word := range out {
		if strings.HasPrefix(word, ":") {
			out[at] = "//" + filepath.ToSlash(rel) + word
		}
	}

	return out
}

// projectOf gives the root of dir's project, and whether Bazel builds it.
func projectOf(dir string) (string, bool) {
	root, err := core.Workspace(dir)
	// The nearer project wins, so an antt project inside a Bazel one is checked itself.
	if err == nil && len(nearest(dir, anttManifest)) <= len(root) {
		return root, true
	}

	return nearest(dir, anttManifest, pack.ManifestFile), false
}

func rattleHost(ctx context.Context, command string) error {
	host := thisMachine(ctx)

	err := toolchain.CheckPlatform(host.goos, host.goarch, host.cpuinfo)
	if err == nil {
		return nil
	}

	return fmt.Errorf("%w (%w): run rtly %s on an x86-64 Linux machine with AVX2",
		errRattleHost, err, command)
}

func nearest(dir string, names ...string) string {
	for ; ; dir = filepath.Dir(dir) {
		for _, name := range names {
			_, err := os.Stat(filepath.Join(dir, name))
			if err == nil {
				return dir
			}
		}

		if dir == filepath.Dir(dir) {
			return ""
		}
	}
}

func isTarget(word string) bool {
	return slices.ContainsFunc([]string{"//", ":", "@", "-//"}, func(start string) bool {
		return strings.HasPrefix(word, start)
	})
}

// afterFlag tells that extra[at] may be the value of the flag before it.
func afterFlag(extra []string, at int) bool {
	if at == 0 || strings.HasPrefix(extra[at], "-") {
		return false
	}

	before := extra[at-1]

	return strings.HasPrefix(before, "-") && before != dashes && !isTarget(before) &&
		!strings.Contains(before, "=")
}

// targets are the Bazel targets named after --, which run instead of all of them.
func targets(extra []string) []string {
	var named []string

	for at, word := range extra {
		if isTarget(word) && !strings.HasPrefix(word, "-") && !afterFlag(extra, at) {
			named = append(named, word)
		}
	}

	return named
}

// ownOption is the first word after -- that is not a target, or empty.
func ownOption(extra []string) string {
	for _, word := range extra {
		if word != dashes && !isTarget(word) {
			return word
		}
	}

	return ""
}

func sayValueHint(deps env, extra []string) {
	for at, word := range extra {
		if afterFlag(extra, at) {
			say.Printf(deps.stdout, "%s follows %s, so rtly does not take it for a target: "+
				"write a flag's value with =, and name targets first.\n", word, extra[at-1])

			return
		}
	}
}

// bazelArgs overrides what a bazelrc could use to skip a proof. Arguments after -- come last and win.
func bazelArgs(todo job, flags []string) []string {
	verb, only := "build", []string{everything}
	own := []string{
		noProgress, "--build", "--run_validations", "--output_groups=+default",
		"--build_tag_filters=", "--nobuild_tests_only",
	}

	if todo.command == cmdTest {
		verb = cmdTest

		own = append(own, "--test_output=errors", "--test_summary=short")
	}

	if len(targets(todo.extra)) > 0 {
		only = nil
	}

	return slices.Concat([]string{bazelName, verb}, flags, own, only, todo.extra)
}

func runBazel(ctx context.Context, deps env, todo job) error {
	run, faked := ctx.Value(testerKey{}).(tester)
	if !faked {
		err := checkBuildTools(ctx)
		if err != nil {
			return err
		}

		run = execTool
	}

	flags, err := readyBazel(ctx, deps, todo)
	if err != nil {
		return err
	}

	how := cacheFor(deps, todo.root, flags)
	sayValueHint(deps, todo.extra)

	events, err := os.CreateTemp("", "rtly-events-*.json")
	if err != nil {
		return fmt.Errorf("make the file for Bazel's record: %w", err)
	}

	defer os.Remove(events.Name()) //nolint:errcheck // a temporary file

	_ = events.Close() //nolint:errcheck // nothing was written

	argv := bazelArgs(todo, slices.Concat(how.flags, []string{eventsFlag + events.Name()}))

	got, err := runTool(ctx, deps, run, todo, argv)
	if err != nil {
		return err
	}

	if got.code != exitOK && (got.code != bazelNoTests || todo.command != cmdTest) {
		return bazelFailed(deps, todo, got, argv)
	}

	how.cache.built()

	built := readRecord(events.Name())
	proved := askProofs(ctx, todo, flags).within(&built)

	if ctx.Err() != nil {
		return errStopped
	}

	return sayPassed(deps, todo, got, &built, proved)
}

func readyBazel(ctx context.Context, deps env, todo job) ([]string, error) {
	var flags []string

	err := atRoot(ctx, deps, todo.command, todo.root, func() error {
		var err error

		flags, err = readyFlags(ctx, deps, todo.root)
		if err != nil {
			return err
		}

		// KeepRC: these two commands change no file of the user's.
		_, _, cacheErr := bazel.ShareCache(todo.root, bazel.KeepRC)
		if cacheErr != nil {
			deps.errlog.Printf("Warning: %s", cacheErr)
		}

		return nil
	})

	return flags, err
}

type caching struct {
	cache proofCache
	flags []string
}

// cacheFor gives the cache the build will fill and the flags to build with.
func cacheFor(deps env, root string, flags []string) caching {
	cache := projectProofCache(root)
	if cache.dir != "" && !usableCache(deps, cache.dir) {
		cache = proofCache{dir: "", stamp: ""}
		flags = slices.Concat(flags, []string{"--disk_cache="})
	}

	_, err := os.Lstat(filepath.Join(root, "bazel-bin"))
	if err != nil && !cache.kept() {
		sayLongBuild(deps.stdout)
	}

	return caching{cache: cache, flags: flags}
}

// anttSources is what a walk of an antt project met.
type anttSources struct {
	root, unread  string
	found, linked bool
}

func scanAntt(root string) anttSources {
	// WalkDir does not follow a root that is itself a link.
	resolved, err := filepath.EvalSymlinks(root)
	if err == nil {
		root = resolved
	}

	got := anttSources{root: root, unread: "", found: false, linked: false}

	//nolint:errcheck // visit keeps what could not be read
	_ = filepath.WalkDir(root, got.visit)

	return got
}

func (a *anttSources) visit(path string, entry fs.DirEntry, err error) error {
	switch {
	case err != nil:
		a.unread = path
	case entry.IsDir() && path != a.root && strings.HasPrefix(entry.Name(), "."):
		return filepath.SkipDir
	case entry.Type()&fs.ModeSymlink != 0 && isFolder(path):
		a.linked = true
	case !entry.IsDir() && strings.HasSuffix(entry.Name(), anttSuffix):
		a.found = true
	default:
	}

	return nil
}

func isFolder(path string) bool {
	info, err := os.Stat(path)

	return err == nil && info.IsDir()
}

func (a *anttSources) unreadError() error {
	if a.unread == "" {
		return nil
	}

	return fmt.Errorf("%w: %s, so rtly cannot say every proof was checked", errUnread, a.unread)
}

// forAntt says whether antt has to decide: it follows links, which the walk does not.
func (a *anttSources) forAntt() bool {
	_, err := os.Stat(filepath.Join(a.root, anttManifest))

	return a.found || a.linked || a.unread != "" && err == nil
}

func runAntt(ctx context.Context, deps env, todo job) error {
	sources := scanAntt(todo.root)
	if !sources.forAntt() {
		err := sources.unreadError()
		if err != nil {
			return err
		}

		return sayNoSource(deps, todo)
	}

	run, faked := ctx.Value(testerKey{}).(tester)
	path := anttTool

	if !faked {
		var err error

		run = execTool

		path, err = readyAntt(ctx, deps, todo.root)
		if err != nil {
			return err
		}
	}

	argv := slices.Concat([]string{path, "check"}, todo.extra, []string{todo.root})

	got, err := runTool(ctx, deps, run, todo, argv)
	if err != nil {
		return err
	}

	if got.code != exitOK {
		return anttFailed(deps, todo, got, argv)
	}

	err = sources.unreadError()
	if err != nil {
		return err
	}

	return sayAnttPassed(deps, todo)
}

func readyAntt(ctx context.Context, deps env, root string) (string, error) {
	err := fetchToolchain(ctx, deps, root, lacksAntt(root), 0, func(line string) {
		say.Printf(deps.stdout, "%s\n", line)
	})
	if err != nil {
		return "", err
	}

	path, err := claims.Antt()
	if err != nil {
		return "", claims.ErrNoAntt
	}

	if note := claims.OtherAntt(); note != "" {
		deps.errlog.Printf("Note: %s", note)
	}

	return path, nil
}

// lacksAntt also covers a project that has only antt-project.json.
func lacksAntt(root string) func() bool {
	return func() bool {
		_, err := claims.Antt()

		return err != nil || lacksToolchain(root)()
	}
}

type ran struct {
	out  string
	code int
}

// runTool keeps the output to itself, unless arguments after -- may have asked for more of it.
func runTool(ctx context.Context, deps env, run tester, todo job, argv []string) (ran, error) {
	kept := &tailBuffer{data: nil, limit: bazelOutput}

	var out io.Writer = kept

	stop := func() {}

	if len(todo.extra) > 0 {
		out = io.MultiWriter(kept, deps.errlog.Writer())
	} else {
		ticking := &bazelRunner{ticks: deps.progress} //nolint:exhaustruct_v5 // only ticks is read
		stop = ticking.showElapsed()
	}

	code, err := run(ctx, todo.root, out, argv)

	stop()

	switch {
	case ctx.Err() != nil:
		return ran{code: 0, out: ""}, errStopped
	case err != nil:
		return ran{code: 0, out: ""}, err
	default:
		plain := colourCodes.ReplaceAllString(string(kept.data), "")

		return ran{code: code, out: strings.ReplaceAll(plain, "\r", "")}, nil
	}
}

func execTool(ctx context.Context, root string, out io.Writer, argv []string) (int, error) {
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return 0, claims.ErrNoBazel
	}

	args := argv[1:]
	if argv[0] == bazelName && agent.Offline() {
		args = slices.Insert(slices.Clone(args), 1, "--nofetch")
	}

	cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // bazel or antt
	cmd.Dir, cmd.Stdout, cmd.Stderr = root, out, out

	cmd.Env = append(os.Environ(), noWrapper)
	// Bazel's server goes on when its client is killed, and ends the command on an interrupt.
	cmd.Cancel = func() error {
		if cmd.Process.Signal(os.Interrupt) != nil {
			return cmd.Process.Kill()
		}

		return nil
	}
	cmd.WaitDelay = toolStopWait

	err = cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return exit.ExitCode(), nil
	}

	if err != nil {
		return 0, fmt.Errorf("run %s: %w", argv[0], err)
	}

	return exitOK, nil
}
