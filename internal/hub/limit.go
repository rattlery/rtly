package hub

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/say"
)

// LimitBudget is how long one change waits for the hub's hourly limit where the pass can be renewed.
const LimitBudget = 65 * time.Minute

const (
	limitBeat   = 5 * time.Minute
	limitCode   = "RATE_LIMITED"
	liftsLayout = "15:04 UTC on 2 January 2006"
	// longestSecs keeps a Retry-After from overflowing a duration.
	longestSecs = 30 * 24 * 3600
)

var liftsAt = regexp.MustCompile(`lifts at (\d\d:\d\d UTC on \d{1,2} \w+ \d{4})`)

type limit struct {
	at   time.Time
	text string
}

func limitOf(resp *http.Response, data []byte) (limit, bool) {
	ans := reply(data)
	if resp.StatusCode != http.StatusTooManyRequests || ans.code != limitCode {
		return limit{at: time.Time{}, text: ""}, false
	}

	text := strings.TrimRight(ans.text, ". ")

	secs, err := strconv.Atoi(resp.Header.Get("Retry-After"))
	if err == nil && secs > 0 {
		wait := time.Duration(min(secs, longestSecs)) * time.Second

		return limit{at: Now().Add(wait), text: text}, true
	}

	found := liftsAt.FindStringSubmatch(text)
	if found == nil {
		return limit{at: time.Time{}, text: ""}, false
	}

	lifts, err := time.Parse(liftsLayout, found[1])
	if err != nil {
		return limit{at: time.Time{}, text: ""}, false
	}

	// The hub cuts the seconds off the time it names.
	lifts = lifts.Add(time.Minute)
	if soonest := Now().Add(time.Minute); lifts.Before(soonest) {
		lifts = soonest
	}

	return limit{at: lifts, text: text}, true
}

func (l limit) in() string {
	return later(strconv.Itoa(int((l.at.Sub(Now()) + time.Second - 1) / time.Second)))
}

func (l limit) clock() string {
	return l.at.Local().Format("15:04 MST") //nolint:gosmopolitan // a user reads their own clock
}

func (l limit) message() string {
	return fmt.Sprintf("%s. Try again after %s, %s.", l.text, l.clock(), l.in())
}

// sitOut waits for the limit to lift and reports false when ctx ends first.
func (l limit) sitOut(ctx context.Context) bool {
	reason, _, _ := strings.Cut(l.text, ". ")
	draw(
		say.Clean(
			fmt.Sprintf("%s. Waiting until %s, then trying again %s. "+
				"Waiting uses the job's minutes, and a rerun carries on where it stopped.\n",
				reason, l.clock(), l.in()),
		),
	)

	for left := l.at.Sub(Now()); left > 0; left = l.at.Sub(Now()) {
		if !Sleep(ctx, min(left, limitBeat)) {
			return false
		}

		if l.at.After(Now()) {
			draw(fmt.Sprintf("still waiting for the hub's limit: trying again %s\n", l.in()))
		}
	}

	return ctx.Err() == nil
}

// budget carries the end of one change's wait into the login that renews its pass.
type budget struct{}

type tries struct {
	start, until time.Time
	pass         string
	attempt      int
}

// again waits before another try of a refused call, and reports whether to make one.
func (c *Client) again(
	ctx context.Context, resp *http.Response, data []byte, next *tries,
) (bool, error) {
	renewed, err := c.waitLimit(ctx, resp, data, &next.until)
	if err != nil {
		return false, err
	}

	if renewed != "" {
		next.pass, next.start, next.attempt = renewed, Now(), -1

		return true, nil
	}

	if _, limited := limitOf(resp, data); limited {
		return false, nil
	}

	return Busy(resp.StatusCode) &&
		Backoff(ctx, next.start, next.attempt, resp.Header.Get("Retry-After")), nil
}

// waitLimit waits out a refused change and returns the new pass, or "" when it does not wait.
func (c *Client) waitLimit(
	ctx context.Context, resp *http.Response, data []byte, until *time.Time,
) (string, error) {
	lim, ok := limitOf(resp, data)
	if !ok || c.Renew == nil || c.gaveUp {
		return "", nil
	}

	if until.IsZero() {
		*until = Now().Add(LimitBudget)
	}

	if lim.at.After(*until) || Now().After(*until) {
		c.gaveUp = true

		draw(fmt.Sprintf("not waiting: rtly waits %d minutes in all for the hub's limit\n",
			int(LimitBudget/time.Minute)))

		return "", nil
	}

	if !lim.sitOut(ctx) {
		return "", &NetworkError{
			Err: context.Cause(ctx),
			Msg: "stopped while waiting for the hub's limit: the change was not made",
		}
	}

	return c.Renew(context.WithValue(ctx, budget{}, *until))
}
