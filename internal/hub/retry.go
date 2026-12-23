package hub

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/rattlery/rtly/internal/progress"
)

var (
	RetryBudget            = 2 * time.Minute   //nolint:gochecknoglobals // tests shorten it
	RetryBase              = 2 * time.Second   //nolint:gochecknoglobals // tests shorten it
	ReadPatience           = 20 * time.Second  //nolint:gochecknoglobals // tests shorten it
	RetryOut     io.Writer = os.Stderr         //nolint:gochecknoglobals // tests capture it
	Now                    = time.Now          //nolint:gochecknoglobals // tests fake the clock
	Sleep                  = sleep             //nolint:gochecknoglobals // tests skip the wait
	Terminal               = progress.Terminal //nolint:gochecknoglobals // tests fake a console
)

var waiting atomic.Bool //nolint:gochecknoglobals // one stderr for the whole run

const (
	retryCap = 30 * time.Second
	maxShift = 6
	half     = 2

	clearLine = "\r\x1b[2K"
)

func Busy(status int) bool {
	return status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable
}

// Backoff waits before the next try and reports whether to try again.
func Backoff(ctx context.Context, start time.Time, attempt int, retryAfter string) bool {
	return BackoffUntil(ctx, start, start.Add(RetryBudget), attempt, retryAfter)
}

// BackoffUntil is Backoff for a wait that has to end by until.
func BackoffUntil(
	ctx context.Context, start, until time.Time, attempt int, retryAfter string,
) bool {
	delay := RetryBase << min(attempt, maxShift)
	delay = min(delay, retryCap)
	delay = delay/half + rand.N(delay/half+1) //nolint:gosec // jitter, not security

	secs, err := strconv.Atoi(retryAfter)
	if err == nil && secs >= 0 {
		if secs > int(until.Sub(Now())/time.Second) {
			return false
		}

		delay = time.Duration(max(secs, 1)) * time.Second
	}

	if Now().Add(delay).After(until) {
		return false
	}

	return waitOut(ctx, start, attempt, delay)
}

// Waiting reports whether the line about a busy hub is on screen.
func Waiting() bool { return waiting.Load() }

func tooLong(start time.Time, secs int) bool {
	return secs > int((RetryBudget-Now().Sub(start))/time.Second)
}

// waitOut shows one line that counts up on a console, and one line in all elsewhere.
func waitOut(ctx context.Context, start time.Time, attempt int, delay time.Duration) bool {
	if !Terminal(RetryOut) {
		if attempt == 0 {
			draw("the hub is busy: retrying\n")
		}

		return Sleep(ctx, delay)
	}

	waiting.Store(true)

	defer func() {
		draw(clearLine)
		waiting.Store(false)
	}()

	for left := delay; left > 0; left -= time.Second {
		draw(
			fmt.Sprintf(
				"%sthe hub is busy: retrying, %d s so far",
				clearLine,
				Now().Sub(start)/time.Second,
			),
		)

		if !Sleep(ctx, min(left, time.Second)) {
			return false
		}
	}

	return true
}

func draw(text string) {
	_, _ = fmt.Fprint(RetryOut, text) //nolint:errcheck // a lost progress line is harmless
}

func sleep(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
