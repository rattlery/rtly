// Package fetch resolves, downloads, verifies and unpacks packages from the hub.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/witness"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/hubkeys"
	"github.com/rattlery/rtly/internal/progress"
	"github.com/rattlery/rtly/internal/root"
	"github.com/rattlery/rtly/internal/say"
)

const (
	DefaultFilesURL = "https://files.rattlery.com"
	MaxArchive      = 544 << 20
	maxSmall        = 1 << 20
	maxClaims       = 16 << 20
	archiveWait     = 30 * time.Minute
	// lookupBudget is the longest one read waits for a busy hub.
	lookupBudget = 20 * time.Second
)

var (
	smallWait = 30 * time.Second //nolint:gochecknoglobals // tests shorten it
	hubWait   = 5 * time.Second  //nolint:gochecknoglobals // tests shorten it
)

// runMemo is what a client learns once and keeps for the run.
type runMemo struct {
	answers  sync.Map
	moves    sync.Map
	shared   *http.Client
	down     atomic.Pointer[error]
	broken   atomic.Pointer[error]
	rootErr  error
	roots    trust
	root     sync.Once
	warned   sync.Once
	dial     sync.Once
	uncached sync.Once
	unseen   sync.Once
	files    sync.Once
	busy     atomic.Bool
}

type Client struct {
	Progress io.Writer
	// Downloading is told the size of an archive that is not in the cache.
	Downloading func(size int64)
	// Have, when set, spares the download of an archive whose content is already installed.
	Have func(sum string) bool
	// ShownLevel, when set, turns the logged level of a version into the one info shows.
	ShownLevel func(ctx context.Context, name, version, logged string) string
	// GiveUp, when set, ends the waiting for a busy hub.
	GiveUp    time.Time
	Notes     io.Writer
	Warnings  io.Writer
	Keys      hubkeys.Keys
	HTTP      *http.Client
	HubURL    string
	FilesURL  string
	CacheDir  string
	VendorDir string
	StateDir  string
	RootKeys  []hybrid.PublicKey
	RootFloor []byte
	Asked     map[string]string
	memo      runMemo
	Offline   bool
	Reuse     bool
	// AnyTier is for the toolchain: min_tier covers dependencies.
	AnyTier bool
}

// FilesURL is the static host rtly downloads from.
func FilesURL() string {
	files := os.Getenv("RTLY_FILES")
	if files == "" {
		return DefaultFilesURL
	}

	return files
}

func New(hubURL string) (*Client, error) {
	keys, err := hubkeys.Load()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrVerify, err)
	}

	var (
		rootKeys []hybrid.PublicKey
		stateDir string
		floor    []byte
	)

	// A build with its own hub keys answers to its own hub, which the public root file does not name.
	if hubkeys.HybridKeyText == "" && hubkeys.NoteKeyText == "" {
		key, keyErr := root.Builtin()
		if keyErr != nil {
			return nil, fmt.Errorf("%w: %w", ErrVerify, keyErr)
		}

		rootKeys = []hybrid.PublicKey{key}
		floor = root.Live()

		config, dirErr := os.UserConfigDir()
		if dirErr == nil {
			stateDir = filepath.Join(config, "rtly")
		}
	}

	return &Client{
		RootKeys:  rootKeys,
		RootFloor: floor,
		Asked:     nil,
		Warnings:  os.Stderr,
		StateDir:  stateDir,
		HTTP:      nil,
		HubURL:    hubURL,
		FilesURL:  FilesURL(),
		Keys:      keys,
		CacheDir:  DefaultCacheDir(),
		VendorDir: VendorPath,
		Offline:   false,
		Reuse:     false,
		AnyTier:   false,
		Progress:  nil,
		Notes:     nil,

		Downloading: nil,
		Have:        nil,
		ShownLevel:  nil,
		GiveUp:      time.Time{},
		memo:        newMemo(),
	}, nil
}

func newMemo() runMemo {
	return runMemo{
		answers:  sync.Map{},
		moves:    sync.Map{},
		rootErr:  nil,
		roots:    trust{hubs: nil, checkers: nil, witnesses: witness.Policy{}},
		root:     sync.Once{},
		warned:   sync.Once{},
		shared:   nil,
		dial:     sync.Once{},
		uncached: sync.Once{},
		down:     atomic.Pointer[error]{},
		broken:   atomic.Pointer[error]{},
		unseen:   sync.Once{},
		busy:     atomic.Bool{},
		files:    sync.Once{},
	}
}

func (c *Client) warnf(format string, args ...any) {
	if c.Warnings != nil {
		say.Printf(say.Safe(c.Warnings), "rtly: "+format+"\n", args...)
	}
}

// notef tells the user with the command's own output, or else as a warning.
func (c *Client) notef(format string, args ...any) {
	if c.Notes != nil {
		say.Printf(c.Notes, format+"\n", args...)

		return
	}

	c.warnf(format, args...)
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}

	c.memo.dial.Do(func() {
		c.memo.shared = agent.Client(hub.Transport())
	})

	return c.memo.shared
}

type oneTry struct{}

type waitsSince struct{}

func waitStart(ctx context.Context) time.Time {
	start, shared := ctx.Value(waitsSince{}).(time.Time)
	if !shared {
		return hub.Now()
	}

	return start
}

// onceAfterTheCopy asks a single time once the static copy has had to stand in for the hub.
func (c *Client) onceAfterTheCopy(ctx context.Context) context.Context {
	if c.memo.broken.Load() == nil {
		return ctx
	}

	return context.WithValue(ctx, oneTry{}, true)
}

type answered struct {
	read   func() ([]byte, error)
	copied bool
}

type hasCopy struct{}

type extra struct{}

// Extra marks a read the command does without once the hub has failed a read that had a copy.
func Extra(ctx context.Context) context.Context { return context.WithValue(ctx, extra{}, true) }

func (c *Client) getHub(ctx context.Context, path string, limit int64) ([]byte, error) {
	return c.get(context.WithValue(ctx, hasCopy{}, true), c.hub(path), limit)
}

// page marks a read of what only the hub states, which the copy of the same path leaves out.
type page struct{}

// getPage asks the hub alone, and waits for a busy one.
func (c *Client) getPage(ctx context.Context, path string) ([]byte, error) {
	return c.get(context.WithValue(ctx, page{}, true), c.hub(path), maxSmall)
}

// leaveProject marks a run that checks against the project's saved log state and writes none of it.
type leaveProject struct{}

func (c *Client) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	if !c.Reuse || limit > maxClaims || ctx.Value(oneTry{}) != nil {
		return c.load(ctx, url, limit)
	}

	copied := ctx.Value(hasCopy{}) != nil

	once, _ := c.memo.answers.LoadOrStore(url, &answered{copied: copied, read: sync.OnceValues(
		func() ([]byte, error) { return c.load(ctx, url, limit) },
	)})

	first, ok := once.(*answered)
	if !ok {
		return c.load(ctx, url, limit)
	}

	body, err := first.read()

	// A failure with a copy to turn to says nothing about a read without one, and the reverse.
	if err != nil && first.copied != copied {
		return c.load(ctx, url, limit)
	}

	if int64(len(body)) > limit {
		return nil, tooLarge(url, limit)
	}

	return body, err
}

func tooLarge(url string, limit int64) error {
	return fmt.Errorf("%w: %s is larger than %d bytes", ErrVerify, url, limit)
}

// retryEnd is when to stop waiting for a busy hub, at the latest.
func (c *Client) retryEnd(start time.Time, url string) time.Time {
	budget := hub.RetryBudget
	if c.GiveUp.IsZero() && c.fromHub(url) {
		budget = min(budget, lookupBudget)
	}

	end := start.Add(budget)
	if !c.GiveUp.IsZero() && c.GiveUp.Before(end) {
		end = c.GiveUp
	}

	return end
}

// load asks a hub that did not answer only once in a run.
func (c *Client) load(ctx context.Context, url string, limit int64) ([]byte, error) {
	if !c.fromHub(url) {
		return c.ask(ctx, url, limit)
	}

	if down := c.memo.down.Load(); down != nil {
		return nil, *down
	}

	copied := ctx.Value(hasCopy{}) != nil
	if broken := c.memo.broken.Load(); broken != nil && (copied || ctx.Value(extra{}) != nil) {
		return nil, *broken
	}

	body, err := c.ask(ctx, url, limit)
	c.remember(ctx, copied, err)

	return body, err
}

func (c *Client) remember(ctx context.Context, copied bool, err error) {
	// A wait the caller cut short says nothing about the hub.
	if ctx.Err() != nil {
		return
	}

	switch {
	case copied && errors.As(err, new(failed)):
		c.memo.broken.Store(&err)
	case errors.As(err, new(silent)) && ctx.Value(oneTry{}) == nil:
		c.memo.down.Store(&err)
	default:
	}
}

func (c *Client) ask(ctx context.Context, url string, limit int64) ([]byte, error) {
	start := waitStart(ctx)

	for attempt := 0; ; attempt++ {
		got, err := c.once(ctx, url, limit)
		if err != nil {
			return nil, err
		}

		resp, body, readErr := got.resp, got.body, got.readErr

		if resp.StatusCode == http.StatusNotModified && got.saved != nil {
			return got.saved, nil
		}

		if c.waited(ctx, start, attempt, resp, url) {
			continue
		}

		failure := c.statusError(resp, body, url)
		if failure != nil {
			return nil, failure
		}

		if readErr != nil {
			return nil, c.unreachable(url, readErr)
		}

		if int64(len(body)) > limit {
			return nil, tooLarge(url, limit)
		}

		// Archives are already kept under their hash.
		if limit <= maxClaims {
			c.keep(url, resp.Header.Get("ETag"), body)
		}

		return body, nil
	}
}

func (c *Client) waited(
	ctx context.Context, start time.Time, attempt int, resp *http.Response, url string,
) bool {
	after := resp.Header.Get("Retry-After")
	if resp.StatusCode == http.StatusServiceUnavailable && ctx.Value(hasCopy{}) != nil {
		return false
	}

	// One lookup that waited in vain is enough for a run: the rest ask once.
	if !hub.Busy(resp.StatusCode) || ctx.Value(oneTry{}) != nil ||
		(c.fromHub(url) && c.memo.busy.Load()) {
		return false
	}

	again := hub.BackoffUntil(ctx, start, c.retryEnd(start, url), attempt, after)
	if !again && c.fromHub(url) && ctx.Err() == nil {
		c.memo.busy.Store(true)
	}

	return again
}

func (c *Client) once(
	ctx context.Context, url string, limit int64,
) (reply, error) {
	ctx, cancel := context.WithTimeout(ctx, waitFor(limit))
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return reply{}, fmt.Errorf("%w: %w", ErrUsage, err)
	}

	etag, saved := c.kept(url)
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}

	resp, err := c.send(req)
	if err != nil {
		return reply{}, failed{silent{c.unreachable(url, err)}}
	}

	var src io.Reader = resp.Body

	if c.Progress != nil && limit > maxClaims && resp.StatusCode == http.StatusOK &&
		ctx.Value(unseenDownload{}) == nil {
		src = progress.Wrap(src, c.Progress, "Downloading", resp.ContentLength)
	}

	body, readErr := readBody(ctx, src, limit)

	return reply{
		resp: resp, body: body, saved: saved, readErr: errors.Join(readErr, resp.Body.Close()),
	}, nil
}

// onFiles tells that url is on the file server and that this is not the hub's host.
func (c *Client) onFiles(url string) bool {
	files := hub.Host(c.FilesURL)

	return hub.Host(url) == files && files != hub.Host(c.HubURL)
}

func (c *Client) serverReply(url string, status int, body []byte) string {
	if c.onFiles(url) {
		return fmt.Sprintf("%s had a problem (%d): try again later", hub.Host(url), status)
	}

	return hub.ServerReply(status, body, "")
}

func (c *Client) unreachable(url string, err error) error {
	if c.onFiles(url) {
		return Fail(ErrNetwork, hub.UnreachableFiles(url, err).Error())
	}

	return Fail(ErrNetwork, hub.Unreachable(url, err).Error())
}

func (c *Client) fromHub(url string) bool {
	return strings.HasPrefix(url, c.hub("/")) && !strings.HasPrefix(url, c.staticURL("/"))
}

// sayFiles names the file server once, since RTLY_HUB does not move it.
func (c *Client) sayFiles(url string) {
	if c.FilesURL != DefaultFilesURL || strings.TrimRight(c.HubURL, "/") == hub.DefaultURL ||
		!strings.HasPrefix(url, c.staticURL("/")) {
		return
	}

	c.memo.files.Do(func() {
		c.warnf(
			"RTLY_HUB does not move the files: these come from %s (RTLY_FILES sets another)",
			c.FilesURL,
		)
	})
}

// send gives a hub a few seconds to start answering a read that has a copy, or a page.
func (c *Client) send(req *http.Request) (*http.Response, error) {
	c.sayFiles(req.URL.String())

	short := req.Context().Value(hasCopy{}) != nil || req.Context().Value(page{}) != nil
	if !short || !c.fromHub(req.URL.String()) {
		return c.httpClient().Do(req) //nolint:wrapcheck // worded by the caller
	}

	ctx, cancel := context.WithCancelCause(req.Context())
	timer := time.AfterFunc(hubWait, func() { cancel(context.DeadlineExceeded) })

	defer timer.Stop()

	return c.httpClient().Do(req.WithContext(ctx)) //nolint:wrapcheck // worded by the caller
}

type reply struct {
	resp    *http.Response
	readErr error
	body    []byte
	saved   []byte
}

func waitFor(limit int64) time.Duration {
	if limit > maxClaims {
		return archiveWait
	}

	return smallWait
}

func (c *Client) statusError(resp *http.Response, body []byte, url string) error {
	status := resp.StatusCode

	switch {
	case status == http.StatusServiceUnavailable:
		message := hub.ComeBack(c.serverReply(url, status, body), resp.Header.Get("Retry-After"))

		return failed{silent{Fail(ErrNetwork, message)}}
	case status >= http.StatusBadGateway:
		return silent{Fail(ErrNetwork, c.serverReply(url, status, body))}
	case status >= http.StatusInternalServerError:
		return failed{Fail(ErrNetwork, c.serverReply(url, status, body))}
	case hub.IsHTML(resp.Header):
		return absent{Fail(ErrNetwork, hub.NotHub(url))}
	case status == http.StatusNotFound:
		return absent{Fail(ErrRefused, notFound(url))}
	case status == http.StatusTooManyRequests:
		return Fail(ErrNetwork, hub.BusyReply(resp.Header.Get("Retry-After"), body))
	case status != http.StatusOK:
		return Fail(ErrRefused, fmt.Sprintf("the hub answered %d for %s", status, hub.Host(url)))
	}

	return nil
}

// silent marks a failure that means the hub is not there for the rest of the run.
type silent struct{ error }

func (s silent) Unwrap() error { return s.error }

// failed marks a hub error that sends the reads with a copy there for the rest of the run.
type failed struct{ error }

func (f failed) Unwrap() error { return f.error }

type absent struct{ error }

func (a absent) Unwrap() error { return a.error }

func (c *Client) notLookedUp(err error) {
	if errors.Is(err, ErrNetwork) {
		c.memo.unseen.Do(func() {
			if c.Warnings != nil {
				say.Printf(
					say.Safe(c.Warnings),
					"Warning: contracts and re-checks could not be looked up: %v\n", err,
				)
			}
		})
	}
}

func (c *Client) hub(path string) string { return strings.TrimRight(c.HubURL, "/") + path }

func (c *Client) archiveURL(hexSum string) string {
	return strings.TrimRight(c.FilesURL, "/") + "/a/" + hexSum
}

func notFound(url string) string {
	_, rest, found := strings.Cut(url, "/index/")
	if found {
		return hub.NotFound(rest)
	}

	return url + " was not found on the hub (404)"
}
