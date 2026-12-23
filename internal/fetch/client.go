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
)

var smallWait = 30 * time.Second //nolint:gochecknoglobals // tests shorten it

// runMemo is what a client learns once and keeps for the run.
type runMemo struct {
	answers  sync.Map
	moves    sync.Map
	shared   *http.Client
	rootErr  error
	roots    trust
	root     sync.Once
	warned   sync.Once
	dial     sync.Once
	uncached sync.Once
}

type Client struct {
	Progress io.Writer
	// Downloading is told the size of an archive that is not in the cache.
	Downloading func(size int64)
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
		GiveUp:      time.Time{},
		memo: runMemo{
			answers:  sync.Map{},
			moves:    sync.Map{},
			rootErr:  nil,
			roots:    trust{hubs: nil, checkers: nil, witnesses: witness.Policy{}},
			root:     sync.Once{},
			warned:   sync.Once{},
			shared:   nil,
			dial:     sync.Once{},
			uncached: sync.Once{},
		},
	}, nil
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

// leaveProject marks a run that checks against the project's saved log state and writes none of it.
type leaveProject struct{}

func (c *Client) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	if !c.Reuse || limit > maxClaims || ctx.Value(oneTry{}) != nil {
		return c.load(ctx, url, limit)
	}

	once, _ := c.memo.answers.LoadOrStore(url, sync.OnceValues(func() ([]byte, error) {
		return c.load(ctx, url, limit)
	}))

	read, ok := once.(func() ([]byte, error))
	if !ok {
		return c.load(ctx, url, limit)
	}

	return read()
}

// retryStart is now, or earlier when GiveUp leaves less than the usual budget.
func (c *Client) retryStart() time.Time {
	start := hub.Now()
	if !c.GiveUp.IsZero() && c.GiveUp.Before(start.Add(hub.RetryBudget)) {
		return c.GiveUp.Add(-hub.RetryBudget)
	}

	return start
}

func (c *Client) load(ctx context.Context, url string, limit int64) ([]byte, error) {
	start := c.retryStart()

	for attempt := 0; ; attempt++ {
		got, err := c.once(ctx, url, limit)
		if err != nil {
			return nil, err
		}

		resp, body, readErr := got.resp, got.body, got.readErr

		if resp.StatusCode == http.StatusNotModified && got.saved != nil {
			return got.saved, nil
		}

		if waited(ctx, start, attempt, resp) {
			continue
		}

		failure := statusError(resp, body, url)
		if failure != nil {
			return nil, failure
		}

		if readErr != nil {
			return nil, fmt.Errorf("%w: %w", ErrNetwork, readErr)
		}

		if int64(len(body)) > limit {
			return nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrVerify, url, limit)
		}

		c.keep(url, resp.Header.Get("ETag"), body)

		return body, nil
	}
}

func waited(ctx context.Context, start time.Time, attempt int, resp *http.Response) bool {
	return hub.Busy(resp.StatusCode) && ctx.Value(oneTry{}) == nil &&
		hub.Backoff(ctx, start, attempt, resp.Header.Get("Retry-After"))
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

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return reply{}, Fail(ErrNetwork, hub.Unreachable(url, err).Error())
	}

	var src io.Reader = resp.Body

	if c.Progress != nil && limit > maxClaims && resp.StatusCode == http.StatusOK {
		src = progress.Wrap(src, c.Progress, "Downloading", resp.ContentLength)
	}

	body, readErr := io.ReadAll(io.LimitReader(src, limit+1))

	return reply{
		resp: resp, body: body, saved: saved, readErr: errors.Join(readErr, resp.Body.Close()),
	}, nil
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

func statusError(resp *http.Response, body []byte, url string) error {
	status := resp.StatusCode

	switch {
	case hub.IsHTML(resp.Header):
		return absent{Fail(ErrNetwork, hub.NotHub(url))}
	case status >= http.StatusInternalServerError:
		return Fail(ErrNetwork, hub.ServerReply(status, body, ""))
	case status == http.StatusNotFound:
		return absent{Fail(ErrRefused, notFound(url))}
	case status == http.StatusTooManyRequests:
		return Fail(ErrNetwork, hub.BusyReply(resp.Header.Get("Retry-After"), body))
	case status != http.StatusOK:
		return Fail(ErrRefused, fmt.Sprintf("the hub answered %d for %s", status, hub.Host(url)))
	}

	return nil
}

type absent struct{ error }

func (a absent) Unwrap() error { return a.error }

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
