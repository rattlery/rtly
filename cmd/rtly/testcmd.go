package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
)

const (
	cmdTest      = "test"
	cmdCheck     = "check"
	bazelName    = "bazel"
	anttSuffix   = ".antt"
	everything   = "//..."
	toolStopWait = 10 * time.Second
	noProgress   = "--noshow_progress"
	keepGoing    = "--keep_going"
	anttManifest = "antt-project.json"
	eventsFlag   = "--build_event_json_file="
	allActions   = "--build_event_publish_all_actions"
	runfileLinks = "--build_runfile_links"
)

var colourCodes = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

type testerKey struct{}

// tester runs bazel or antt in root and gives its exit code.
type tester func(ctx context.Context, root string, out io.Writer, argv []string) (int, error)

// job is one rtly test or rtly check.
type job struct {
	// env is set where rtly test runs the tests in the package's environment.
	env *envPlan
	// read is set for Bazel only.
	read          *readArgs
	command, root string
	extra         []string
}

// readArgs is what rtly finds after -- for Bazel.
type readArgs struct {
	// option is the first one that may leave a proof out.
	option, hint string
	targets      []string
	excluded     []string
	// only is what is built in place of everything, where a check narrows it.
	only       []string
	proofsOnly bool
}

func testCmd(ctx context.Context, deps env, args []string) error {
	return runJob(ctx, deps, cmdTest, args)
}

func checkCmd(ctx context.Context, deps env, args []string) error {
	return runJob(ctx, deps, cmdCheck, args)
}

// runJob runs rtly test or rtly check. With --json only its answer goes to stdout.
func runJob(ctx context.Context, deps env, command string, args []string) error {
	own, report := dropWord(ownArgs(args), flagReport, command, cmdCheck)
	asJSON := slices.Contains(own, flagJSON)

	if !asJSON && report == "" {
		return runWords(ctx, deps, command, args)
	}

	got := &answer{
		report: goals.Report{
			Left: nil, Nothing: "",
			At:       time.Now(),
			Raw:      "",
			Goals:    nil,
			Errors:   nil,
			Tests:    nil,
			Targets:  nil,
			Files:    nil,
			Complete: false,
			CutOff:   false,

			CheckTimes: nil,
		},
		ran:  false,
		root: "",
		said: &strings.Builder{},
	}
	rest := args[len(ownArgs(args)):]
	words := slices.DeleteFunc(
		slices.Clone(own),
		func(word string) bool { return word == flagJSON },
	)
	reply := deps.stdout
	deps.stdout = answerWriter{Writer: reply, answer: got}

	if asJSON {
		screen := deps.errlog.Writer()
		deps.stdout = answerWriter{Writer: screen, answer: got}
		deps.errlog = log.New(heard{under: screen, said: got.said}, "", 0)

		defer got.send(reply, deps)
	}

	err := runWords(ctx, deps, command, slices.Concat(words, rest))
	if report == "" {
		return err
	}

	// The exit code stays that of the check.
	written := writeCheckReport(deps, got)
	if err == nil {
		return written
	}

	if written != nil {
		deps.errlog.Printf("Warning: %s", written)
	}

	return err
}

func answerRoot(out io.Writer, root string) {
	if reply, ok := out.(answerWriter); ok {
		reply.answer.root = root
	}
}

func runWords(ctx context.Context, deps env, command string, args []string) error {
	own := ownArgs(args)
	todo := job{
		command: command,
		root:    "",
		read:    nil,
		extra:   afterDashes(args, len(own)),
		env:     nil,
	}
	own, noEnv := dropWord(own, flagNoEnv, command, cmdTest)
	own, proofs := dropWord(own, flagProofs, command, cmdCheck)

	ctx, stop := stopFor(ctx, command)
	defer stop()

	if len(own) > 1 || len(own) == 1 && strings.HasPrefix(own[0], "-") {
		return usageError(command +
			" takes a project folder, and arguments for bazel or antt after --. " + usageOf(command))
	}

	err := checkHost(ctx, command)
	if err != nil {
		return err
	}

	dir := cmp.Or(strings.Join(own, ""), ".")

	abs, err := folderAt(command, dir)
	if err != nil {
		return err
	}

	root, inBazel := projectOf(abs)
	todo.root = root

	answerRoot(deps.stdout, root)

	if !inBazel && root == "" {
		return usageError("no Rattle project in " + dir + " or above " +
			"(no MODULE.bazel, antt-project.json or rattlery.json): rtly new <name> starts one")
	}

	warnMemory(ctx, deps, root)

	if !inBazel {
		if noEnv == "" {
			sayNoEnvironment(deps.stdout, command, root)
		}

		return runAntt(ctx, deps, todo)
	}

	todo.readArgs(folderIn(root, abs))
	todo.read.proofsOnly = proofs != ""

	return runProject(ctx, deps, todo, noEnv)
}

func sayNoEnvironment(out io.Writer, command, root string) {
	if command == cmdTest && hasEnvFile(root) {
		say.Printf(out, "rtly: environments need a Bazel project, %s\n", withoutEnv)
	}
}

// stopSignals end a run that started a container.
func stopSignals() []os.Signal {
	// Listening to an ignored signal ends the ignoring, and nohup would then not hold.
	return slices.DeleteFunc(
		[]os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}, signal.Ignored,
	)
}

func stopContext(ctx context.Context) (context.Context, context.CancelFunc) {
	heard := stopSignals()
	// NotifyContext with no signal listens to every one.
	if len(heard) == 0 {
		return context.WithCancel(ctx)
	}

	return signal.NotifyContext(ctx, heard...)
}

// stopFor listens for the end of a test run: a closed terminal or a cancelled CI job
// must still take the environment's container away.
func stopFor(ctx context.Context, command string) (context.Context, context.CancelFunc) {
	if command != cmdTest {
		return context.WithCancel(ctx)
	}

	return stopContext(ctx)
}

// dropWord takes a flag out of the words of the command that knows it, and gives it back when it
// was there.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func dropWord(own []string, flag, command, knows string) ([]string, string) {
	if command != knows || !slices.Contains(own, flag) {
		return own, ""
	}

	return slices.DeleteFunc(
		slices.Clone(own),
		func(word string) bool { return word == flag },
	), flag
}

func runProject(ctx context.Context, deps env, todo job, noEnv string) error {
	if todo.command == cmdTest && noEnv == "" && len(todo.extra) == 0 {
		var remove func()

		todo.env, remove = planTest(ctx, deps, todo.root)
		defer remove()
	}

	if todo.command == cmdTest && noEnv == "" && len(todo.extra) > 0 && hasEnvFile(todo.root) {
		defer say.Printf(deps.stdout, "%s\n", argsRanHere)
	}

	return runBazel(ctx, deps, todo)
}

func afterDashes(args []string, own int) []string {
	if own < len(args) {
		return args[own+1:]
	}

	return nil
}

// folderIn is dir as a Bazel package of the workspace at root.
func folderIn(root, dir string) string {
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == "." {
		return ""
	}

	return filepath.ToSlash(rel)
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

// readArgs turns the targets after -- into full labels, read from the package rel.
func (j *job) readArgs(rel string) {
	j.extra = slices.Clone(j.extra)
	j.read = &readArgs{
		targets: nil, excluded: nil, only: nil, option: "", hint: "", proofsOnly: false,
	}
	flag, ended := "", false

	for place, word := range j.extra {
		switch {
		case !ended && word == dashes:
			flag, ended = "", true
		case !ended && strings.HasPrefix(word, "-") && !strings.HasPrefix(word, "-//"):
			flag = j.read.flag(word)
		case flag != "":
			j.read.value(flag, word)
			flag = ""
		default:
			j.extra[place] = j.read.target(word, j.root, rel)
		}
	}
}

// flag gives the flag back when the next word is its value.
func (r *readArgs) flag(word string) string {
	name, _, joined := strings.Cut(word, "=")
	if !harmless(name) {
		r.option = cmp.Or(r.option, word)
	}

	switch {
	case joined, name == "-k", name == keepGoing, name == "--verbose_failures",
		strings.HasPrefix(name, "--no"):
		return ""
	default:
		return word
	}
}

// harmless tells that a flag of Bazel's cannot change what is proved.
func harmless(name string) bool {
	switch name {
	case "-k", keepGoing, "--verbose_failures", noProgress,
		"--jobs", "--show_result", "--color", "--curses", "--disk_cache":
		return true
	default:
		return false
	}
}

func (r *readArgs) value(flag, word string) {
	if strings.HasPrefix(word, "//") || strings.HasPrefix(word, ":") ||
		strings.HasPrefix(word, "@") {
		r.hint = word + " follows " + flag + ", so rtly does not take it for a target: " +
			"write a flag's value with =, and name targets first."
	}
}

func (r *readArgs) target(word, root, rel string) string {
	target, left := strings.CutPrefix(word, "-")
	full := fullLabel(target, root, rel)

	if left {
		r.excluded = append(r.excluded, full)

		return "-" + full
	}

	r.targets = append(r.targets, full)

	return full
}

// fullLabel reads a target such as :a, a, b:a or b/... from the package rel.
func fullLabel(target, root, rel string) string {
	if strings.HasPrefix(target, "//") || strings.HasPrefix(target, "@") {
		return target
	}

	pkg, name, named := strings.Cut(target, ":")
	if !named && !strings.HasSuffix(target, "...") {
		pkg, name, named = "", target, true
		if strings.Contains(target, "/") && holdsBuild(root, filepath.Join(rel, target)) {
			pkg, named = target, false
		}
	}

	full := "//" + filepath.ToSlash(filepath.Join(rel, pkg))
	if named {
		full += ":" + name
	}

	return full
}

// bazelArgs overrides what a bazelrc could use to skip a proof. Arguments after -- come last and win.
func bazelArgs(todo job, flags []string) []string {
	verb, only := "build", []string{everything}
	own := []string{
		noProgress, "--build", "--run_validations", "--output_groups=+default",
		"--build_tag_filters=", "--nobuild_tests_only",
	}

	switch {
	case todo.env != nil:
		own = append(own, runfileLinks)
	case todo.command == cmdTest:
		verb = cmdTest

		own = append(own, "--test_output=errors", "--test_summary=short")
	default:
	}

	switch {
	case len(todo.read.targets) > 0:
		only = nil
	case len(todo.read.only) > 0:
		only = todo.read.only
	default:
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
	sayHint(deps, todo.read.hint)

	events, err := os.CreateTemp("", "rtly-events-*.json")
	if err != nil {
		return fmt.Errorf("make the file for Bazel's record: %w", err)
	}

	defer os.Remove(events.Name()) //nolint:errcheck // a temporary file

	_ = events.Close() //nolint:errcheck // nothing was written

	before := narrowed(ctx, deps, todo, flags)

	argv := bazelArgs(todo, slices.Concat(how.flags, ownFlags(deps, events.Name())))

	got, err := runTool(ctx, deps, run, todo, argv)
	if err != nil {
		return err
	}

	answerOfRun(deps).read(got.out)

	if got.code != exitOK && (got.code != bazelNoTests || todo.command != cmdTest) {
		answerOfRun(deps).tested(todo.command, got.out, events.Name())

		return bazelFailed(deps, todo, got, argv)
	}

	how.cache.built()

	built := readRecord(events.Name())
	proved := proofsAfter(ctx, todo, flags, before, &built)

	if ctx.Err() != nil {
		return errStopped
	}

	passed := sayPassed(deps, todo, got, &built, proved)
	answerOfRun(deps).proved(proved)
	answerOfRun(deps).timed(&built)
	answerOfRun(deps).narrowedTo(todo.read, proved)
	answerOfRun(deps).tested(todo.command, got.out, events.Name())

	return thenInEnvironment(ctx, deps, todo, how.flags, passed)
}

func ownFlags(deps env, events string) []string {
	mine := []string{eventsFlag + events}
	// A report lists what is wrong in every target.
	if answerOfRun(deps) != nil {
		mine = append(mine, keepGoing, allActions)
	}

	return mine
}

// thenInEnvironment runs the tests in the environment, where the build passed and there is one.
func thenInEnvironment(
	ctx context.Context, deps env, todo job, flags []string, passed error,
) error {
	if passed != nil || todo.env == nil {
		return passed
	}

	return testInEnvironment(ctx, deps, todo, append(slices.Clone(flags), runfileLinks))
}

func readyBazel(ctx context.Context, deps env, todo job) ([]string, error) {
	var flags []string

	err := atRoot(ctx, deps, todo.command, todo.root, func() error {
		var err error

		flags, err = readyFlags(ctx, deps, todo.root)
		if err != nil {
			return err
		}

		shareForCheck(deps, todo)

		return nil
	})

	return flags, err
}

// shareForCheck gives rtly test the shared cache as rtly build has it. rtly check changes no file
// of the user's.
func shareForCheck(deps env, todo job) {
	if todo.command == cmdTest {
		shareForInit(deps, []string{todo.root}, editInCI())

		return
	}

	_, _, err := bazel.ShareCache(todo.root, bazel.KeepRC)
	if err != nil {
		deps.errlog.Printf("Warning: %s", err)
	}
}

func sayHint(deps env, hint string) {
	if hint != "" {
		say.Printf(deps.stdout, "%s\n", hint)
	}
}

type caching struct {
	cache proofCache
	flags []string
}

// cacheFor gives the cache the build will fill and the flags to build with.
func cacheFor(deps env, root string, flags []string) caching {
	cache, std := buildCache(root)
	if cache.dir != "" && !usableCache(deps, cache.dir) {
		cache = proofCache{dir: "", stamp: ""}
		flags = slices.Concat(flags, []string{"--disk_cache="})
	}

	_, err := os.Lstat(filepath.Join(root, "bazel-bin"))
	if err != nil && !std && !cache.kept() {
		sayLongBuild(deps.stdout)
		sayOfferStd(deps.stdout, root)
	}

	return caching{cache: cache, flags: flags}
}

// anttSources is what a walk of an antt project met.
type anttSources struct {
	root, unread, linked string
	found                bool
}

func scanAntt(root string) anttSources {
	// WalkDir does not follow a root that is itself a link.
	resolved, err := filepath.EvalSymlinks(root)
	if err == nil {
		root = resolved
	}

	got := anttSources{root: root, unread: "", linked: "", found: false}

	//nolint:errcheck // visit keeps what could not be read
	_ = filepath.WalkDir(root, got.visit)

	return got
}

func (a *anttSources) visit(path string, entry fs.DirEntry, err error) error {
	if err != nil {
		a.lost(path)

		return nil //nolint:nilerr // the walk goes on past what it cannot read
	}

	switch {
	case entry.IsDir() && path != a.root && strings.HasPrefix(entry.Name(), "."):
		return filepath.SkipDir
	case entry.Type()&fs.ModeSymlink != 0 && isFolder(path):
		a.linked = path
	case !entry.IsDir() && strings.HasSuffix(entry.Name(), anttSuffix):
		a.found = true
	default:
	}

	return nil
}

func (a *anttSources) lost(path string) {
	rel := folderIn(a.root, path)
	top, _, _ := strings.Cut(rel, "/")

	if rel == "" || pack.SourceFolder(top) {
		a.unread = path
	}
}

func isFolder(path string) bool {
	info, err := os.Stat(path)

	return err == nil && info.IsDir()
}

func (a *anttSources) unreadError() error {
	if a.unread == "" {
		return nil
	}

	return fmt.Errorf("%w: %s, so rtly cannot say every proof was checked. "+
		"Make it readable or move it out of the project", errUnread, a.unread)
}

func runAntt(ctx context.Context, deps env, todo job) error {
	sources := scanAntt(todo.root)
	if !sources.found {
		err := sources.unreadError()
		if err != nil {
			return err
		}

		if sources.linked != "" {
			say.Printf(deps.stdout, "%s is a linked folder, which rtly does not look into.\n",
				sources.linked)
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

	answerOfRun(deps).read(got.out)

	if got.code != exitOK {
		return anttFailed(deps, todo, got, argv)
	}

	err = sources.unreadError()
	if err != nil {
		return err
	}

	err = sayAnttPassed(deps, todo, got)
	answerOfRun(deps).antt(todo.extra, err)

	return err
}

func readyAntt(ctx context.Context, deps env, root string) (string, error) {
	err := fetchToolchain(ctx, deps, root, lacksAntt(root), 0, func(line string) {
		say.Printf(deps.stdout, "%s\n", line)
	})
	if err != nil {
		return "", err
	}

	path, err := claims.Antt()
	if errors.Is(err, claims.ErrNoOwn) {
		return "", claims.ErrNoOwn
	}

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
