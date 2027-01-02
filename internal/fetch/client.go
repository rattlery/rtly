// Package fetch resolves, downloads, verifies and unpacks packages from the hub.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	weburl "net/url"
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
	localWait       = 2 * time.Second
	maxRedirects    = 10
)

var (
	smallWait = 30 * time.Second //nolint:gochecknoglobals // tests shorten it
	hubWait   = 5 * time.Second  //nolint:gochecknoglobals // tests shorten it
)

// runMemo is what a client learns once and keeps for the run.
type runMemo struct {
	answers sync.Map
	moves   sync.Map
	leftOut sync.Map
	noted   sync.Map
	// lists and owners hold the key list and the key rules of each owner.
	lists  sync.Map
	owners sync.Map
	shared *http.Client
	down   atomic.Pointer[error]
	broken atomic.Pointer[error]
	// keysHub and keysDown are why the hub, and then every host, is not asked for key lists again.
	keysHub  atomic.Pointer[error]
	keysDown atomic.Pointer[error]
	// held waits until a host has answered, which sets heard.
	held     atomic.Pointer[string]
	rootErr  error
	roots    trust
	root     sync.Once
	warned   sync.Once
	dial     sync.Once
	uncached sync.Once
	unseen   sync.Once
	files    sync.Once
	// unasked and slow keep their line to one in a run.
	unasked sync.Once
	slow    sync.Once
	// keysGate is held until one host has answered for a key list, which sets keysAnswered.
	keysGate     sync.Mutex
	keysAnswered atomic.Bool
	missed       atomic.Int64
	// filesAway and mirrorAway are set once that host has not served.
	filesAway  atomic.Bool
	mirrorAway atomic.Bool
	heard      atomic.Bool
	// mirrorSaid is set once the run has told of the mirror.
	mirrorSaid atomic.Bool
	// mirrorUsed is set once the mirror has served, so that a failed check asks the files host.
	mirrorUsed atomic.Bool
	// oneHost is set for a hub that serves its own files.
	oneHost bool
}

type Client struct {
	Progress io.Writer
	// Downloading is told the size of an archive that is not in the cache, and its error stops it.
	Downloading func(size int64) error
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
	MirrorURL string
	CacheDir  string
	VendorDir string
	StateDir  string
	RootKeys  []hybrid.PublicKey
	RootFloor []byte
	Asked     map[string]string
	// BeforeLock, when set, runs right before AddTree writes rtly.lock. all[0] is the root.
	BeforeLock func(all []Result) error
	memo       runMemo
	Offline    bool
	Reuse      bool
	// AnyTier is for the toolchain: min_tier covers dependencies.
	AnyTier bool
	SumsUp  bool
}

// FilesURL is the static host rtly downloads from.
func FilesURL() string {
	files := os.Getenv("RTLY_FILES")
	if files == "" {
		return DefaultFilesURL
	}

	return files
}

// Hosts is where the files of a hub are read from. Mirror is empty when there is none.
type Hosts struct{ Files, Mirror string }

// HostsFor takes a hub on this machine for its own file host only when it serves the files.
func HostsFor(hubURL string) Hosts {
	if os.Getenv("RTLY_FILES") != "" || !onThisMachine(hubURL) || agent.Offline() ||
		!servesFiles(hubURL) {
		return Hosts{Files: FilesURL(), Mirror: MirrorURL(".")}
	}

	mirror := MirrorURL(".")
	if mirror == DefaultMirrorURL && os.Getenv(mirrorEnv) == "" {
		mirror = ""
	}

	return Hosts{Files: hubURL, Mirror: mirror}
}

// servesFiles asks for the root file, which every file host has and a proxy of the API lacks.
//
//nolint:contextcheck,nolintlint // New takes no context, and the probe has its own limit
func servesFiles(hubURL string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), localWait)
	defer cancel()

	address := strings.TrimRight(hubURL, "/") + "/" + rootName

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, http.NoBody)
	if err != nil {
		return false
	}

	client := agent.Client(hub.Transport())
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	resp, err := client.Do(req)
	if err != nil {
		return false
	}

	return resp.Body.Close() == nil && resp.StatusCode == http.StatusOK && !hub.IsHTML(resp.Header)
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

	hosts := HostsFor(hubURL)

	client := &Client{
		RootKeys:  rootKeys,
		RootFloor: floor,
		Asked:     nil,
		Warnings:  os.Stderr,
		StateDir:  stateDir,
		HTTP:      nil,
		HubURL:    hubURL,
		FilesURL:  hosts.Files,
		MirrorURL: hosts.Mirror,
		Keys:      keys,
		CacheDir:  DefaultCacheDir(),
		VendorDir: VendorPath,
		Offline:   agent.Offline(),
		Reuse:     false,
		AnyTier:   false,
		SumsUp:    false,
		Progress:  nil,
		Notes:     nil,

		Downloading: nil,
		Have:        nil,
		ShownLevel:  nil,
		BeforeLock:  nil,
		GiveUp:      time.Time{},
		memo:        newMemo(),
	}
	client.memo.oneHost = hosts.Files == hubURL

	return client, nil
}

func newMemo() runMemo {
	return runMemo{
		answers:  sync.Map{},
		moves:    sync.Map{},
		oneHost:  false,
		rootErr:  nil,
		roots:    trust{hubs: nil, checkers: nil, witnesses: witness.Policy{}, listed: nil},
		root:     sync.Once{},
		warned:   sync.Once{},
		shared:   nil,
		dial:     sync.Once{},
		uncached: sync.Once{},
		down:     atomic.Pointer[error]{},
		broken:   atomic.Pointer[error]{},
		unseen:   sync.Once{},
		files:    sync.Once{},
		unasked:  sync.Once{},
		slow:     sync.Once{},
		keysGate: sync.Mutex{},
		keysHub:  atomic.Pointer[error]{},
		keysDown: atomic.Pointer[error]{},

		keysAnswered: atomic.Bool{},
		noted:        sync.Map{},
		lists:        sync.Map{},
		owners:       sync.Map{},
		leftOut:      sync.Map{},
		missed:       atomic.Int64{},

		filesAway:  atomic.Bool{},
		mirrorAway: atomic.Bool{},
		heard:      atomic.Bool{},
		held:       atomic.Pointer[string]{},
		mirrorSaid: atomic.Bool{},
		mirrorUsed: atomic.Bool{},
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

// noWait marks a read that takes a busy or a quiet host's first answer.
type noWait struct{}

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
	cut    bool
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

	mine := &answered{copied: copied, cut: false, read: nil}
	mine.read = sync.OnceValues(func() ([]byte, error) {
		body, err := c.load(ctx, url, limit)
		mine.cut = ctx.Err() != nil

		return body, err
	})

	once, _ := c.memo.answers.LoadOrStore(url, mine)

	first, ok := once.(*answered)
	if !ok {
		return c.load(ctx, url, limit)
	}

	body, err := first.read()

	// A failure with a copy to turn to says nothing about a read without one, and the reverse.
	if err != nil && (first.copied != copied || first.cut && ctx.Err() == nil) {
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
func (c *Client) retryEnd(start time.Time) time.Time {
	end := start.Add(hub.RetryBudget)
	if !c.GiveUp.IsZero() && c.GiveUp.Before(end) {
		end = c.GiveUp
	}

	return end
}

// load asks a hub that did not answer only once in a run.
func (c *Client) load(ctx context.Context, url string, limit int64) ([]byte, error) {
	if c.Offline {
		return c.saved(url, limit)
	}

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

		if c.waited(ctx, start, attempt, resp) {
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

		c.keepTagged(url, limit, resp.Header.Get("ETag"), body)

		return body, nil
	}
}

// Archives are already kept under their hash.
func (c *Client) keepTagged(url string, limit int64, etag string, body []byte) {
	if limit <= maxClaims && c.Reuse && etag != "" {
		c.keep(url, etag, body)
	}
}

func (c *Client) waited(
	ctx context.Context, start time.Time, attempt int, resp *http.Response,
) bool {
	after := resp.Header.Get("Retry-After")
	if resp.StatusCode == http.StatusServiceUnavailable && ctx.Value(hasCopy{}) != nil {
		return false
	}

	if !hub.Busy(resp.StatusCode) || ctx.Value(oneTry{}) != nil || ctx.Value(noWait{}) != nil ||
		ctx.Value(hasMirror{}) != nil && c.isSecondHost(resp.Request.URL.String()) {
		return false
	}

	return hub.BackoffUntil(ctx, start, c.retryEnd(start), attempt, after)
}

func (c *Client) once(
	ctx context.Context, url string, limit int64,
) (reply, error) {
	ctx, cancel := context.WithTimeout(ctx, waitFor(limit))
	defer cancel()

	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)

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
		return reply{}, c.notSent(ctx, url, err)
	}

	err = c.failedElsewhere(url, limit, resp)
	if err != nil {
		return reply{}, away{errors.Join(err, resp.Body.Close())}
	}

	body, readErr := c.readFrom(ctx, stop, limit, resp)

	if readErr != nil && resp.StatusCode == http.StatusOK && c.redirected(url, resp) {
		return reply{}, c.awayAt(ctx, resp.Request.URL.String(), readErr)
	}

	return reply{resp: resp, body: body, saved: saved, readErr: readErr}, nil
}

// readFrom reads and closes the body of an answer.
func (c *Client) readFrom(
	ctx context.Context, stop context.CancelCauseFunc, limit int64, resp *http.Response,
) ([]byte, error) {
	var src io.Reader = resp.Body

	if c.Progress != nil && limit > maxClaims && resp.StatusCode == http.StatusOK &&
		ctx.Value(unseenDownload{}) == nil {
		src = progress.Wrap(src, c.Progress, "Downloading", resp.ContentLength)
	}

	if ctx.Value(hasMirror{}) != nil {
		timer := time.AfterFunc(stallWait, func() { stop(context.DeadlineExceeded) })
		defer timer.Stop()

		src = stall{body: src, timer: timer}
	}

	body, readErr := readBody(ctx, src, limit)
	if readErr != nil && ctx.Err() != nil {
		readErr = context.Cause(ctx)
	}

	return body, errors.Join(readErr, resp.Body.Close())
}

// redirected tells that the hub sent the request on to another host.
func (c *Client) redirected(url string, resp *http.Response) bool {
	return c.fromHub(url) && hub.Host(resp.Request.URL.String()) != hub.Host(url)
}

// notSent words a request that got no answer, from the host that gave none.
func (c *Client) notSent(ctx context.Context, url string, err error) error {
	var lost *weburl.Error
	if c.fromHub(url) && errors.As(err, &lost) && hub.Host(lost.URL) != hub.Host(url) {
		return c.awayAt(ctx, lost.URL, err)
	}

	return failed{silent{c.unreachable(url, err)}}
}

// awayAt marks the failure of a host that the hub redirected to.
func (c *Client) awayAt(ctx context.Context, url string, err error) error {
	if ctx.Err() == nil || errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
		c.filesFailed(url)
	}

	return away{c.unreachable(url, err)}
}

// failedElsewhere reports another host that the hub redirected to and that did not serve. A busy
// one is waited for like a busy hub.
func (c *Client) failedElsewhere(url string, limit int64, resp *http.Response) error {
	status := resp.StatusCode
	if c.hasServed(status, limit) || !c.redirected(url, resp) {
		return nil
	}

	other := resp.Request.URL.String()

	err := Fail(ErrNetwork, c.serverReply(other, status, nil))
	switch status {
	case http.StatusNotFound:
		return gone{err}
	case http.StatusUnavailableForLegalReasons:
	default:
		c.filesFailed(other)
	}

	return err
}

func (c *Client) hasServed(status int, limit int64) bool {
	return status == http.StatusOK || status == http.StatusNotModified ||
		status == http.StatusTooManyRequests && c.MirrorURL == "" ||
		status == http.StatusNotFound && limit <= maxClaims
}

// onFiles tells that url is on the file server and that this is not the hub's host.
func (c *Client) onFiles(url string) bool { return c.isHost(url, c.FilesURL) }

func (c *Client) onMirror(url string) bool {
	return c.MirrorURL != "" && c.isHost(url, c.MirrorURL)
}

// isSecondHost tells that url is one of two hosts with the same files.
func (c *Client) isSecondHost(url string) bool { return c.onFiles(url) || c.onMirror(url) }

func (c *Client) isHost(url, base string) bool {
	host := hub.Host(base)

	return hub.Host(url) == host && host != hub.Host(c.HubURL)
}

func (c *Client) serverReply(url string, status int, body []byte) string {
	if c.isSecondHost(url) {
		return fmt.Sprintf("%s had a problem (%d): try again later", hub.Host(url), status)
	}

	return hub.ServerReply(status, body, "")
}

func (c *Client) unreachable(url string, err error) error {
	if c.isSecondHost(url) {
		return Fail(ErrNetwork, hub.UnreachableFiles(url, err).Error())
	}

	return Fail(ErrNetwork, hub.Unreachable(url, err).Error())
}

func (c *Client) fromHub(url string) bool {
	if !strings.HasPrefix(url, c.hub("/")) {
		return false
	}

	// One host for both is a hub, whose 429 and 503 ask for a wait.
	return c.memo.oneHost || !strings.HasPrefix(url, c.staticURL("/"))
}

func onThisMachine(address string) bool {
	parsed, err := weburl.Parse(address)

	return err == nil && (parsed.Hostname() == "127.0.0.1" || parsed.Hostname() == "localhost")
}

// sayFiles names the file server once, since RTLY_HUB does not move it.
func (c *Client) sayFiles(url string) {
	if c.FilesURL != DefaultFilesURL || strings.TrimRight(c.HubURL, "/") == hub.DefaultURL ||
		!strings.HasPrefix(url, c.staticURL("/")) {
		return
	}

	why := "RTLY_HUB does not move the files"
	if onThisMachine(c.HubURL) {
		why = c.HubURL + " did not serve the files"
	}

	c.memo.files.Do(func() {
		if c.Warnings != nil {
			say.Printf(
				say.Safe(c.Warnings),
				"Note: %s: these come from %s (RTLY_FILES sets another)\n",
				why,
				c.FilesURL,
			)
		}
	})
}

// send gives a host a few seconds to start answering when there is another way to go on.
func (c *Client) send(req *http.Request) (*http.Response, error) {
	c.sayFiles(req.URL.String())

	client := c.clientFor(req.URL.String())

	wait := c.firstByteWait(req)
	if wait != 0 {
		ctx, cancel := context.WithCancelCause(req.Context())
		timer := time.AfterFunc(wait, func() { cancel(context.DeadlineExceeded) })

		defer timer.Stop()

		req = req.WithContext(ctx)
	}

	start := time.Now()

	resp, err := client.Do(req)
	if err == nil {
		c.heardFromAHost()
	} else if errors.Is(context.Cause(req.Context()), context.DeadlineExceeded) {
		err = outOfTime(err, time.Since(start))
	}

	return resp, err
}

// HTTP/2 reports a time limit as a cancel, which would read as the user's own interrupt.
func outOfTime(err error, after time.Duration) error {
	limit := &hub.TimeLimitError{After: after}

	if lost, ok := errors.AsType[*weburl.Error](err); ok {
		lost.Err = limit

		return err
	}

	return limit
}

func (c *Client) heardFromAHost() {
	c.memo.heard.Store(true)

	if held := c.memo.held.Swap(nil); held != nil {
		c.warnf("%s", *held)
	}
}

// clientFor still asks the hub once the files host has failed, so that a block is heard, but does
// not follow it there.
func (c *Client) clientFor(url string) *http.Client {
	client := c.httpClient()
	if !c.memo.filesAway.Load() || c.memo.mirrorAway.Load() || !c.fromHub(url) {
		return client
	}

	asks := *client
	asks.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if c.onFiles(next.URL.String()) || len(via) >= maxRedirects {
			return errFilesAway
		}

		return nil
	}

	return &asks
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
		return pageAnswer(status, url)
	case status == http.StatusNotFound:
		return lacking{absent{Fail(ErrRefused, notFound(url))}}
	case status == http.StatusTooManyRequests:
		return c.busyError(resp, body, url)
	case status == http.StatusForbidden:
		return barred{Fail(ErrRefused, "the hub answered 403 for "+hub.Host(url))}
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

func (c *Client) busyError(resp *http.Response, body []byte, url string) error {
	err := Fail(ErrNetwork, hub.BusyReply(resp.Header.Get("Retry-After"), body))
	if c.fromHub(url) && !c.redirected(url, resp) {
		return busy{err}
	}

	return err
}

// busy marks a hub that is there and asked for a wait.
type busy struct{ error }

func (b busy) Unwrap() error { return b.error }

// away marks a file host that failed behind the hub, which says nothing about the hub.
type away struct{ error }

func (a away) Unwrap() error { return a.error }

// gone marks a file that the files host lacks although the hub sent the request there.
type gone struct{ error }

func (g gone) Unwrap() error { return g.error }

type absent struct{ error }

func (a absent) Unwrap() error { return a.error }

// pageAnswer reads a page where data was asked for. The hub answers a path it lacks with one.
func pageAnswer(status int, url string) error {
	answer := absent{Fail(ErrNetwork, hub.NotHub(url))}
	if status == http.StatusNotFound {
		return lacking{answer}
	}

	return answer
}

// lacking marks a 404 that a host gave itself.
type lacking struct{ error }

func (l lacking) Unwrap() error { return l.error }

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

func notFound(url string) string {
	_, rest, found := strings.Cut(url, "/index/")
	if found {
		return hub.NotFound(rest)
	}

	return url + " was not found on the hub (404)"
}
