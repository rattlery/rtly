// Package doctor reports whether this machine can use Rattlery.
package doctor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/toolchain"
)

type statusError struct{ status int }

func (e *statusError) Error() string { return fmt.Sprintf("unexpected status %d", e.status) }

const (
	exitOK      = 0
	exitOutput  = 1
	exitNetwork = 4
	probeWait   = 10 * time.Second
	markOK      = "OK    "
	markWarn    = "WARN  "
	markInfo    = "INFO  "
	markFail    = "FAIL  "
	DefaultAPI  = "https://api.rattlery.dev"
)

// Hosts is where rtly reads from. Mirror is empty when there is none.
type Hosts struct{ Hub, Files, Mirror string }

func Run(ctx context.Context, out io.Writer, version string, hosts Hosts) int {
	anttMark := markOK
	if !anttFound() {
		anttMark = markInfo
	}

	lines := []string{
		markOK + "rtly      " + version,
		anttMark + "antt      " + antt(ctx),
		systemLine(),
	}

	if note := claims.OtherAntt(); note != "" {
		lines = append(lines, markInfo+"note      "+note)
	}

	lines = append(lines, publishLines()...)
	code := exitOK

	err := ping(ctx, hosts.Hub, "/health")
	if err != nil {
		line := strings.TrimSuffix(hubLine(hosts.Hub, err), ", then run rtly doctor")
		lines = append(lines, markFail+"hub       "+line)
		code = exitNetwork
	} else {
		lines = append(lines, fmt.Sprintf("%shub       %s answers", markOK, hosts.Hub))
	}

	files := filesReport(ctx, hosts)
	lines = append(lines, files.lines...)
	code = max(code, files.code)

	_, err = io.WriteString(out, strings.Join(lines, "\n")+"\n")
	if err != nil {
		return exitOutput
	}

	return code
}

type report struct {
	lines []string
	code  int
}

func systemLine() string {
	mark, needs := markOK, ""
	if !CanPublish() {
		mark, needs = markInfo, ": build, run and publish need x86-64 Linux"
	}

	return fmt.Sprintf("%ssystem    %s/%s%s", mark, runtime.GOOS, runtime.GOARCH, needs)
}

// filesReport fails only when neither host with the files answers.
func filesReport(ctx context.Context, hosts Hosts) report {
	filesWhy := unanswered(ctx, hosts.Files)
	line := fmt.Sprintf("%sfiles     %s answers", markOK, hosts.Files)

	if hosts.Mirror == "" {
		if filesWhy == "" {
			return report{[]string{line}, exitOK}
		}

		return report{[]string{fmt.Sprintf(
			"%sfiles     %s: rtly downloads from it, so allow it in your firewall%s",
			markFail, filesWhy, hub.ProxyHint(hosts.Files),
		)}, exitNetwork}
	}

	mirrorWhy := unanswered(ctx, hosts.Mirror)
	mirror := fmt.Sprintf("%smirror    %s answers", markOK, hub.Host(hosts.Mirror))

	mark, code := markWarn, exitOK
	if filesWhy != "" && mirrorWhy != "" {
		mark, code = markFail, exitNetwork
	}

	if filesWhy != "" {
		line = fmt.Sprintf("%sfiles     %s: allow it in your firewall%s",
			mark, filesWhy, hub.ProxyHint(hosts.Files))
	}

	if mirrorWhy != "" {
		mirror = fmt.Sprintf("%smirror    %s: rtly downloads from it when %s is down",
			mark, mirrorWhy, hub.Host(hosts.Files))
	}

	return report{[]string{line, mirror}, code}
}

func unanswered(ctx context.Context, base string) string {
	err := ping(ctx, base, "/root.json")
	if err == nil {
		return ""
	}

	why := hub.Reason(err)

	if fault, ok := errors.AsType[*statusError](err); ok {
		if fault.status == http.StatusForbidden {
			return hub.Host(base) + " refuses the request (403)"
		}

		why = fault.Error()
	}

	return fmt.Sprintf("%s does not answer (%s)", hub.Host(base), why)
}

func publishLines() []string {
	var lines []string

	blocked := PublishBlocker()
	if blocked != "" {
		lines = append(lines, markInfo+"note      "+blocked)
	}

	if CanPublish() {
		text, ready := Needs()

		mark := markOK
		if !ready || blocked != "" {
			mark = markInfo
		}

		lines = append(lines, mark+"publish   "+text)
	}

	return lines
}

func toolFound(name string) bool {
	_, err := exec.LookPath(name)

	return err == nil
}

func anttFound() bool {
	_, err := claims.Antt()

	return err == nil
}

func CanPublish() bool { return runtime.GOOS == "linux" && runtime.GOARCH == "amd64" }

// Needs is what publishing the current folder takes, and whether all of it is here.
func Needs() (string, bool) {
	cpu := toolchain.CheckPlatform(runtime.GOOS, runtime.GOARCH, "/proc/cpuinfo")

	return claims.PublishNeeds(".", exec.LookPath, cpu)
}

func PublishBlocker() string {
	switch {
	case !CanPublish() && initman.CITag(".") != "":
		return "publishing needs x86-64 Linux, and CI publishes this"
	case !CanPublish():
		return "publishing needs x86-64 Linux: publish from CI instead (rtly init --ci writes the file)"
	case !anttFound() && !toolFound("bazel") && claims.NeedsBazel("."):
		return "publishing needs bazel on PATH for a Bazel package, and it is not there. " +
			"Install Bazelisk (https://github.com/bazelbuild/bazelisk/releases) as bazel"
	}

	return ""
}

func antt(ctx context.Context) string {
	path, err := claims.Antt()
	if err != nil {
		return "not on PATH (only publishing needs it)"
	}

	runCtx, cancel := context.WithTimeout(ctx, probeWait)
	defer cancel()

	//nolint:gosec // the path comes from the PATH lookup of the tool being reported
	ver, err := exec.CommandContext(runCtx, path, "--version").Output()
	text := "version unknown"

	if err == nil {
		text = strings.TrimSpace(string(ver))
	}

	return fmt.Sprintf("%s (%s, %s)", text, path, fileHash(path))
}

func fileHash(path string) string {
	data, err := os.ReadFile(path) //nolint:gosec // the path comes from the PATH lookup
	if err != nil {
		return "hash unknown"
	}

	sum := sha256.Sum256(data)

	return "sha256:" + hex.EncodeToString(sum[:])
}

func ping(ctx context.Context, base, path string) error {
	runCtx, cancel := context.WithTimeout(ctx, probeWait)
	defer cancel()

	url := strings.TrimRight(base, "/") + path

	req, err := http.NewRequestWithContext(runCtx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}

	resp, err := agent.Client(nil).Do(req)
	if err != nil {
		return fmt.Errorf("request: %w", err)
	}

	status := resp.StatusCode

	err = resp.Body.Close()
	if err != nil {
		return fmt.Errorf("close: %w", err)
	}

	if status != http.StatusOK || hub.IsHTML(resp.Header) {
		return &statusError{status: status}
	}

	return nil
}

func hubLine(apiURL string, err error) string {
	var fault *statusError
	if !errors.As(err, &fault) {
		return hub.Unreachable(apiURL, err).Error()
	}

	if fault.status == http.StatusTooManyRequests {
		return hub.BusyMessage("")
	}

	if fault.status >= http.StatusInternalServerError {
		return hub.ServerProblem(fault.status)
	}

	return hub.NotHub(apiURL) + ": check RTLY_HUB"
}
