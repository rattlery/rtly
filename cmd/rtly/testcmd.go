package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
)

const (
	cmdTest   = "test"
	cmdCheck  = "check"
	testArgs  = 1
	bazelName = "bazel"
)

// Bazel's exit codes for bazel test.
const (
	bazelTestsFailed = 3
	bazelNoTests     = 4
)

var (
	errRattleHost  = errors.New("rattle builds only on x86-64 Linux")
	errTestsFailed = errors.New("the tests failed")
	passedTest     = regexp.MustCompile(`(?m)^//\S+\s+(?:\(cached\) )?PASSED`)
	failedTest     = regexp.MustCompile(`(?m)^//\S+\s+(?:FAILED|TIMEOUT)[^\r\n]*`)
)

type testerKey struct{}

// tester runs bazel or antt in root and gives its exit code.
type tester func(ctx context.Context, root string, out io.Writer, argv []string) (int, error)

func rattleHost(ctx context.Context, command string) error {
	host := thisMachine(ctx)

	err := toolchain.CheckPlatform(host.goos, host.goarch, host.cpuinfo)
	if err == nil {
		return nil
	}

	return fmt.Errorf("%w (%w): run rtly %s in CI: rtly init --ci writes a workflow "+
		"that builds and proves there", errRattleHost, err, command)
}

func testCmd(ctx context.Context, deps env, args []string) error {
	own := ownArgs(args)

	var extra []string
	if len(own) < len(args) {
		extra = args[len(own)+1:]
	}

	if len(own) > 1 || len(own) == 1 && strings.HasPrefix(own[0], "-") {
		return usageError(
			"test takes a project folder, and arguments for bazel or antt after --. " +
				usageOf(cmdTest),
		)
	}

	err := rattleHost(ctx, cmdTest)
	if err != nil {
		return err
	}

	dir := "."
	if len(own) == 1 {
		dir = own[0]
	}

	abs, err := folderAt(cmdTest, dir)
	if err != nil {
		return err
	}

	root, err := core.Workspace(abs)
	if err == nil {
		return testBazel(ctx, deps, root, extra)
	}

	root = anttProject(abs)
	if root == "" {
		return usageError("no Rattle project in " + dir + " or above " +
			"(no MODULE.bazel, antt-project.json or rattlery.json): rtly new <name> starts one")
	}

	return testAntt(ctx, deps, root, extra)
}

func anttProject(dir string) string {
	for ; ; dir = filepath.Dir(dir) {
		for _, name := range []string{"antt-project.json", pack.ManifestFile} {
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

func testBazel(ctx context.Context, deps env, root string, extra []string) error {
	run, faked := ctx.Value(testerKey{}).(tester)
	if !faked {
		err := checkBuildTools(ctx)
		if err != nil {
			return err
		}

		run = execTest
	}

	flags, cache, err := testFlags(ctx, deps, root)
	if err != nil {
		return err
	}

	_, err = os.Lstat(filepath.Join(root, "bazel-bin"))
	if err != nil && !cache.kept() {
		sayLongBuild(deps.stdout)
	}

	argv := slices.Concat([]string{bazelName, cmdTest}, flags,
		[]string{"--test_output=errors", "--test_summary=short", "//..."}, extra)

	got, err := runTest(ctx, deps, run, root, extra, argv)
	if err != nil {
		return err
	}

	return sayTested(deps, cache, got, argv)
}

func testFlags(ctx context.Context, deps env, root string) ([]string, proofCache, error) {
	var flags []string

	err := atRoot(ctx, deps, cmdTest, root, func() error {
		var err error

		flags, err = readyFlags(ctx, deps, root)

		return err
	})
	if err != nil {
		return nil, proofCache{dir: "", stamp: ""}, err
	}

	cache := projectProofCache(root)
	if cache.dir != "" && !usableCache(deps, cache.dir) {
		cache = proofCache{dir: "", stamp: ""}
		flags = slices.Concat(flags, []string{"--disk_cache="})
	}

	return flags, cache, nil
}

func sayTested(deps env, cache proofCache, got ran, argv []string) error {
	code, out := got.code, got.out

	switch code {
	case exitOK:
		cache.built()
		say.Printf(deps.stdout, "Passed: the proofs checked and %s passed.\n",
			testCount(len(passedTest.FindAllString(out, -1))))

		return nil
	case bazelNoTests:
		cache.built()
		say.Printf(deps.stdout, "This project has no tests (no rattle_test). "+
			"It built and its proofs checked.\n")

		return nil
	case bazelTestsFailed:
		for _, line := range failedTest.FindAllString(out, -1) {
			say.Printf(deps.stdout, "%s\n", line)
		}

		return testFailed(deps, out[max(0, len(out)-stderrTail):], argv)
	default:
		if first := claims.FirstError(out); first != "" {
			return testFailed(deps, first, argv)
		}

		return testFailed(deps, out[max(0, len(out)-stderrTail):], argv)
	}
}

func testAntt(ctx context.Context, deps env, root string, extra []string) error {
	if !claims.HasSource(root) {
		say.Printf(
			deps.stdout,
			"This project has no Rattle or AnTT source, so there is nothing to test.\n",
		)

		return nil
	}

	run, faked := ctx.Value(testerKey{}).(tester)
	path := anttTool

	if !faked {
		run = execTest

		err := fetchToolchain(ctx, deps, root, lacksToolchain(root), 0, func(line string) {
			say.Printf(deps.stdout, "%s\n", line)
		})
		if err != nil {
			return err
		}

		path, err = claims.Antt()
		if err != nil {
			return claims.ErrNoAntt
		}

		if note := claims.OtherAntt(); note != "" {
			deps.errlog.Printf("Note: %s", note)
		}
	}

	argv := slices.Concat([]string{path, "check"}, extra, []string{root})

	got, err := runTest(ctx, deps, run, root, extra, argv)
	if err != nil {
		return err
	}

	code, out := got.code, got.out
	if code == exitOK {
		say.Printf(
			deps.stdout,
			"Passed: antt checked the proofs. Without Bazel there are no other tests.\n",
		)

		return nil
	}

	first := claims.FirstError(out)
	if first == "" {
		first = out[max(0, len(out)-stderrTail):]
	}

	return testFailed(deps, first, argv)
}

type ran struct {
	out  string
	code int
}

// runTest keeps the output to itself, unless arguments after -- may have asked for more of it.
func runTest(
	ctx context.Context, deps env, run tester, root string, extra, argv []string,
) (ran, error) {
	kept := &tailBuffer{data: nil, limit: bazelOutput}

	var out io.Writer = kept

	stop := func() {}

	if len(extra) > 0 {
		out = io.MultiWriter(kept, deps.errlog.Writer())
	} else {
		ticking := &bazelRunner{ticks: deps.progress} //nolint:exhaustruct_v5 // only ticks is read
		stop = ticking.showElapsed()
	}

	code, err := run(ctx, root, out, argv)

	stop()

	switch {
	case ctx.Err() != nil:
		return ran{code: 0, out: ""}, errStopped
	case err != nil:
		return ran{code: 0, out: ""}, err
	default:
		return ran{code: code, out: strings.ReplaceAll(string(kept.data), "\r", "")}, nil
	}
}

func testFailed(deps env, shown string, argv []string) error {
	say.Printf(deps.stdout, "%s\n", strings.TrimSpace(shown))

	name := filepath.Base(argv[0])

	return fmt.Errorf("%w. To see all of the output, run: %s %s",
		errTestsFailed, name, strings.Join(argv[1:], " "))
}

func testCount(count int) string {
	if count == 1 {
		return "1 test"
	}

	return fmt.Sprintf("%d tests", count)
}

func execTest(ctx context.Context, root string, out io.Writer, argv []string) (int, error) {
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
	cmd.WaitDelay = anttWaitDelay

	err = cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return exit.ExitCode(), nil
	}

	if err != nil {
		return 0, fmt.Errorf("run %s: %w", argv[0], err)
	}

	return exitOK, nil
}

func checkCmd(ctx context.Context, deps env, args []string) error {
	if len(args) == 1 && strings.HasPrefix(args[0], "-") {
		return usageError("check takes a package folder. " + usageOf(cmdCheck))
	}

	err := rattleHost(ctx, cmdCheck)
	if err != nil {
		return err
	}

	opts := publishOpts{bundle: nil, confirm: "", dir: ".", yes: false, inCI: false, dryRun: true}

	if len(args) == 1 {
		opts.dir = args[0]
	}

	ctx, siblings := withSiblings(ctx)
	defer siblings.restore(deps, nil)

	return runPublish(context.WithValue(ctx, proveKey{}, true), deps, &opts)
}

// proveKey turns a publish dry run into rtly check.
type proveKey struct{}

func proving(ctx context.Context) bool {
	return ctx.Value(proveKey{}) != nil
}

// proveDry builds and proves as a publish does, and says what it would claim.
func proveDry(ctx context.Context, deps env, dir string) error {
	if !proving(ctx) {
		return nil
	}

	err := fetchToolchain(ctx, deps, dir, lacksToolchain(dir), 0, func(line string) {
		say.Printf(deps.stdout, "%s\n", line)
	})
	if err != nil {
		return err
	}

	sayFromNothing(deps.stdout, dir)

	got, err := gatherClaims(ctx, deps, dir)
	if err != nil {
		return err
	}

	sayClaimWarnings(deps, dir, got)
	warn(deps, claims.WeakClaims(dir, got.Claims))
	summarise(func(line ...any) { say.Printf(deps.stdout, "%s\n", line...) }, got)

	if line := claims.Total(got.Claims); line != "" {
		say.Printf(deps.stdout, "%s. rtly claims --json prints each one.\n", line)
	}

	return nil
}
