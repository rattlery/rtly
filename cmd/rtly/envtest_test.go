package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/core/envfile"
	"github.com/rattlery/core/envrun"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

const (
	envJSON = `{"image":"postgres:17","onCreateCommand":"initdb","forwardPorts":[1]}`
	envRan  = "Environment from " + envfile.Path + ": image docker.io/library/postgres:17"
	envSum  = "sha256:0123456789abcdef"
)

type envRig struct {
	proxy map[string]string
	// said is what a broken build prints.
	said        string
	files, argv []string
	engine      []string
	result      envrun.Result
	asked, ran  int
	wait        time.Duration
	note        time.Duration
	broken      bool
	// unbuilt is a build that fails with a test listed all the same.
	unbuilt bool
}

func newEnvRig() *envRig {
	return &envRig{
		result: envrun.Result{
			Status: envrun.StatusPassed, Reason: "", Detail: "", Image: "postgres:17",
			Digest: envSum, Tests: []envrun.Outcome{{Label: "//:one", Passed: true}}, Took: 0,
		},
		files:  nil,
		argv:   nil,
		broken: false, unbuilt: false,
		said:   "",
		proxy:  nil,
		asked:  0,
		ran:    0,
		engine: []string{"docker"},
		wait:   0,
		note:   time.Hour,
	}
}

func (r *envRig) fake(ctx context.Context) context.Context {
	return context.WithValue(ctx, envHostKey{}, envHost{
		engine: func(context.Context) ([]string, string) {
			r.asked++

			return r.engine, ""
		},
		run: func(_ context.Context, cfg envrun.Config) envrun.Result {
			r.ran++
			r.files, r.proxy = stagedNames(cfg.PackageDir), cfg.Proxy

			time.Sleep(r.wait)

			return r.result
		},
		bazel: func(_ context.Context, _ string, _, argv []string, errs io.Writer) ([]byte, error) {
			r.argv = append(r.argv, strings.Join(argv, " "))

			switch {
			case r.unbuilt && slices.Contains(argv, "build"):
				return nil, errListing
			case r.broken && slices.Contains(argv, "build"):
				_, err := io.WriteString(errs, r.said)

				return nil, errors.Join(err, errListing)
			case r.broken && slices.Contains(argv, "cquery"):
				return nil, nil
			case slices.Contains(argv, "info"):
				return []byte("/execroot\n"), nil
			case slices.Contains(argv, "cquery"):
				return []byte("@@//:one\tbazel-out/bin/one\tone\n"), nil
			}

			return nil, nil
		},
		noteAfter: r.note,
	})
}

func stagedNames(dir string) []string {
	var found []string

	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			found = append(
				found,
				filepath.ToSlash(strings.TrimPrefix(path, dir+string(filepath.Separator))),
			)
		}

		return err
	})
	if err != nil {
		return []string{err.Error()}
	}

	return found
}

func envProject(t *testing.T) context.Context {
	t.Helper()

	ctx := testProject(t)
	put(t, filepath.Join("..", filepath.FromSlash(envfile.Path)), envJSON)

	return ctx
}

func TestTestRunsInEnvironment(t *testing.T) { //nolint:paralleltest // t.Chdir
	ctx := envProject(t)
	rig := newEnvRig()

	var argv []string

	out := rtlyIn(rig.fake(fakeTester(ctx, exitOK, "", &argv)), t, exitOK, cmdTest)
	has(
		t,
		out,
		envRan,
		"onCreateCommand: initdb",
		"rtly: ignored forwardPorts in "+envfile.Path,
		"docker.io/library/postgres:17 is a tag, this run used "+envSum,
		"Tests passed in the package's own environment: docker.io/library/postgres:17 (0123456789ab).",
		"The package wrote this environment. Tests are not proofs.",
		setupNetwork,
	)

	if !slices.Contains(argv, "build") || !slices.Contains(argv, runfileLinks) ||
		slices.Contains(argv, flagNoEnv) || rig.ran != 1 {
		t.Error(argv, rig.ran)
	}

	git := func(name string) bool { return strings.HasPrefix(name, ".git/") }
	if !slices.Contains(rig.files, envfile.Path) || !slices.Contains(rig.files, "src/lib.rt") ||
		slices.ContainsFunc(rig.files, git) {
		t.Error(rig.files)
	}

	rig.result.Status, rig.result.Reason = envrun.StatusUnevaluated, envrun.ReasonTestsFailed
	rig.result.Tests[0].Passed = false

	out = rtlyIn(rig.fake(fakeTester(ctx, exitOK, "", &argv)), t, exitRefused, cmdTest)
	has(t, out, "some tests did not pass: //:one", "use "+flagNoEnv)
}

func TestNoEngineStillProvesAndTests(t *testing.T) { //nolint:paralleltest // t.Chdir
	ctx := envProject(t)
	rig := newEnvRig()
	rig.engine = nil

	var argv []string

	passed := builtEvent("//:mylib") + testEvent("//:a", "PASSED")
	out := rtlyIn(rig.fake(fakeTester(ctx, exitOK, passed, &argv)), t, exitOK, cmdTest)
	has(t, out, noEngineHere, "1 test passed", "Proofs hold")

	if !slices.Contains(argv, cmdTest) || rig.ran != 0 {
		t.Error(argv, rig.ran)
	}
}

func TestLongRunNamesTheHubLimit(t *testing.T) { //nolint:paralleltest // t.Chdir
	ctx := envProject(t)
	rig := newEnvRig()
	rig.note, rig.wait = time.Millisecond, 200*time.Millisecond

	var argv []string

	out := rtlyIn(rig.fake(fakeTester(ctx, exitOK, "", &argv)), t, exitOK, cmdTest)
	has(t, out, limitNote, "Tests passed")
}

func TestNoEnvFlag(t *testing.T) { //nolint:paralleltest // t.Chdir
	ctx := envProject(t)
	rig := newEnvRig()

	for _, args := range [][]string{{cmdTest, flagNoEnv}, {cmdTest, "--", "--test_output=all"}} {
		var argv []string

		out := rtlyIn(rig.fake(fakeTester(ctx, exitOK, "", &argv)), t, exitOK, args...)
		lacks(t, out, envRan)

		if strings.Contains(out, argsRanHere) != slices.Contains(args, "--") {
			t.Error(args, out)
		}

		if !slices.Contains(argv, cmdTest) || slices.Contains(argv, flagNoEnv) {
			t.Error(args, argv)
		}
	}

	if rig.asked != 0 || rig.ran != 0 {
		t.Error(rig.asked, rig.ran)
	}

	var argv []string

	failed := fakeTester(ctx, bazelTestsFailed, testEvent("//:a", "FAILED"), &argv)
	has(
		t,
		rtlyIn(rig.fake(failed), t, exitRefused, cmdTest, "--", "--test_output=all"),
		argsRanHere,
	)

	bare := testProject(t)
	lacks(t, rtlyIn(rig.fake(fakeTester(bare, exitOK, "", &argv)), t, exitOK,
		cmdTest, "--", "--test_output=all"), argsRanHere)
}

// recheckWithEnv runs rtly recheck on a package that has an environment file.
func recheckWithEnv(t *testing.T, rig *envRig) func(skip bool) (string, map[string]any, error) {
	t.Helper()

	data := fetchtest.TarFiles(t, "module lib\n", "name = \"x\"\n",
		map[string]string{envfile.Path: envJSON, buildBazel: ""})
	hub := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Time: time.Time{}, Claims: recheckClaims, Data: data},
	})

	spec, err := fetch.ParseSpec(libName + "@" + ver100)
	if err != nil {
		t.Fatal(err)
	}

	return func(skip bool) (string, map[string]any, error) {
		t.Chdir(t.TempDir())

		var out bytes.Buffer

		reply := map[string]any{}
		ctx := context.WithValue(rig.fake(context.Background()), recheckEnvKey{},
			recheckEnv{engine: &out, ticks: &out, skip: skip})
		runErr := runRecheck(ctx, replyWriter{Writer: &out, reply: reply}, hub.Client(),
			picked(reproducing("sorted"), localHash), spec)

		return out.String(), reply, runErr
	}
}

func wantPassedReport(t *testing.T, report *envReport) {
	t.Helper()

	if report.Status != envrun.StatusPassed || report.Passed != 1 || report.Digest != envSum ||
		report.FileSHA256 == "" || report.Time == "" {
		t.Error(*report)
	}
}

func TestRecheckRunsEnvironment(t *testing.T) { //nolint:paralleltest // t.Chdir
	rig := newEnvRig()
	once := recheckWithEnv(t, rig)

	out, reply, err := once(false)
	has(t, out, envRan, "Tests passed in the package's own environment")

	report, ok := reply[keyEnvironment].(*envReport)
	if err != nil || !ok {
		t.Fatal(err, reply, out)
	}

	wantPassedReport(t, report)

	rig.result.Status, rig.result.Reason = envrun.StatusUnevaluated, envrun.ReasonSetupFailed

	out, _, err = once(false)
	if err == nil || !strings.Contains(err.Error(), "a setup command failed") {
		t.Fatal(err, out)
	}

	out, reply, err = once(true)
	lacks(t, out, envRan)

	if err != nil || reply[keyEnvironment] != nil || rig.ran != 2 {
		t.Fatal(err, reply, rig.ran)
	}
}

func hubSayingEnvironment(object string) string {
	const status = `"status":"rechecked",`

	return strings.Replace(provedPackage(compilerHash, compilerHash), status,
		status+`"environment":`+object+",", 1)
}

//nolint:paralleltest // oneHub sets the environment
func TestEnvironmentAbsentFromHubSaysNothing(t *testing.T) {
	served := oneHub(t)
	served.Package = provedPackage(compilerHash, compilerHash)

	lacks(t, mustRun(t, cmdInfo, libName), "Environment")

	served.Package = hubSayingEnvironment(`{"status":"passed","image":"postgres:17\u001b[2J",` +
		`"digest":"sha256:0123456789abcdef","passed":1,"failed":0}`)
	out := mustRun(t, cmdInfo, libName)
	has(t, out, "Environment: Tests passed in the package's own environment: postgres:17")
	lacks(t, out, "\x1b")

	served.Package = hubSayingEnvironment(`{"status":"unevaluated","reason":"\u001b[2Jnew"}`)

	has(t, mustRun(t, cmdInfo, libName), "Environment: Tests unevaluated. Tests are not proofs.")
}

func TestVendoredEnvFolderPassesVerify(t *testing.T) { //nolint:paralleltest // t.Chdir
	data := fetchtest.TarFiles(t, "module lib\n", "name = \"x\"\n",
		map[string]string{envfile.Path: envJSON, ".devcontainer/rtly/setup.sh": "true\n"})
	served := fetchtest.New(t, "acme", "lib", map[string][]byte{ver100: data})
	runHub(t, served)

	mustRun(t, cmdAdd, libName)
	mustRun(t, cmdVendor)

	installed := stagedNames(".rtly")
	if !slices.ContainsFunc(
		installed,
		func(name string) bool { return strings.HasSuffix(name, envfile.Path) },
	) {
		t.Fatal(installed)
	}

	mustRun(t, cmdVerify)
}
