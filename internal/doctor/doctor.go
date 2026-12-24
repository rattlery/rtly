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
	markFail    = "FAIL  "
	DefaultAPI  = "https://api.rattlery.dev"
)

func Run(ctx context.Context, out io.Writer, version, apiURL, filesURL string) int {
	anttMark := markOK
	if !toolFound("antt") {
		anttMark = markWarn
	}

	lines := []string{
		markOK + "rtly      " + version,
		anttMark + "antt      " + antt(ctx),
		fmt.Sprintf("%ssystem    %s/%s", markOK, runtime.GOOS, runtime.GOARCH),
	}

	lines = append(lines, publishLines()...)
	code := exitOK

	err := ping(ctx, apiURL, "/health")
	if err != nil {
		line := strings.TrimSuffix(hubLine(apiURL, err), ", then run rtly doctor")
		lines = append(lines, markFail+"hub       "+line)
		code = exitNetwork
	} else {
		lines = append(lines, fmt.Sprintf("%shub       %s answers", markOK, apiURL))
	}

	err = ping(ctx, filesURL, "/root.json")
	if err != nil {
		why := hub.Reason(err)

		if fault, ok := errors.AsType[*statusError](err); ok {
			why = fault.Error()
		}

		lines = append(lines, fmt.Sprintf(
			"%sfiles     %s does not answer (%s): rtly downloads from it, so allow it in your firewall%s",
			markFail,
			hub.Host(filesURL),
			why,
			hub.ProxyHint(filesURL),
		))
		code = exitNetwork
	} else {
		lines = append(lines, fmt.Sprintf("%sfiles     %s answers", markOK, filesURL))
	}

	_, err = io.WriteString(out, strings.Join(lines, "\n")+"\n")
	if err != nil {
		return exitOutput
	}

	return code
}

func publishLines() []string {
	var lines []string

	blocked := PublishBlocker()
	if blocked != "" {
		lines = append(lines, markWarn+"note      "+blocked)
	}

	if CanPublish() {
		text, ready := Needs()

		mark := markOK
		if !ready || blocked != "" {
			mark = markWarn
		}

		lines = append(lines, mark+"publish   "+text)
	}

	return lines
}

func toolFound(name string) bool {
	_, err := exec.LookPath(name)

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
	case !CanPublish():
		return "publishing needs x86-64 Linux: publish from CI instead (rtly init --ci writes the file)"
	case !toolFound("antt") && !toolFound("bazel"):
		return "publishing needs antt or bazel on PATH, and neither is there. " +
			"rtly publish fetches the Rattle toolchain itself. For Bazel packages install Bazelisk " +
			"(https://github.com/bazelbuild/bazelisk/releases) as bazel"
	}

	return ""
}

func antt(ctx context.Context) string {
	path, err := exec.LookPath("antt")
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
