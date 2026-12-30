package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/rattlery/core/envfile"
	"github.com/rattlery/core/envrun"
	"github.com/rattlery/rtly/internal/agent"
	judging "github.com/rattlery/rtly/internal/judge"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
)

const (
	flagNoEnv    = "--no-env"
	hubTestLimit = 30 * time.Minute
	engineWait   = 20 * time.Second
	heldLine     = 64 << 10
	keptBack     = 8
	shownDigest  = 12
	digestPrefix = "sha256:"
	withoutEnv   = "so the tests run here without the package's environment."
	noEngineHere = "No Docker or Podman, " + withoutEnv
	argsRanHere  = "rtly: with arguments after --, the tests run on this machine, not in the " +
		"package's environment. Run rtly test without them to use it."
	setupNetwork = "Setup has internet and can reach your local network and this machine's " +
		"services. The tests run with no network. --no-env skips the environment."
	limitNote = "Rattlery's server is currently limited to 30 minutes for setup and tests. " +
		"If your package needs longer, write to info@rattlery.dev."
	testQuery = `tests(//...) except attr(tags, "\bmanual\b", tests(//...))`
	// The same list the hub's checker reads, so both run the same tests.
	testFormat = `"" if "IncompatiblePlatformProvider" in providers(target) else ` +
		`"%s\t%s\t%s" % (target.label, target.files_to_run.executable.path, ` +
		`target.files_to_run.executable.short_path)`
	testFields  = 3
	unevaluated = "tests unevaluated"
)

var (
	errListing     = errors.New("cannot read a test that Bazel listed")
	errUnevaluated = errors.New("the tests did not run")
)

type envHostKey struct{}

// envHost is what the environment's tests need from this machine.
type envHost struct {
	// engine gives the argv of a working engine, or what an installed one answered.
	engine func(ctx context.Context) ([]string, string)
	run    func(ctx context.Context, cfg envrun.Config) envrun.Result
	// bazel runs argv in dir and gives its standard output.
	bazel     func(ctx context.Context, dir string, env, argv []string, errs io.Writer) ([]byte, error)
	noteAfter time.Duration
}

func hostOf(ctx context.Context) envHost {
	if host, faked := ctx.Value(envHostKey{}).(envHost); faked {
		return host
	}

	return envHost{engine: findEngine, run: envrun.Run, bazel: bazelSays, noteAfter: hubTestLimit}
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func findEngine(ctx context.Context) ([]string, string) {
	var faults []string

	for _, name := range []string{"docker", "podman"} {
		_, err := exec.LookPath(name)
		if err != nil {
			continue
		}

		var errs bytes.Buffer

		asked, cancel := context.WithTimeout(ctx, engineWait)
		cmd := exec.CommandContext(asked, name, "version") //nolint:gosec // docker or podman
		cmd.Stderr, cmd.WaitDelay = &errs, toolStopWait
		err = cmd.Run()
		late := errors.Is(asked.Err(), context.DeadlineExceeded)

		cancel()

		if err == nil {
			return []string{name}, ""
		}

		line, _, _ := strings.Cut(strings.TrimSpace(errs.String()), "\n")
		if late {
			line = "no answer in " + engineWait.String()
		}

		faults = append(faults, strings.ToUpper(name[:1])+name[1:]+" does not answer: "+
			visible(cmp.Or(strings.TrimSpace(line), err.Error())))
	}

	return nil, strings.Join(faults, ". ")
}

func bazelSays(
	ctx context.Context, dir string, env, argv []string, errs io.Writer,
) ([]byte, error) {
	var out bytes.Buffer

	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // bazel
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, env, &out, errs
	cmd.WaitDelay = toolStopWait

	err := cmd.Run()
	if err != nil {
		return out.Bytes(), fmt.Errorf("run bazel: %w", err)
	}

	return out.Bytes(), nil
}

// envPlan is a package's environment, read and ready to run.
type envPlan struct {
	host    envHost
	engine  []string
	ignored []string
	proxy   map[string]string
	// proxyLines say what setup gets of the user's proxy settings.
	proxyLines []string
	// files holds the package's files, as its archive has them.
	files, sum string
	file       envfile.File
}

// hasEnvFile tells that dir has something under the environment file's name.
func hasEnvFile(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(envfile.Path)))

	return !errors.Is(err, fs.ErrNotExist)
}

// stageFiles copies what the archive of the package at root would hold.
func stageFiles(root, into string) error {
	err := pack.CopyTree(root, into)
	if err != nil {
		return err //nolint:wrapcheck // names the file
	}

	data, err := os.ReadFile(filepath.Join(root, pack.ManifestFile)) //nolint:gosec // the project
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err == nil {
		err = os.WriteFile( //nolint:gosec // inside the staged copy
			filepath.Join(into, pack.ManifestFile),
			data,
			ownerFile,
		)
	}

	if err != nil {
		return fmt.Errorf("copy %s: %w", pack.ManifestFile, err)
	}

	return nil
}

// envWords end the sentence that says why a package's environment is not used.
type envWords struct{ then, noEngine string }

// readPlan reads the environment file among files. Without a plan, out says why.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func readPlan(
	ctx context.Context,
	out io.Writer,
	files string,
	words envWords,
) (*envPlan, envrun.Reason) {
	data, err := os.ReadFile( //nolint:gosec // the staged copy
		filepath.Join(files, filepath.FromSlash(envfile.Path)),
	)
	if errors.Is(err, fs.ErrNotExist) {
		say.Printf(out, "rtly: %s is not among the package's files (does git ignore it?), %s\n",
			envfile.Path, words.then)

		return nil, ""
	}

	var (
		file    envfile.File
		ignored []string
	)

	reason := envfile.ReasonUnreadable
	if err == nil {
		file, ignored, reason = envfile.Parse(data)
	}

	for _, key := range ignored {
		say.Printf(out, "rtly: ignored %s in %s\n", safe(key), envfile.Path)
	}

	if reason != "" {
		say.Printf(out, "rtly: %s: %s, %s\n", envfile.Path, reasonText(reason), words.then)

		return nil, reason
	}

	host := hostOf(ctx)

	engine, fault := host.engine(ctx)
	if engine == nil {
		if fault == "" {
			say.Printf(out, "%s\n", words.noEngine)
		} else {
			say.Printf(out, "rtly: %s, %s\n", fault, words.then)
		}

		return nil, ""
	}

	sum := sha256.Sum256(data)
	proxy, proxyLines := hostProxy(engine)

	return &envPlan{
		host: host, engine: engine, ignored: ignored, files: files,
		sum: hex.EncodeToString(sum[:]), file: file, proxy: proxy, proxyLines: proxyLines,
	}, ""
}

func reasonText(reason envrun.Reason) string {
	texts := map[envrun.Reason]string{
		envrun.ReasonNoFile:           "no environment file",
		envrun.ReasonUnreadable:       "the environment file could not be read",
		envrun.ReasonUnsupported:      "it asks for something we do not run yet",
		envrun.ReasonImageUnavailable: "the image is not public or does not exist",
		envrun.ReasonNotAMD64:         "the image is not x86-64",
		envrun.ReasonImageTooBig:      "the image is over 10 GB",
		envrun.ReasonTooLong:          "setup and tests took over 30 minutes",
		envrun.ReasonSetupFailed:      "a setup command failed",
		envrun.ReasonNoShell:          "the image lacks bash or a basic tool",
		envrun.ReasonDiskFull:         "the server's disk filled",
		envrun.ReasonTestsFailed:      "some tests did not pass",
		envrun.ReasonNoBuild:          "the package has no Bazel tests",
		envrun.ReasonOurFault:         "a fault on our side",
	}

	if text, known := texts[reason]; known {
		return text
	}

	return unevaluated
}

// localText is reasonText for a run on this machine.
func localText(reason envrun.Reason) string {
	texts := map[envrun.Reason]string{
		envrun.ReasonImageUnavailable: "the registry does not have the image or it is not public",
		envrun.ReasonTooLong:          "setup and tests took too long",
		envrun.ReasonDiskFull:         "this machine's disk is full",
		envrun.ReasonOurFault:         "the container engine failed or the image could not be pulled",
	}

	return cmp.Or(texts[reason], reasonText(reason))
}

func failedRun(reason envrun.Reason) bool {
	return reason == envrun.ReasonTestsFailed || reason == envrun.ReasonSetupFailed
}

// listTests asks Bazel for the test targets it built, and where their files are.
func listTests(
	bazel func(verb string, args ...string) ([]byte, error), flags []string,
) ([]envrun.Test, error) {
	root, err := bazel("info", append(slices.Clone(flags), "execution_root")...)
	if err != nil {
		return nil, err
	}

	listed, err := bazel("cquery", append(slices.Clone(flags), "--keep_going",
		"--output=starlark", "--starlark:expr="+testFormat, testQuery)...)
	// With --keep_going a broken target leaves the others listed.
	if err != nil && len(bytes.TrimSpace(listed)) == 0 {
		return nil, err
	}

	return listedTests(string(listed), strings.TrimSpace(string(root)))
}

func listedTests(listed, execRoot string) ([]envrun.Test, error) {
	var tests []envrun.Test

	for line := range strings.SplitSeq(strings.ReplaceAll(listed, "\r", ""), "\n") {
		if line == "" {
			continue
		}

		fields := strings.Split(line, "\t")
		if len(fields) != testFields || !filepath.IsLocal(fields[1]) ||
			!filepath.IsLocal(fields[2]) {
			return nil, fmt.Errorf("%w: %s", errListing, strconv.Quote(line))
		}

		tests = append(tests, envrun.Test{
			Label:    strings.TrimLeft(fields[0], "@"),
			Runfiles: filepath.Join(execRoot, filepath.FromSlash(fields[1])+".runfiles"),
			Exe:      fields[2],
		})
	}

	return tests, nil
}

// announce shows what is about to run. The package wrote these commands, so each line is marked.
func (p *envPlan) announce(out io.Writer) {
	say.Printf(out, "Environment from %s: image %s\n", envfile.Path, safe(p.file.Image))

	for _, step := range p.file.Steps {
		announceStep(out, step)
	}

	for _, name := range slices.Sorted(maps.Keys(p.file.Env)) {
		say.Printf(out, "  containerEnv %s=%s\n", quoted(name), quoted(p.file.Env[name]))
	}

	if p.file.KeepCommand {
		say.Printf(out, "  overrideCommand false: the image's own program starts.\n")
	}

	say.Printf(out, "%s\n", setupNetwork)

	for _, line := range p.proxyLines {
		say.Printf(out, "%s\n", line)
	}
}

func announceStep(out io.Writer, step envfile.Step) {
	name := step.Key
	if step.Name != "" {
		name += " " + step.Name
	}

	command := pasted(step.Argv)
	if len(step.Argv) == 3 && step.Argv[0] == "/bin/sh" && step.Argv[1] == "-c" {
		command = step.Argv[2]
	}

	for place, line := range strings.Split(command, "\n") {
		lead := "    | "
		if place == 0 {
			lead = "  " + safe(name) + ": "
		}

		say.Printf(out, "%s%s\n", lead, visible(line))
	}
}

// quoted escapes what would not print as it is, so it cannot start a line of its own.
func quoted(text string) string {
	if strings.ContainsFunc(text, func(char rune) bool { return !strconv.IsPrint(char) }) {
		return safe(text)
	}

	return text
}

// visible drops what could show a command other than it is, such as direction marks.
func visible(line string) string {
	return say.Clean(strings.Map(func(char rune) rune {
		if unicode.Is(unicode.Cf, char) {
			return -1
		}

		return char
	}, strings.ReplaceAll(line, "\r", " ")))
}

// ran runs the tests in the environment. engineOut takes what the engine, setup and tests print.
func (p *envPlan) ran(
	ctx context.Context, out, engineOut io.Writer, tests []envrun.Test,
) envrun.Result {
	// With --json nothing written to out is shown.
	shown := out
	if _, quiet := out.(replyWriter); quiet {
		shown = engineOut
	}

	p.announce(shown)

	lock := &sync.Mutex{}
	said := &lineWriter{out: lockedWriter{lock: lock, out: engineOut}, held: nil}
	noted := make(chan struct{})
	timer := time.AfterFunc(p.host.noteAfter, func() {
		defer close(noted)

		say.Printf(lockedWriter{lock: lock, out: shown}, "%s\n", limitNote)
	})

	result := p.host.run(ctx, envrun.Config{
		Out: said, PackageDir: p.files, Engine: p.engine, Tests: tests, File: p.file,
		Limit: 0, MaxImage: 0, Proxy: p.proxy,
	})

	if !timer.Stop() {
		<-noted

		addWarning(out, limitNote)
	}

	said.flush()

	return result
}

type lockedWriter struct {
	lock *sync.Mutex
	out  io.Writer
}

func (w lockedWriter) Write(data []byte) (int, error) {
	w.lock.Lock()
	defer w.lock.Unlock()

	return w.out.Write(data) //nolint:wrapcheck // the writer's own
}

func addWarning(out io.Writer, warning string) {
	if reply, ok := out.(replyWriter); ok {
		said, found := reply.reply[warningsKey].([]string)
		if !found {
			said = nil
		}

		reply.reply[warningsKey] = append(said, warning)
	}
}

// sayResult shows how the run ended, and gives why it did not pass, or nothing.
func (p *envPlan) sayResult(out io.Writer, result *envrun.Result) string {
	if result.Digest != "" && !strings.Contains(p.file.Image, "@") {
		say.Printf(out, "rtly: %s is a tag, this run used %s.\n",
			safe(p.file.Image), safe(result.Digest))
	}

	if result.Status == envrun.StatusPassed {
		say.Printf(out, "%s\n", passedLine(p.file.Image, result.Digest))

		return ""
	}

	if result.Detail != "" {
		say.Printf(out, "%s\n", say.Clean(strings.TrimSpace(result.Detail)))
	}

	why := localText(result.Reason)

	if !failedRun(result.Reason) {
		say.Printf(out, "%s\n", unevaluatedLine(why))

		return why
	}

	var failed []string

	for _, test := range result.Tests {
		if !test.Passed {
			failed = append(failed, safe(test.Label))
		}
	}

	if len(failed) > 0 {
		why += ": " + strings.Join(failed[:min(len(failed), namesShown)], ", ")
	}

	return why
}

func passedLine(image, digest string) string {
	digest = strings.TrimPrefix(digest, digestPrefix)

	return "Tests passed in the package's own environment: " + safe(image) +
		" (" + safe(digest[:min(len(digest), shownDigest)]) + "). " +
		"The package wrote this environment. Tests are not proofs."
}

func unevaluatedLine(why string) string {
	if why == unevaluated {
		return "Tests unevaluated. Tests are not proofs."
	}

	return "Tests unevaluated. " + strings.ToUpper(why[:1]) + why[1:] + ". Tests are not proofs."
}

// envReport is judge.Environment with its words.
type envReport judging.Environment

func (e *envReport) line() string {
	if e.Status == envrun.StatusPassed {
		return passedLine(e.Image, e.Digest)
	}

	if e.Status == envrun.StatusQueued || e.Status == envrun.StatusRunning {
		return "Tests in the package's own environment are " + string(e.Status) + "."
	}

	return unevaluatedLine(reasonText(e.Reason))
}

// lineWriter cleans whole lines, since a CI workflow command cut in two would pass say.Clean.
type lineWriter struct {
	out  io.Writer
	held []byte
}

func (w *lineWriter) Write(data []byte) (int, error) {
	w.held = append(w.held, data...)

	for {
		end := bytes.IndexAny(w.held, "\r\n")
		if end < 0 {
			break
		}

		say.Printf(w.out, "%s\n", say.Clean(string(w.held[:end])))
		w.held = w.held[end+1:]
	}

	// An overlong line is broken rather than joined later, so no command forms across the two.
	if len(w.held) > heldLine {
		w.flush()
	}

	return len(data), nil
}

func (w *lineWriter) flush() {
	if len(w.held) > 0 {
		say.Printf(w.out, "%s\n", say.Clean(string(w.held)))
		w.held = nil
	}
}

// testInEnvironment is the part of rtly test after its build.
func testInEnvironment(ctx context.Context, deps env, todo job, flags []string) error {
	plan := todo.env

	environ := append(os.Environ(), noWrapper)

	tests, err := listTests(func(verb string, args ...string) ([]byte, error) {
		var errs bytes.Buffer

		argv := append([]string{bazelName, verb}, args...)

		out, runErr := plan.host.bazel(ctx, todo.root, environ, argv, &errs)
		if runErr != nil {
			say.Printf(deps.stdout, "%s\n", strings.TrimSpace(errs.String()))
		}

		return out, runErr
	}, flags)

	switch {
	case ctx.Err() != nil:
		return errStopped
	case err != nil:
		return fmt.Errorf("list the tests: %w", err)
	case len(tests) == 0:
		say.Printf(deps.stdout, "Bazel ran no tests (none, or all filtered out). It built.\n")

		return nil
	}

	result := plan.ran(ctx, deps.stdout, deps.errlog.Writer(), tests)
	if ctx.Err() != nil {
		return errStopped
	}

	why := plan.sayResult(deps.stdout, &result)

	report := unevaluatedReport(result.Reason, plan.file.Image, plan.sum)
	report.took(&result)
	putEnvironment(deps.stdout, report)

	if why == "" {
		return nil
	}

	kind := errTests
	if !failedRun(result.Reason) {
		kind = errUnevaluated
	}

	return fmt.Errorf("%w in the package's environment (%s). "+
		"To run them here without it, use --no-env", kind, why)
}

// planTest reads the environment of the package at root, and gives what removes its copy.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func planTest(ctx context.Context, deps env, root string) (*envPlan, func()) {
	none := func() {}

	if !hasEnvFile(root) {
		return nil, none
	}

	if agent.Offline() {
		say.Printf(
			deps.stdout,
			"rtly: --offline runs no setup of %s, %s\n",
			envfile.Path,
			withoutEnv,
		)

		return nil, none
	}

	files, err := os.MkdirTemp("", "rtly-env-")
	if err == nil {
		err = stageFiles(root, files)
	}

	remove := func() { removeAll(files) }

	if err != nil {
		say.Printf(deps.stdout, "rtly: the package's files could not be copied (%s), %s\n",
			safe(err.Error()), withoutEnv)
		remove()

		return nil, none
	}

	plan, _ := readPlan(ctx, deps.stdout, files, envWords{then: withoutEnv, noEngine: noEngineHere})
	if plan == nil {
		remove()

		return nil, none
	}

	return plan, remove
}
