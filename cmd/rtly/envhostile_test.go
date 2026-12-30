package main

import (
	"bytes"
	"context"
	"maps"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rattlery/core/envfile"
	"github.com/rattlery/core/envrun"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

// A signal cannot be sent to a process on every system, so this holds the list alone.
func TestTestStopsOnHangup(t *testing.T) {
	t.Parallel()

	for _, want := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		if !slices.Contains(stopSignals(), want) {
			t.Error(want)
		}
	}
}

func TestAnnounceShowsContainerSettings(t *testing.T) { //nolint:paralleltest // t.Chdir
	ctx := envProject(t)
	put(t, filepath.Join("..", filepath.FromSlash(envfile.Path)), `{"image":"postgres:17",`+
		`"containerEnv":{"BASH_ENV":"/tmp/x.sh\nsecond"},"overrideCommand":false}`)

	var argv []string

	out := rtlyIn(newEnvRig().fake(fakeTester(ctx, exitOK, "", &argv)), t, exitOK, cmdTest)
	has(t, out, `containerEnv BASH_ENV=/tmp/x.sh\nsecond`, "the image's own program starts",
		"can reach your local network and this machine's services", flagNoEnv)
}

func TestOfflineRunsNoSetup(t *testing.T) { //nolint:paralleltest // t.Chdir
	ctx := envProject(t)
	rig := newEnvRig()

	var argv []string

	out := rtlyIn(rig.fake(fakeTester(ctx, exitOK, "", &argv)), t, exitOK, cmdTest, "--offline")
	has(t, out, "--offline runs no setup")

	if rig.ran != 0 || rig.asked != 0 {
		t.Error(rig.ran, rig.asked)
	}
}

func TestOfflineRecheckRunsNoSetup(t *testing.T) {
	data := fetchtest.TarFiles(t, "module lib\n", "name = \"x\"\n",
		map[string]string{envfile.Path: envJSON, buildBazel: ""})
	served := fetchtest.New(t, "acme", "lib", map[string][]byte{ver100: data})
	t.Chdir(t.TempDir())

	got, err := served.Client().Fetch(context.Background(), ".", libName+"@"+ver100)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv(agent.OfflineEnv, "1")

	var out bytes.Buffer

	reply := map[string]any{}
	rig := newEnvRig()

	err = recheckEnvironment(
		rig.fake(context.Background()),
		replyWriter{Writer: &out, reply: reply},
		picked(reproducing("sorted"), localHash),
		&got,
	)
	has(t, out.String(), "--offline runs no setup")

	if err != nil || reply[keyEnvironment] == nil || rig.ran != 0 || rig.asked != 0 {
		t.Error(err, reply, rig.ran)
	}
}

func TestMachineFaultIsNotAFailedTest(t *testing.T) { //nolint:paralleltest // t.Chdir
	ctx := envProject(t)
	rig := newEnvRig()
	rig.result.Status, rig.result.Tests = envrun.StatusUnevaluated, nil

	for reason, words := range map[envrun.Reason]string{
		envrun.ReasonOurFault:         "The container engine failed or the image could not be pulled",
		envrun.ReasonDiskFull:         "This machine's disk is full",
		envrun.ReasonImageUnavailable: "The registry does not have the image or it is not public",
	} {
		rig.result.Reason = reason

		var argv []string

		out := rtlyIn(rig.fake(fakeTester(ctx, exitOK, "", &argv)), t, exitCannotRun, cmdTest)
		has(t, out, "Tests unevaluated. "+words, "the tests did not run")
		lacks(t, out, "tests failed")
		lacks(t, out, "server")
	}
}

func TestRecheckKeepsItsVerdictOnAMachineFault(t *testing.T) { //nolint:paralleltest // t.Chdir
	rig := newEnvRig()
	once := recheckWithEnv(t, rig)
	rig.result.Status, rig.result.Tests = envrun.StatusUnevaluated, nil
	rig.result.Reason, rig.result.Detail = envrun.ReasonOurFault, "daemon said no"

	out, reply, err := once(false)
	has(t, out, "reproduced", "daemon said no", "Tests unevaluated")

	report, ok := reply[keyEnvironment].(*envReport)
	if err != nil || !ok || report.Reason != envrun.ReasonOurFault {
		t.Fatal(err, reply, out)
	}
}

func TestRecheckReportsATestBuildThatFails(t *testing.T) { //nolint:paralleltest // t.Chdir
	rig := newEnvRig()
	rig.broken = true

	out, reply, err := recheckWithEnv(t, rig)(false)
	has(t, out, "reproduced", "The package's tests did not build", "\x1b[2K")

	report, ok := reply[keyEnvironment].(*envReport)
	if err != nil || !ok || report.Reason != envrun.ReasonNoBuild {
		t.Fatal(err, reply, out)
	}
}

func TestRecheckNoEngineIsInJSON(t *testing.T) { //nolint:paralleltest // t.Chdir
	rig := newEnvRig()
	rig.engine = nil

	_, reply, err := recheckWithEnv(t, rig)(false)

	report, ok := reply[keyEnvironment].(*envReport)
	if err != nil || !ok || report.Status != envrun.StatusUnevaluated || report.Reason != "" {
		t.Fatal(err, reply)
	}
}

func TestLongRunWarnsInJSON(t *testing.T) { //nolint:paralleltest // t.Chdir
	rig := newEnvRig()
	rig.note, rig.wait = time.Millisecond, 200*time.Millisecond

	_, reply, err := recheckWithEnv(t, rig)(false)

	said, ok := reply[warningsKey].([]string)
	if err != nil || !ok || !slices.Contains(said, limitNote) {
		t.Fatal(err, reply)
	}
}

func TestDockerThatDoesNotAnswer(t *testing.T) {
	dir := t.TempDir()
	name, body := "docker", "#!/bin/sh\necho 'permission denied on the socket' >&2\nexit 1\n"

	if runtime.GOOS == osWindows {
		name, body = "docker.bat", "@echo permission denied on the socket 1>&2\r\n@exit /b 1\r\n"
	}

	err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o700) //nolint:gosec // a fake
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", dir)

	engine, fault := findEngine(context.Background())
	if engine != nil || !strings.HasPrefix(fault, "Docker does not answer: permission denied") {
		t.Fatal(engine, fault)
	}

	var out bytes.Buffer

	files := t.TempDir()
	put(t, filepath.Join(files, filepath.FromSlash(envfile.Path)), envJSON)

	readPlan(context.Background(), &out, files, envWords{then: withoutEnv, noEngine: noEngineHere})
	has(t, out.String(), "Docker does not answer: permission denied")
	lacks(t, out.String(), "No Docker")

	name = strings.Replace(name, "docker", "podman", 1)

	err = os.WriteFile(filepath.Join(dir, name), []byte(body), 0o700) //nolint:gosec // a fake
	if err != nil {
		t.Fatal(err)
	}

	_, fault = findEngine(context.Background())
	if !strings.Contains(fault, "socket. Podman does not answer: permission denied") {
		t.Fatal(fault)
	}
}

func TestAnttPackageSaysEnvironmentsNeedBazel(t *testing.T) {
	data := fetchtest.TarFiles(t, "module lib\n", "name = \"x\"\n",
		map[string]string{envfile.Path: envJSON, "antt-project.json": "{}"})
	served := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Time: time.Time{}, Claims: recheckClaims, Data: data},
	})

	spec, err := fetch.ParseSpec(libName + "@" + ver100)
	if err != nil {
		t.Fatal(err)
	}

	t.Chdir(t.TempDir())

	var out bytes.Buffer

	reply := map[string]any{}
	rig := newEnvRig()

	err = runRecheck(rig.fake(context.Background()), replyWriter{Writer: &out, reply: reply},
		served.Client(), picked(reproducing("sorted"), localHash), spec)
	has(t, out.String(), "environments need a Bazel project")

	if reply[keyEnvironment] == nil || rig.ran != 0 {
		t.Fatal(err, reply, rig.ran)
	}
}

func TestRecheckOneUnbuiltTestIsNoBuild(t *testing.T) { //nolint:paralleltest // t.Chdir
	rig := newEnvRig()
	rig.unbuilt = true

	out, reply, err := recheckWithEnv(t, rig)(false)
	has(t, out, "reproduced", "The package's tests did not build")

	report, ok := reply[keyEnvironment].(*envReport)
	if err != nil || !ok || report.Reason != envrun.ReasonNoBuild || rig.ran != 0 {
		t.Fatal(err, reply, out)
	}
}

const leftOut = "http://proxy:3128"

func TestProxyLoginCanBeLeftOut(t *testing.T) {
	t.Parallel()

	found := map[string]string{
		envHTTPSProxy: "http://" + url.UserPassword("me", "secret").String() + "@proxy:3128",
		"ALL_PROXY":   "socks5://[::1]:1080",
		"FTP_PROXY":   "127.0.0.2",
		"HTTP_PROXY":  "LocalHost:8080",
	}

	proxy, lines := reachableProxy(found, false)
	if !maps.Equal(proxy, map[string]string{
		envHTTPSProxy: leftOut, "https_proxy": leftOut,
	}) {
		t.Error(proxy)
	}

	said := strings.Join(lines, "\n")
	has(t, said, "password are left out", "Setup does not get ALL_PROXY, FTP_PROXY, HTTP_PROXY:")
	lacks(t, said, "secret")
}

func TestRecheckDiskFullInTestBuild(t *testing.T) { //nolint:paralleltest // t.Chdir
	rig := newEnvRig()
	rig.broken, rig.said = true, diskFullText

	out, reply, err := recheckWithEnv(t, rig)(false)
	has(t, out, "reproduced", "This machine's disk is full")
	lacks(t, out, "did not build")

	report, ok := reply[keyEnvironment].(*envReport)
	if err != nil || !ok || report.Reason != envrun.ReasonDiskFull {
		t.Fatal(err, reply, out)
	}
}

func TestAnnounceEnvCannotForgeALine(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer

	separator := string(rune(0x2028))
	plan := envPlan{ //nolint:exhaustruct_v5 // announce reads the file alone
		file: envfile.File{ //nolint:exhaustruct_v5 // the same
			Image: "alpine",
			Env: map[string]string{
				"A\nrtly: forged name": "b\r\nrtly: forged value" + separator + string(
					rune(27),
				) + "[2J",
			},
		},
	}
	plan.announce(&out)

	for _, unwanted := range []string{"\nrtly:", string(rune(27)), separator} {
		lacks(t, out.String(), unwanted)
	}

	has(t, out.String(), `containerEnv A\nrtly: forged name=b\r\nrtly: forged value`)
}

func TestIgnoredHangupStaysIgnored(t *testing.T) { //nolint:paralleltest // changes the process
	signal.Ignore(syscall.SIGHUP)

	defer func() {
		heard := make(chan os.Signal, 1)
		signal.Notify(heard, syscall.SIGHUP)
		signal.Stop(heard)
	}()

	_, stop := stopContext(context.Background())
	defer stop()

	if slices.Contains(stopSignals(), os.Signal(syscall.SIGHUP)) ||
		!signal.Ignored(syscall.SIGHUP) {
		t.Error(stopSignals())
	}
}

func TestSetupGetsYourProxy(t *testing.T) {
	ctx := envProject(t)
	ownSettings(t, "")
	t.Setenv(agent.ProxyLoginEnv, "1")
	folder := t.TempDir()
	proxy := "http://" + url.UserPassword("me", "secret").String() + "@proxy:3128"
	put(t, filepath.Join(folder, "config.json"),
		`{"proxies":{"default":{"httpsProxy":"`+proxy+`"}}}`)
	t.Setenv("DOCKER_CONFIG", folder)
	t.Setenv(envNoProxy, "intranet")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:8080")

	rig := newEnvRig()

	var argv []string

	out := rtlyIn(rig.fake(fakeTester(ctx, exitOK, "", &argv)), t, exitOK, cmdTest)
	has(t, out, "Setup gets your proxy settings: ", envHTTPSProxy, envNoProxy, "They hold a login",
		"Setup does not get HTTP_PROXY")
	lacks(t, out, "secret")

	if rig.proxy["https_proxy"] != proxy ||
		rig.proxy["no_proxy"] != "intranet" ||
		rig.proxy["HTTP_PROXY"] != "" {
		t.Error(rig.proxy)
	}
}

// ownSettings gives the test a user config of its own.
func ownSettings(t *testing.T, config string) {
	t.Helper()

	folder := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", folder)
	t.Setenv("AppData", folder)
	t.Setenv("HOME", folder)
	t.Setenv(agent.ProxyLoginEnv, "")

	if config != "" {
		ownConfig(t, config)
	}
}

func TestProxyLoginIsTheUsersChoice(t *testing.T) {
	const turnedOn = "proxy_login = true\n"

	login := "http://" + url.UserPassword("me", "secret").String() + "@proxy:3128"

	for name, set := range map[string]struct {
		config, env string
		passed      bool
	}{
		"default":                  {config: "", env: "", passed: false},
		"config":                   {config: turnedOn, env: "", passed: true},
		"environment":              {config: "", env: "1", passed: true},
		"environment off":          {config: "", env: "0", passed: false},
		"environment beats config": {config: turnedOn, env: "0", passed: false},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := envProject(t)
			// A project's own files, which must not count.
			put(t, "rtly.toml", turnedOn)
			put(t, filepath.Join("rtly", "config.toml"), turnedOn)
			ownSettings(t, set.config)
			t.Setenv(agent.ProxyLoginEnv, set.env)
			t.Setenv("DOCKER_CONFIG", t.TempDir())
			t.Setenv(envHTTPSProxy, login)

			rig := newEnvRig()

			var argv []string

			out := rtlyIn(rig.fake(fakeTester(ctx, exitOK, "", &argv)), t, exitOK, cmdTest)
			lacks(t, out, "secret")

			want := leftOut
			if set.passed {
				want = login

				has(t, out, "They hold a login")
			} else {
				has(t, out, "password are left out. RTLY_PROXY_LOGIN=1", "proxy_login = true")
			}

			if rig.proxy[envHTTPSProxy] != want {
				t.Error(rig.proxy[envHTTPSProxy] == login)
			}
		})
	}
}

func TestNoConfigFolderLeavesTheProjectOut(t *testing.T) {
	t.Chdir(t.TempDir())
	put(t, filepath.Join("rtly", "config.toml"), "proxy_login = true\n")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("AppData", "")
	t.Setenv("HOME", "")
	t.Setenv(agent.ProxyLoginEnv, "")

	if proxyLogin() {
		t.Error("a file in the project turned the proxy login on")
	}
}
