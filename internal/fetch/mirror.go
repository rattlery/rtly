package fetch

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/hub"
)

// DefaultMirrorURL is the storage provider's own address, so it needs none of Rattlery's DNS names.
const DefaultMirrorURL = "https://s3.gva2.infomaniak.cloud/" +
	"6b76d5db27664eab9ad11e20fb2e614d%3Arattlery-files-mirror"

const mirrorEnv = "RTLY_MIRROR"

var (
	filesWait = 3 * time.Second  //nolint:gochecknoglobals // tests shorten it
	stallWait = 15 * time.Second //nolint:gochecknoglobals // tests shorten it
)

// MirrorURL is the second host with the same files, and empty when there is none.
func MirrorURL(dir string) string {
	mirror, set := os.LookupEnv(mirrorEnv)
	if set {
		return mirror
	}

	cfg, err := config.Load(dir)
	if err == nil && cfg.FilesMirror != nil {
		return *cfg.FilesMirror
	}

	if os.Getenv("RTLY_FILES") != "" {
		return ""
	}

	return DefaultMirrorURL
}

// OwnMirrorEnv keeps a child from taking a mirror that a project names.
func OwnMirrorEnv() string { return mirrorEnv + "=" + OwnMirror() }

// OwnMirror is MirrorURL without any project's say.
func OwnMirror() string {
	mirror, set := os.LookupEnv(mirrorEnv)

	switch {
	case set:
		return mirror
	case os.Getenv("RTLY_FILES") != "":
		return ""
	default:
		return DefaultMirrorURL
	}
}

func (c *Client) mirrorURL(path string) string {
	return strings.TrimRight(c.MirrorURL, "/") + path
}

// hasMirror marks a read that another host can serve too, so it does not wait long for this one.
type hasMirror struct{}

// getFiles reads from the files host, and from its mirror when that one does not serve.
func (c *Client) getFiles(ctx context.Context, path string, limit int64) ([]byte, error) {
	files := c.staticURL(path)
	if c.filesAlone(ctx) {
		return c.get(ctx, files, limit)
	}

	var filesErr error

	if !c.memo.filesAway.Load() {
		body, err := c.briefly(ctx, files, limit)
		// Most owners have no key list, so the mirror is not asked for one the files host lacks.
		if !mirrored(ctx, err, limit) || ctx.Value(noWait{}) != nil && NeverPublished(err) {
			return body, err
		}

		filesErr = err
	}

	return c.fromMirror(ctx, path, limit, filesErr)
}

// fromMirror reads the mirror, and gives the files host the normal wait when that does not help.
func (c *Client) fromMirror(
	ctx context.Context, path string, limit int64, filesErr error,
) ([]byte, error) {
	body, err := c.get(context.WithValue(ctx, hasMirror{}, true), c.mirrorURL(path), limit)

	bad := err == nil
	if bad && c.takenFromMirror(path, limit, body) {
		c.sayMirrored()

		return body, nil
	}

	if ctx.Err() != nil {
		return body, err
	}

	// A 404 page is an answer about one path, never a host that is down.
	silent := errors.Is(err, ErrNetwork) && !NeverPublished(err)
	if silent {
		c.memo.mirrorAway.Store(true)
	}

	full, fullErr := c.askFiles(ctx, path, limit, filesErr)

	switch {
	case fullErr == nil:
		return full, nil
	case bad:
		// The caller's hash check names the fault.
		return body, nil
	case silent:
		return nil, fullErr
	default:
		return nil, c.mirrorHadNone(limit, fullErr)
	}
}

// mirrorHadNone words the failure of the files host for a file that the mirror answered about.
func (c *Client) mirrorHadNone(limit int64, fullErr error) error {
	if !errors.Is(fullErr, ErrNetwork) || limit <= maxClaims && NeverPublished(fullErr) {
		return fullErr
	}

	// The mirror has answered about this path, so the two hosts are not both away.
	return oneSidedError{Fail(ErrNetwork, fullErr.Error()+". Its mirror "+
		hub.Host(c.MirrorURL)+" has no copy of this file")}
}

// oneSidedError marks a failure of one host for a file that the other one answered about.
type oneSidedError struct{ error }

func (o oneSidedError) Unwrap() error { return o.error }

// askFiles asks the files host again, unless it lacks the file and would only say so again.
func (c *Client) askFiles(
	ctx context.Context, path string, limit int64, filesErr error,
) ([]byte, error) {
	if errors.As(filesErr, new(absent)) {
		return nil, filesErr
	}

	return c.get(ctx, c.staticURL(path), limit)
}

// takenFromMirror tells whether to use the mirror's bytes. Claims are saved under the files host's
// address, where an offline run looks for them.
func (c *Client) takenFromMirror(path string, limit int64, body []byte) bool {
	c.memo.mirrorUsed.Store(true)

	if !matchesName(path, body) {
		return false
	}

	if c.Reuse && limit <= maxClaims && strings.HasPrefix(path, "/a/") {
		c.keep(c.staticURL(path), "", body)
	}

	return true
}

// matchesName tells whether a file named by its sha256 has that content.
func matchesName(path string, body []byte) bool {
	sum, named := strings.CutPrefix(path, "/a/")

	return !named || sumHex(body) == sum
}

func (c *Client) filesAlone(ctx context.Context) bool {
	return c.Offline || c.MirrorURL == "" || c.memo.mirrorAway.Load() ||
		ctx.Value(filesOnly{}) != nil
}

// filesOnly marks a read that leaves the mirror out.
type filesOnly struct{}

// pastMirror reads again from the files host when what the mirror served does not check out.
//
//nolint:ireturn // T is whatever the caller reads
func pastMirror[T any](
	ctx context.Context, c *Client, read func(context.Context) (T, error),
) (T, error) {
	out, err := read(ctx)
	if !errors.Is(err, ErrVerify) || !c.memo.mirrorUsed.Load() {
		return out, err
	}

	again, againErr := read(context.WithValue(ctx, filesOnly{}, true))
	if errors.Is(againErr, ErrNetwork) {
		return out, err
	}

	return again, againErr
}

// briefly asks the files host, and forgets a failure so that a later read can wait longer.
func (c *Client) briefly(ctx context.Context, url string, limit int64) ([]byte, error) {
	body, err := c.get(context.WithValue(ctx, hasMirror{}, true), url, limit)
	if err != nil {
		c.memo.answers.Delete(url)
	}

	// A 404, and a 403 for one key list, say nothing about the host.
	refused := errors.As(err, new(barred)) && ctx.Value(noWait{}) == nil
	if ctx.Err() == nil && (errors.Is(err, ErrNetwork) && !NeverPublished(err) || refused) {
		c.filesFailed(url)
	}

	return body, err
}

// mirrored tells whether the mirror may serve what the files host did not.
func mirrored(ctx context.Context, err error, limit int64) bool {
	return err != nil && ctx.Err() == nil &&
		(errors.Is(err, ErrNetwork) || errors.As(err, new(barred)) ||
			limit > maxClaims && errors.As(err, new(absent)))
}

// filesFailed sends the rest of the run to the mirror first.
func (c *Client) filesFailed(url string) {
	if c.MirrorURL != "" && c.onFiles(url) {
		c.memo.filesAway.Store(true)
	}
}

// sayMirrored tells once that the mirror stands in, which only its answer shows.
func (c *Client) sayMirrored() {
	if c.memo.filesAway.Load() && !c.memo.mirrorSaid.Swap(true) {
		c.warnf("%s does not serve: reading from its mirror %s",
			hub.Host(c.staticURL("/")), hub.Host(c.MirrorURL))
	}
}

// barred marks a 403, which a filter on the way also answers.
type barred struct{ error }

func (b barred) Unwrap() error { return b.error }

// stall ends a read whose host has gone quiet while another one has the file.
type stall struct {
	body  io.Reader
	timer *time.Timer
}

func (s stall) Read(buf []byte) (int, error) {
	count, err := s.body.Read(buf)
	if count > 0 {
		s.timer.Reset(stallWait)
	}

	return count, err //nolint:wrapcheck // a reader hands on the error as it is
}

func (c *Client) firstByteWait(req *http.Request) time.Duration {
	ctx := req.Context()
	if !c.fromHub(req.URL.String()) {
		return c.copyWait(ctx, req.URL.String())
	}

	if ctx.Value(hasCopy{}) != nil || ctx.Value(page{}) != nil {
		return hubWait
	}

	return 0
}

// copyWait is firstByteWait for a host other than the hub.
func (c *Client) copyWait(ctx context.Context, url string) time.Duration {
	switch {
	// The mirror is the second chance, so it may take longer to start than the files host.
	case ctx.Value(hasMirror{}) != nil && c.onMirror(url):
		return stallWait
	case ctx.Value(hasMirror{}) != nil:
		return filesWait
	case ctx.Value(noWait{}) != nil:
		return hubWait
	default:
		return 0
	}
}
