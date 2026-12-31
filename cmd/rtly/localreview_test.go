package main

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strings"
	"testing"
	"time"
	u16 "unicode/utf16"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/pack"
)

const badSetting = "local_compiler must be true or false without quotes: write local_compiler = true"

// freshUserConfig gives the test a config folder of its own.
func freshUserConfig(t *testing.T) {
	t.Helper()

	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("AppData", dir)
}

// silent is a terminal nobody types at until the test says so.
func silent(t *testing.T) (*fresh, *io.PipeWriter) {
	t.Helper()

	got := person(t, "")
	read, write := io.Pipe()
	got.deps.stdin = read

	t.Cleanup(func() {
		err := write.Close()
		if err != nil {
			t.Error(err)
		}
	})

	return got, write
}

//nolint:paralleltest // t.Setenv
func TestCtrlCAtTheQuestionStopsAndALaterEnterIsNoYes(t *testing.T) {
	got, keys := silent(t)

	ctx, stop := context.WithCancel(got.ctx())
	time.AfterFunc(100*time.Millisecond, stop)

	err := askToDownload(ctx, got.deps, ".", "root", 1)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err, got.errs)
	}

	_, err = keys.Write([]byte("\n"))
	if err != nil {
		t.Fatal(err)
	}

	if saidYesBefore() {
		t.Fatal("a later Enter was kept as a yes")
	}
}

//nolint:paralleltest // t.Setenv
func TestAnEndedReadWaitsForTheCtrlCThatEndedIt(t *testing.T) {
	got := person(t, "")

	ctx, stop := context.WithCancel(got.ctx())
	time.AfterFunc(closedWait/4, stop)

	err := askToDownload(ctx, got.deps, ".", "root", 1)
	if !errors.Is(err, context.Canceled) || saidYesBefore() {
		t.Fatal(err)
	}
}

//nolint:paralleltest // t.Setenv
func TestASilentTerminalStopsAndKeepsNoYes(t *testing.T) {
	got, _ := silent(t)

	before := answerWait
	answerWait = 50 * time.Millisecond

	t.Cleanup(func() { answerWait = before })

	problem := publishOnce(t, got)

	if !strings.Contains(problem, refusedSaid) ||
		strings.Contains(got.out.String(), downloadLine) ||
		saidYesBefore() {
		t.Fatal(problem, got.out, got.errs)
	}
}

func TestEveryBuildServiceIsNotAsked(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"CIRCLECI", "BUILDKITE", "TF_BUILD", "JENKINS_URL"} {
		if !underCI(func(asked string) string {
			if asked == name {
				return "1"
			}

			return ""
		}) {
			t.Error(name)
		}
	}
}

//nolint:paralleltest // t.Setenv
func TestTheSettingIsReadAsToml(t *testing.T) {
	freshUserConfig(t)

	for _, item := range []struct {
		text   string
		faults int
		local  bool
		stops  bool
	}{
		{text: "local_compiler = true # mine\n", local: true, faults: 0, stops: false},
		{text: "\xef\xbb\xbflocal_compiler=true\r\n", local: true, faults: 0, stops: false},
		{text: "  local_compiler   =   true\n", local: true, faults: 0, stops: false},
		{text: "local_compiler = false\n", local: false, faults: 0, stops: false},
		{text: "# local_compiler = true\n", local: false, faults: 0, stops: false},
		{text: "local_compiler = \"true\"\n", local: false, faults: 1, stops: true},
		{text: "local_compiler = TRUE\n", local: false, faults: 1, stops: true},
		{text: "local_compiler = \"false\"\n", local: false, faults: 1, stops: false},
		{text: "notices = \"false\"\nlocal_compiler = true\n", local: true, faults: 1, stops: false},
		{text: "local_compiler = 1\nnotices = 0\n", local: false, faults: 2, stops: true},
	} {
		ownConfig(t, item.text)

		dir, err := os.UserConfigDir()
		if err != nil {
			t.Fatal(err)
		}

		got := userConfig(dir)
		if got.localCompiler != item.local || len(got.faults) != item.faults ||
			(got.badLocal != nil) != item.stops || !got.notices {
			t.Errorf("%q: %v", item.text, got)
		}
	}
}

//nolint:paralleltest // t.Setenv
func TestABadSettingWarnsAndStopsNoCommandThatDownloadsNothing(t *testing.T) {
	freshUserConfig(t)
	unset(t)

	for _, text := range []string{
		"local_compiler = \"true\"\n",
		"notices = 0\n",
		"theme = dark\n",
	} {
		ownConfig(t, text)

		for _, args := range [][]string{{cmdList}, {cmdBuild, "-h"}} {
			code, _, errText := runCLI(t, args...)
			if code != exitOK || strings.Count(errText, "Note: ") != 1 {
				t.Error(text, args, code, errText)
			}
		}
	}
}

//nolint:paralleltest // t.Setenv
func TestABadLocalCompilerStopsOnlyBeforeADownload(t *testing.T) {
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")
	freshUserConfig(t)
	unset(t)
	ownConfig(t, "local_compiler = \"true\"\n")

	_, restore, config := takeLocalCompiler([]string{cmdBuild})

	ctx := context.WithValue(got.ctx(), badLocalKey{}, config.badLocal)
	err := toolchainInstall(ctx, got.deps, nil)

	restore()

	if err == nil || !strings.Contains(err.Error(), badSetting) {
		t.Fatal(err, got.errs)
	}

	for _, text := range []string{
		"local_compiler = true\ntheme = dark\n",
		"local_compiler = TRUE\n",
		"local_compiler = yes\n",
		"local_compiler = \"true\"\nnotices = False\n",
	} {
		ownConfig(t, text)

		_, restore, config = takeLocalCompiler([]string{cmdBuild})
		err = toolchainInstall(
			context.WithValue(got.ctx(), badLocalKey{}, config.badLocal), got.deps, nil)

		restore()

		if err == nil || !strings.Contains(err.Error(), "write local_compiler = true") {
			t.Fatal(text, err, got.errs)
		}
	}

	ownConfig(t, "local_compiler = \"true\"\n")

	for _, item := range []struct{ env, flag string }{
		{env: "0", flag: ""},
		{env: "", flag: flagLocalCompiler},
	} {
		t.Setenv(agent.LocalCompilerEnv, item.env)

		_, restore, config = takeLocalCompiler([]string{cmdBuild, item.flag})

		restore()

		if config.badLocal != nil {
			t.Error(item, config.badLocal)
		}
	}
}

func TestAnEmptyVariableLeavesTheSettingOn(t *testing.T) {
	freshUserConfig(t)

	ownConfig(t, "local_compiler = true\n")
	t.Setenv(agent.LocalCompilerEnv, "")

	_, restore, config := takeLocalCompiler([]string{cmdBuild})
	on := agent.LocalCompiler()

	restore()

	if len(config.faults) != 0 || !on || agent.LocalCompiler() {
		t.Fatal(config.faults, on)
	}
}

func noInstall(t *testing.T, said ...string) {
	t.Helper()

	for _, text := range said {
		if strings.Contains(text, installToolchain) {
			t.Error(text)
		}
	}
}

//nolint:paralleltest // t.Setenv
func TestAfterNoNothingSendsAPersonToInstall(t *testing.T) {
	got := person(t, "n\n")

	published := publishOnce(t, got)
	got.deps.stdin = strings.NewReader("n\n")

	err := claimsCmd(got.ctx(), got.deps, nil)
	if err == nil {
		t.Fatal("claims went through")
	}

	noInstall(t, published, err.Error(), localFix(err), got.out.String(), got.errs.String())
}

func TestOnlyYourOwnNamesRattleHomeAndNeverInstall(t *testing.T) {
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")
	t.Setenv(agent.LocalCompilerEnv, "1")

	var report strings.Builder

	sayNoToolchain(&report)

	added := installCommand("github.com/rattlery/rattle-toolchain", "")

	for _, err := range []error{claims.ErrNoToolchain, claims.ErrNoAntt} {
		if fix := localFix(err); !strings.Contains(fix, "RATTLE_HOME") {
			t.Error(fix)
		}
	}

	if !strings.Contains(added, "RATTLE_HOME") {
		t.Error(added)
	}

	err := toolchainInstall(got.ctx(), got.deps, nil)
	if err == nil || !strings.Contains(err.Error(), "RATTLE_HOME") {
		t.Fatal(err)
	}

	said := got.out.String()

	t.Chdir(t.TempDir())
	said += mustRun(t, cmdNew, "github.com/acme/gadgets", "--no-agents")
	noInstall(t, report.String(), added, err.Error(), said, got.errs.String())
}

//nolint:paralleltest // t.Setenv
func TestNoLineTypedAfterTheWaitIsLost(t *testing.T) {
	before := answerWait
	answerWait = time.Millisecond

	t.Cleanup(func() { answerWait = before })

	for range 20 {
		got, keys := silent(t)

		err := askToDownload(got.ctx(), got.deps, ".", "root", 1)
		if !errors.Is(err, claims.ErrNoToolchain) {
			t.Fatal(err)
		}

		go func() {
			_, writeErr := keys.Write([]byte("y\n"))
			if writeErr != nil {
				t.Error(writeErr)
			}
		}()

		line, err := readLine(got.deps.stdin)
		if line != "y\n" || err != nil {
			t.Fatalf("%q %v", line, err)
		}
	}
}

func TestTheAgentsFileNamesRattleHome(t *testing.T) {
	freshUserConfig(t)
	t.Chdir(t.TempDir())
	t.Setenv(agent.LocalCompilerEnv, "1")

	for _, args := range [][]string{{"app"}, {"tool", "--bin"}, {"github.com/acme/gadgets"}} {
		mustRun(t, append([]string{cmdNew}, args...)...)

		text := readText(t, path.Base(args[0])+"/"+agentsFile)
		if !strings.Contains(text, "set RATTLE_HOME instead") {
			t.Error(args, text)
		}
	}
}

func TestDoctorAsksTheHostsTheOtherCommandsUse(t *testing.T) {
	freshUserConfig(t)
	t.Chdir(t.TempDir())

	local := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(local.Close)

	t.Setenv("RTLY_HUB", local.URL)
	t.Setenv("RTLY_FILES", "")
	t.Setenv("RTLY_MIRROR", "")

	_, out, _ := runCLI(t, "doctor")
	if !strings.Contains(out, "files     "+local.URL+" answers") {
		t.Error(out)
	}
}

//nolint:paralleltest // changes package variables
func TestALateYesNeverAnswersPublishAtATerminal(t *testing.T) {
	before := answerWait
	answerWait = time.Millisecond

	t.Cleanup(func() { answerWait = before })

	got, keys := silent(t)

	err := askToDownload(got.ctx(), got.deps, ".", "root", 1)
	if !errors.Is(err, claims.ErrNoToolchain) {
		t.Fatal(err)
	}

	_, err = keys.Write([]byte("yes\n"))
	if err != nil {
		t.Fatal(err)
	}

	for left := unreadLine.Load(); len(left.got) == 0; {
		time.Sleep(time.Millisecond)
	}

	go func() {
		_, writeErr := keys.Write([]byte("n\n"))
		if writeErr != nil {
			t.Error(writeErr)
		}
	}()

	err = confirm(got.deps.stdin, io.Discard, new(pack.Result), "")
	if !errors.Is(err, errAborted) {
		t.Error(err)
	}
}

//nolint:paralleltest // changes package variables
func TestAfterAWaitRanOutOnlyTheWholeWordPublishes(t *testing.T) {
	before := answerWait
	answerWait = time.Millisecond

	t.Cleanup(func() { answerWait = before })

	for _, item := range []struct {
		typed     string
		publishes bool
	}{
		{typed: "y\n\n", publishes: false},
		{typed: "yyes\nyes\n", publishes: true},
		{typed: "y\nY\n", publishes: false},
		{typed: "n\n", publishes: false},
		{typed: "yes\n", publishes: true},
	} {
		got, keys := silent(t)

		err := askToDownload(got.ctx(), got.deps, ".", "root", 1)
		if !errors.Is(err, claims.ErrNoToolchain) {
			t.Fatal(err)
		}

		downloadTerminal = func(any) bool { return false }

		go func() {
			_, writeErr := keys.Write([]byte(item.typed))
			if writeErr != nil {
				t.Error(writeErr)
			}
		}()

		var out strings.Builder

		err = confirm(got.deps.stdin, &out, new(pack.Result), "")

		asked := strings.Contains(out.String(), "Type yes to publish")
		if (err == nil) != item.publishes || !asked {
			t.Errorf("%q: %v %s", item.typed, err, out.String())
		}
	}
}

//nolint:paralleltest // t.Setenv
func TestAUTF16SettingIsRead(t *testing.T) {
	freshUserConfig(t)

	for _, item := range []struct {
		text         string
		local, stops bool
	}{
		{text: "local_compiler = true\r\n", local: true, stops: false},
		{text: "local_compiler = TRUE\r\n", local: false, stops: true},
	} {
		little, big := []byte{0xff, 0xfe}, []byte{0xfe, 0xff}
		for _, unit := range u16.Encode([]rune(item.text)) {
			little = binary.LittleEndian.AppendUint16(little, unit)
			big = binary.BigEndian.AppendUint16(big, unit)
		}

		for _, data := range [][]byte{little, big} {
			ownConfig(t, string(data))

			dir, err := os.UserConfigDir()
			if err != nil {
				t.Fatal(err)
			}

			got := userConfig(dir)
			if got.localCompiler != item.local || (got.badLocal != nil) != item.stops {
				t.Errorf("%q: %v", data, got)
			}
		}
	}
}
