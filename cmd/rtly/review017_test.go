package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/lock"
)

const (
	quickEnough = 20 * time.Second
	shortName   = "hex"
)

// silentHub points rtly at a listener that accepts and never answers, with an empty cache.
func silentHub(t *testing.T) {
	t.Helper()

	var config net.ListenConfig

	listener, err := config.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	var (
		guard sync.Mutex
		held  []net.Conn
	)

	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}

			guard.Lock()

			held = append(held, conn)
			guard.Unlock()
		}
	}()

	t.Cleanup(func() {
		err := listener.Close()
		if err != nil {
			t.Log(err)
		}

		guard.Lock()
		defer guard.Unlock()

		for _, conn := range held {
			err = conn.Close()
			if err != nil {
				t.Log(err)
			}
		}
	})
	pointElsewhere(t, "http://"+listener.Addr().String())
}

func pointElsewhere(t *testing.T, url string) {
	t.Helper()
	t.Setenv("RTLY_HUB", url)
	t.Setenv("RTLY_FILES", url)
	t.Setenv("RTLY_CACHE", t.TempDir())
}

func forgetLog(t *testing.T) {
	t.Helper()

	for _, path := range []string{".rtly/checkpoint", ".rtly/witnessed"} {
		err := os.RemoveAll(path)
		if err != nil {
			t.Fatal(err)
		}
	}
}

func saysNotAsked(t *testing.T, args ...string) {
	t.Helper()

	start := time.Now()
	out := wantRun(t, exitOK, "the signed log was not asked", args...)

	if took := time.Since(start); took > quickEnough {
		t.Fatal(args, "took", took)
	}

	if strings.Contains(out, "rtly.lock is up to date.") {
		t.Fatal(out)
	}
}

func TestSilentNetworkDoesNotHoldTheLock(t *testing.T) { //nolint:paralleltest // t.Chdir
	offLogProject(t)
	forgetLog(t)
	silentHub(t)
	saysNotAsked(t, cmdLock, flagCheck)
}

func TestRefusedConnectionIsNotUpToDate(t *testing.T) { //nolint:paralleltest // t.Chdir
	offLogProject(t)
	forgetLog(t)
	pointElsewhere(t, "http://127.0.0.1:1")

	saysNotAsked(t, cmdLock, flagCheck)

	code, out, errText := runCLI(t, cmdFetch)
	if strings.Contains(out+errText, "was not asked") {
		t.Fatal(code, out, errText)
	}
}

func TestStoppedCheckIsNoSuccess(t *testing.T) { //nolint:paralleltest // t.Chdir
	offLogProject(t)
	forgetLog(t)
	silentHub(t)

	ctx, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()

	var out, errText strings.Builder

	code := run(ctx, []string{cmdLock, flagCheck}, strings.NewReader(""), &out, &errText)
	if code == exitOK || strings.Contains(out.String(), "up to date") {
		t.Fatal(code, out.String(), errText.String())
	}
}

func TestChecksLeaveNoFiles(t *testing.T) { //nolint:paralleltest // t.Chdir
	offLogProject(t)

	for _, args := range [][]string{
		{cmdLock, flagCheck},
		{cmdAdd, "github.com/acme/leaf2", flagDryRun},
	} {
		err := os.RemoveAll(".rtly")
		if err != nil {
			t.Fatal(err)
		}

		t.Setenv("RTLY_CACHE", t.TempDir())
		mustRun(t, args...)

		for _, path := range []string{".rtly/checkpoint", ".rtly/witnessed"} {
			_, err = os.Stat(path)
			if err == nil {
				t.Error(args, "left", path)
			}
		}
	}
}

func TestACachedLogNeedsNoNetwork(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := offLogHub(t)

	var asked atomic.Int32

	served.Server.Config.Handler = http.HandlerFunc(
		func(_ http.ResponseWriter, r *http.Request) {
			asked.Add(1)
			<-r.Context().Done()
		},
	)

	start := time.Now()
	code, out, errText := runCLI(t, cmdLock, flagCheck)

	if time.Since(start) > 2*time.Second || code != exitOK ||
		!strings.Contains(out, "rtly.lock is up to date.") {
		t.Fatal(time.Since(start), out, errText)
	}

	// Reading the cache is not working offline.
	lacks(t, out+errText, "what is known of")

	mustRun(t, cmdLock)

	if took := time.Since(start); took > quickEnough {
		t.Error("lock took", took)
	}

	if got := asked.Load(); got != 0 {
		t.Error("the hub was asked", got, "times")
	}
}

func TestWrongIndexAloneIsNotBlamedOnTheHash(t *testing.T) { //nolint:paralleltest // t.Chdir
	offLogProject(t)
	editLeaf(t, func(row *lock.Package) { row.Index = 0 })

	out := wantRun(t, exitOK, "does not match the signed log", cmdLock, flagCheck)
	if !strings.Contains(out, "version, sha256 or index") {
		t.Fatal(out)
	}
}

func TestPathsKeepTheirV(t *testing.T) {
	t.Parallel()

	for _, typed := range []string{
		"publish --dry-run widgets@v2",
		"init widgets@v2",
		"diff --claims base@v1.json head.json",
		"diff --claims v1.2.3 head.json",
		"override github.com/rattlery/json json@v2",
		"new app@v1",
	} {
		if got := strings.Join(plainVersions(strings.Fields(typed)), " "); got != typed {
			t.Errorf("%s: got %s", typed, got)
		}
	}
}

// The codes are those of 0.16.
func TestShortNamesKeepTheirExitCodes(t *testing.T) { //nolint:paralleltest // t.Chdir
	replyHub(t, `{"packages":[{"owner":"github.com/rattlery","name":"hex"}],"total":1}`)
	writeFile(t, "rtly.lock", lockedLib)

	installs := exitUnsupported
	if hostCanPublish(context.Background()) {
		installs = -1
	}

	for _, row := range []struct {
		args []string
		code int
	}{
		{[]string{cmdRemove, shortName}, exitRefused},
		{[]string{cmdWhy, shortName}, exitRefused},
		{[]string{cmdUpdate, shortName}, exitRefused},
		{[]string{cmdOutdated, shortName}, exitRefused},
		{[]string{cmdAudit, shortName}, exitRefused},
		{[]string{cmdInstall, shortName}, installs},
		{[]string{cmdRun, shortName}, installs},
		{[]string{cmdInfo, "lip"}, exitUsage},
	} {
		if row.code < 0 {
			continue
		}

		code, out, errText := runCLI(t, row.args...)
		if code != row.code || strings.Contains(out+errText, "with its full name") {
			t.Error(row.args, code, out, errText)
		}
	}
}

func TestDoctorJSONGivesTheLevelShownOnScreen(t *testing.T) {
	t.Parallel()

	for _, check := range doctorChecks([]string{"INFO  antt      not on PATH"}) {
		if check["status"] != cacheInfo {
			t.Fatal(check)
		}
	}
}
