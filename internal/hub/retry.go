package hub

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"strconv"
	"time"
)

var (
	RetryBudget           = 2 * time.Minute //nolint:gochecknoglobals // tests shorten it
	RetryBase             = 2 * time.Second //nolint:gochecknoglobals // tests shorten it
	RetryOut    io.Writer = os.Stderr       //nolint:gochecknoglobals // tests capture it
)

const (
	retryCap = 30 * time.Second
	maxShift = 6
	half     = 2
)

func Busy(status int) bool {
	return status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable
}

// Backoff waits before the next try and reports whether to try again.
func Backoff(ctx context.Context, start time.Time, attempt int, retryAfter string) bool {
	delay := RetryBase << min(attempt, maxShift)
	delay = min(delay, retryCap)
	delay = delay/half + rand.N(delay/half+1) //nolint:gosec // jitter, not security

	secs, err := strconv.Atoi(retryAfter)
	if err == nil && secs >= 0 {
		delay = time.Duration(secs) * time.Second
	}

	if time.Since(start)+delay > RetryBudget {
		return false
	}

	line := "the hub is busy: retrying in " + delay.Round(time.Millisecond).String()
	_, _ = fmt.Fprintln(RetryOut, line) //nolint:errcheck // a lost progress line is harmless

	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
