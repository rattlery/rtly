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

	"github.com/rattlery/rtly/internal/hub"
)

var errStatus = errors.New("unexpected status")

const (
	exitOK      = 0
	exitOutput  = 1
	exitNetwork = 4
	probeWait   = 10 * time.Second
	DefaultAPI  = "https://api.rattlery.dev"
)

func Run(ctx context.Context, out io.Writer, version, apiURL string) int {
	lines := []string{
		"rtly      " + version,
		"antt      " + antt(ctx),
		fmt.Sprintf("system    %s/%s", runtime.GOOS, runtime.GOARCH),
	}

	if CanPublish() {
		lines = append(lines, "publish   possible here")
	} else {
		lines = append(lines, "publish   not possible here (x86-64 Linux only)")
	}

	code := exitOK

	err := ping(ctx, apiURL)
	if err != nil {
		lines = append(lines, "hub       "+hub.Unreachable(apiURL, err).Error())
		code = exitNetwork
	} else {
		lines = append(lines, fmt.Sprintf("hub       %s answers", apiURL))
	}

	_, err = io.WriteString(out, strings.Join(lines, "\n")+"\n")
	if err != nil {
		return exitOutput
	}

	return code
}

func CanPublish() bool { return runtime.GOOS == "linux" && runtime.GOARCH == "amd64" }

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

func ping(ctx context.Context, apiURL string) error {
	runCtx, cancel := context.WithTimeout(ctx, probeWait)
	defer cancel()

	url := strings.TrimRight(apiURL, "/") + "/health"

	req, err := http.NewRequestWithContext(runCtx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("request: %w", err)
	}

	status := resp.StatusCode

	err = resp.Body.Close()
	if err != nil {
		return fmt.Errorf("close: %w", err)
	}

	if status != http.StatusOK {
		return fmt.Errorf("%w: answered %d", errStatus, status)
	}

	return nil
}
