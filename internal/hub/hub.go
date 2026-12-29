// Package hub is the client of the Rattlery HTTP API.
package hub //nolint:revive // each is a shape of the hub API

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rattlery/rtly/internal/agent"
)

const (
	DefaultURL = "https://api.rattlery.dev"
	envURL     = "RTLY_HUB"
	maxReply   = 1 << 20
	quietWait  = 5 * time.Minute
	answerWait = 15 * time.Minute
	noteAfter  = 3 * time.Second
	megabyte   = 1_000_000
	maxUpload  = 100_000_000
	dialWait   = 10 * time.Second

	minute         = 60
	longestMinutes = 90
)

const fieldName = "name"

const unreadable = "the hub sent a reply rtly cannot read. Run rtly self update, then try again."

const fieldOwner = "owner"

const publishPath = "/v0/publish"

var (
	callWait  = 30 * time.Second //nolint:gochecknoglobals // tests shorten it
	errBadHub = errors.New(
		"RTLY_HUB must be an https:// address (http:// only for localhost or 127.0.0.1)",
	)
	errNotHub = errors.New("not a hub")
	errBusy   = errors.New("hub busy, status 429")
	ErrLimit  = fmt.Errorf("%w: hourly limit", errBusy)
	errEmpty  = errors.New("RTLY_HUB is set but empty: unset it to use " + DefaultURL)
	errServer = errors.New("hub server error, status")
)

func Transport() *http.Transport {
	transport := new(http.Transport)

	base, ok := http.DefaultTransport.(*http.Transport)
	if ok {
		transport = base.Clone()
	}

	dialer := new(net.Dialer)
	dialer.Timeout = dialWait
	dialer.KeepAlive = dialWait
	transport.DialContext = dialer.DialContext

	return transport
}

func NotHub(base string) string { return Host(base) + " is not a Rattlery hub" }

func IsHTML(header http.Header) bool {
	return strings.Contains(strings.ToLower(header.Get("Content-Type")), "text/html")
}

func CheckEnv() error {
	raw, set := os.LookupEnv(envURL)
	if set && strings.TrimSpace(raw) == "" {
		return errEmpty
	}

	_, err := Check(raw)

	return err
}

func NotFound(what string) string {
	return what + " does not exist on the hub (404): check the spelling of the name"
}

func Check(raw string) (string, error) {
	if raw == "" {
		return DefaultURL, nil
	}

	parsed, err := url.Parse(raw)
	if err == nil && parsed.Host != "" {
		local := parsed.Hostname() == "127.0.0.1" || parsed.Hostname() == "localhost"
		if parsed.Scheme == "https" || parsed.Scheme == "http" && local {
			return strings.TrimRight(raw, "/"), nil
		}
	}

	return "", fmt.Errorf("%w, got %q", errBadHub, raw)
}

type RefusedError struct {
	Doubt   *NetworkError //exhaustruct:optional // an earlier try of this publish may have arrived
	Message string
	Code    string
	Status  int
}

func (e *RefusedError) Error() string {
	if e.Status == http.StatusNotFound || e.Status == http.StatusOK {
		return e.Message
	}

	return fmt.Sprintf("the hub refused (%d): %s", e.Status, e.Message)
}

type NetworkError struct {
	Err            error
	Msg            string
	MayHaveArrived bool //exhaustruct:optional
}

func (e *NetworkError) Error() string {
	if e.Msg != "" {
		return e.Msg
	}

	return "cannot reach the hub: " + e.Err.Error()
}

func (e *NetworkError) Answered() bool {
	return errors.Is(e.Err, errServer) || errors.Is(e.Err, errBusy)
}

func Host(base string) string {
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" {
		return base
	}

	return parsed.Host
}

const tenth = time.Second / 10

type TimeLimitError struct{ After time.Duration }

func (t *TimeLimitError) Error() string {
	return "timed out after " + t.After.Round(tenth).String()
}

func (*TimeLimitError) Timeout() bool { return true }

func (*TimeLimitError) Is(target error) bool { return target == context.DeadlineExceeded }

func Reason(err error) string {
	if limit, ok := errors.AsType[*TimeLimitError](err); ok {
		return limit.Error()
	}

	var dns *net.DNSError

	var netErr net.Error

	switch {
	case errors.Is(err, context.Canceled):
		return "you stopped it"
	case errors.As(err, &dns):
		return "no such host"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "timed out"
	case strings.Contains(strings.ToLower(err.Error()), "refused"):
		return "connection refused"
	default:
		return "no answer"
	}
}

func Unreachable(base string, err error) *NetworkError {
	return networkFailure(base, "the hub at "+Host(base), envURL, err)
}

// UnreachableFiles is Unreachable for the file server, which RTLY_HUB does not move.
func UnreachableFiles(address string, err error) *NetworkError {
	return networkFailure(address, Host(address), "RTLY_FILES", err)
}

func networkFailure(base, named, variable string, err error) *NetworkError {
	if errors.Is(err, context.Canceled) {
		return &NetworkError{Err: err, Msg: "you stopped it before " + Host(base) + " answered"}
	}

	return &NetworkError{
		Err: err,
		Msg: fmt.Sprintf(
			"cannot reach %s (%s): check your network or %s%s, then run rtly doctor",
			named,
			Reason(err),
			variable,
			ProxyHint(base),
		),
	}
}

// ProxyHint names the proxy variable that applies to base, when one is set.
func ProxyHint(base string) string {
	names := []string{"HTTPS_PROXY", "https_proxy"}
	if strings.HasPrefix(base, "http://") {
		names = []string{"HTTP_PROXY", "http_proxy"}
	}

	for _, name := range names {
		if os.Getenv(name) != "" {
			return " and the proxy in " + name
		}
	}

	return ""
}

func ServerProblem(status int) string {
	return fmt.Sprintf("the hub had a problem (%d): try again later", status)
}

func BusyMessage(retryAfter string) string {
	if retryAfter == "" {
		return "the hub is busy (429): wait a little, then retry"
	}

	return "the hub is busy (429): try again " + later(retryAfter)
}

// ComeBack swaps "later" for the time the hub named, when it is too long to wait out here.
func ComeBack(message, retryAfter string) string {
	secs, err := strconv.Atoi(retryAfter)
	if err != nil || !tooLong(Now(), secs) {
		return message
	}

	return strings.Replace(message, "ry again later", "ry again "+later(retryAfter), 1)
}

func ServerReply(status int, data []byte, outcome string) string {
	text := strings.TrimRight(Message(data), ". ")
	if text == "" {
		return ServerProblem(status)
	}

	return text + outcome + ". Try again later, or write to info@rattlery.dev if it lasts."
}

func outcome(path string) string {
	if path == publishPath {
		return ". Nothing was published"
	}

	return ""
}

func BusyReply(retryAfter string, data []byte) string {
	ans := reply(data)
	if ans.text == "" || ans.code == "BUSY" {
		return BusyMessage(retryAfter)
	}

	text := strings.TrimRight(ans.text, ". ")
	if strings.Contains(strings.ToLower(text), "try again") {
		return text + "."
	}

	return text + ". Try again " + later(retryAfter) + "."
}

func later(retryAfter string) string {
	secs, err := strconv.Atoi(retryAfter)
	if err != nil || secs <= 0 {
		return "later"
	}

	count, unit := (secs+minute-1)/minute, "minute"
	if count > longestMinutes {
		count, unit = (count+minute-1)/minute, "hour"
	}

	if count != 1 {
		unit += "s"
	}

	return fmt.Sprintf("in %d %s", count, unit)
}

func (e *NetworkError) Unwrap() error { return e.Err }

type Pass struct {
	Token string `json:"pass"`
	Login string `json:"login"`
}

type Published struct {
	CheckRunBy  time.Time `json:"check_run_by,omitzero"` //nolint:tagliatelle // the hub fixes this name
	Name        string    `json:"name"`
	Version     string    `json:"version"`
	SHA256      string    `json:"sha256"`
	URL         string    `json:"url"`
	Entry       string    `json:"entry"`
	Warnings    []string  `json:"warnings,omitempty"`
	OtherKeys   []string  `json:"other_keys,omitempty"` //nolint:tagliatelle // the hub fixes this name
	Index       int64     `json:"index"`
	LogWaiting  bool      `json:"log_waiting,omitempty"`  //nolint:tagliatelle // the hub fixes this name
	RequiredOff bool      `json:"required_off,omitempty"` //nolint:tagliatelle // the hub fixes this name
}

// Client calls the hub. Note hears what a slow write waits for. A publish upload ends only after
// Quiet without a byte moving, and Answer is the wait once all is sent. Zero means the default.
type Client struct {
	HTTP *http.Client
	Note func(string) //exhaustruct:optional
	// Renew gets a new pass, and is set only where nobody has to be asked for one.
	Renew     func(context.Context) (string, error) //exhaustruct:optional
	Base      string
	NoteAfter time.Duration //exhaustruct:optional
	Quiet     time.Duration //exhaustruct:optional
	Answer    time.Duration //exhaustruct:optional
	gaveUp    bool          //exhaustruct:optional
}

func BaseURL() string {
	return cmp.Or(strings.TrimRight(os.Getenv(envURL), "/"), DefaultURL)
}

func New() *Client {
	return &Client{Base: BaseURL(), HTTP: agent.Client(Transport())}
}

func (c *Client) Config(ctx context.Context) (map[string]string, error) {
	var cfg map[string]string

	err := c.do(ctx, http.MethodGet, "/v0/config", "", "", nil, &cfg)

	return cfg, err
}

// Site is the address of the hub's web pages, as its API root names it.
func (c *Client) Site(ctx context.Context) (string, error) {
	var root struct {
		Site string `json:"site"`
	}

	err := c.do(ctx, http.MethodGet, "/", "", "", nil, &root)

	return strings.TrimRight(root.Site, "/"), err
}

func (c *Client) LoginGitHub(ctx context.Context, token string, remember bool) (Pass, error) {
	return c.login(ctx, "/v0/login", token, remember)
}

func (c *Client) LoginOIDC(ctx context.Context, token string) (Pass, error) {
	return c.login(ctx, "/v0/login/oidc", token, false)
}

func (c *Client) LoginGitLab(ctx context.Context, token string) (Pass, error) {
	return c.login(ctx, "/v0/login/gitlab", token, false)
}

func (c *Client) LinkGitLab(ctx context.Context, pass, scope, namespace string) error {
	return c.link(ctx, http.MethodPost, pass, scope, namespace)
}

func (c *Client) UnlinkGitLab(ctx context.Context, pass, scope, namespace string) error {
	return c.link(ctx, http.MethodDelete, pass, scope, namespace)
}

func (c *Client) Logout(ctx context.Context, pass string) error {
	return c.do(ctx, http.MethodPost, "/v0/logout", pass, "", nil, nil)
}

func (c *Client) Publish(
	ctx context.Context,
	pass string,
	archive, claims []byte,
	signature string,
	folder ...string,
) (Published, error) {
	form := uploadForm{
		claims: claims, signature: signature, folder: strings.Join(folder, ""),
	}

	body, kind, err := form.with(archive)
	if err != nil {
		return Published{}, err
	}

	if len(body) > maxUpload {
		body, kind = c.smaller(&form, archive, body, kind)
	}

	if len(body) > maxUpload {
		return Published{}, &RefusedError{
			Status: http.StatusRequestEntityTooLarge,
			Message: fmt.Sprintf("the upload is %d bytes, too large: the hub takes at most %d. "+
				"Nothing was sent. Leave files out of the package and publish again", len(body), maxUpload),
			Code: "",
		}
	}

	var out Published

	err = c.do(ctx, http.MethodPost, publishPath, pass, kind, body, &out)

	return out, err
}

func (c *Client) Yank(ctx context.Context, pass, name, version, reason string) (Published, error) {
	return c.change(ctx, "/v0/yank", pass, name, version, reason)
}

func (c *Client) Unyank(ctx context.Context, pass, name, version string) (Published, error) {
	return c.change(ctx, "/v0/unyank", pass, name, version, "")
}

func (c *Client) Deprecate(
	ctx context.Context,
	pass, name, message, successor string,
) (Published, error) {
	return c.keyPost(ctx, "/v0/deprecate", pass, map[string]any{
		fieldName: name, "message": message, "successor": successor,
	})
}

func (c *Client) Undeprecate(ctx context.Context, pass, name string) (Published, error) {
	return c.keyPost(ctx, "/v0/undeprecate", pass, map[string]any{fieldName: name})
}

func (c *Client) keyPost(
	ctx context.Context,
	path, pass string,
	req map[string]any,
) (Published, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return Published{}, fmt.Errorf("encode request: %w", err)
	}

	var out Published

	err = c.do(ctx, http.MethodPost, path, pass, "application/json", body, &out)

	return out, err
}

func (c *Client) link(ctx context.Context, method, pass, scope, namespace string) error {
	body, err := json.Marshal(map[string]string{"scope": scope, "namespace": namespace})
	if err != nil {
		return fmt.Errorf("encode request: %w", err)
	}

	var out map[string]string

	return c.do(
		ctx,
		method,
		"/v0/gitlab/link",
		pass,
		"application/json",
		body,
		&out,
	)
}

func (c *Client) change(
	ctx context.Context, path, pass, name, version, reason string,
) (Published, error) {
	req := map[string]string{fieldName: name, "version": version}
	if reason != "" {
		req["reason"] = reason
	}

	body, err := json.Marshal(req)
	if err != nil {
		return Published{}, fmt.Errorf("encode request: %w", err)
	}

	var out Published

	err = c.do(ctx, http.MethodPost, path, pass, "application/json", body, &out)

	return out, err
}

func (c *Client) login(ctx context.Context, path, token string, remember bool) (Pass, error) {
	body, err := json.Marshal(map[string]any{"token": token, "remember": remember})
	if err != nil {
		return Pass{}, fmt.Errorf("encode login: %w", err)
	}

	var reply Pass

	err = c.do(ctx, http.MethodPost, path, "", "application/json", body, &reply)
	if err != nil {
		return Pass{}, err
	}

	if reply.Token == "" {
		return Pass{}, &RefusedError{
			Status:  http.StatusOK,
			Message: unreadable,
			Code:    "",
		}
	}

	return reply, nil
}

func (c *Client) do(
	ctx context.Context, method, path, pass, contentType string, payload []byte, out any,
) error {
	var doubt *NetworkError

	until, _ := ctx.Value(budget{}).(time.Time) //nolint:errcheck,revive // none set reads as zero
	next := tries{start: Now(), until: until, pass: pass, attempt: 0}

	for ; ; next.attempt++ {
		//nolint:bodyclose // once closes the body
		resp, data, err := c.once(ctx, method, path, next.pass, contentType, payload)
		if err != nil {
			if doubt != nil {
				return doubt
			}

			return err
		}

		// The hub refuses a second publish of a version, so trying a bare 503 again is harmless.
		unsure := c.unsure(method, path, resp, data)
		if unsure != nil {
			doubt = unsure

			if resp.StatusCode != http.StatusServiceUnavailable {
				return unsure
			}
		}

		again, err := c.again(ctx, resp, data, &next)
		if err != nil {
			return cmp.Or(doubtOf(doubt), err) //nolint:wrapcheck // hub errors are typed
		}

		if !again {
			return c.settle(path, resp, data, out, doubt)
		}
	}
}

// doubtOf keeps a nil doubt from turning into a non-nil error.
func doubtOf(doubt *NetworkError) error {
	if doubt == nil {
		return nil
	}

	return doubt
}

// settle keeps the doubt of an earlier try over a later failure, and over a conflict that the
// earlier try may have caused. A publish looks at the live archive itself after a conflict.
func (c *Client) settle(
	path string, resp *http.Response, data []byte, out any, doubt *NetworkError,
) error {
	failed := resp.StatusCode >= http.StatusInternalServerError || Busy(resp.StatusCode)
	mine := resp.StatusCode == http.StatusConflict && path != publishPath

	if doubt != nil && (failed || mine) {
		return doubt
	}

	err := c.decode(resp, data, out)

	if refused, ok := errors.AsType[*RefusedError](err); ok {
		refused.Doubt = doubt
	}

	return err
}

func (c *Client) once(
	ctx context.Context, method, path, pass, contentType string, payload []byte,
) (*http.Response, []byte, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	limit := c.limit(path)

	timer := time.AfterFunc(limit, func() { cancel(context.DeadlineExceeded) })
	defer timer.Stop()

	var connected atomic.Bool

	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{ //nolint:exhaustruct_v5 // one hook
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	})

	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, body)
	if err != nil {
		return nil, nil, fmt.Errorf("build request: %w", err)
	}

	sent := make(chan struct{})
	answer := cmp.Or(c.Answer, answerWait)

	if path == publishPath {
		track(req, sent, func() { timer.Reset(limit) }, func() { timer.Reset(answer) })
	}

	setHeaders(req, pass, contentType)

	write := writes(method, path)
	if write {
		stop := c.noteWait(path, len(payload), sent)
		defer stop()
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, nil, c.lost(ctx, err, path, write, connected.Load())
	}

	defer resp.Body.Close() //nolint:errcheck // a failed close of a read body is harmless

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxReply))
	if err != nil {
		return nil, nil, c.lost(ctx, err, path, write, connected.Load())
	}

	return resp, data, nil
}

func (c *Client) limit(path string) time.Duration {
	if path == publishPath {
		return cmp.Or(c.Quiet, quietWait)
	}

	return callWait
}

func setHeaders(req *http.Request, pass, contentType string) {
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	if pass != "" {
		req.Header.Set("Authorization", "Bearer "+pass)
	}

	req.Header.Set("Accept", "application/json")
}

func (c *Client) decode(resp *http.Response, data []byte, out any) error {
	if resp.StatusCode >= http.StatusInternalServerError {
		return &NetworkError{
			Err: fmt.Errorf("%w %d: %s", errServer, resp.StatusCode, Message(data)),
			Msg: ComeBack(
				ServerReply(resp.StatusCode, data, outcome(resp.Request.URL.Path)),
				resp.Header.Get("Retry-After"),
			),
		}
	}

	if IsHTML(resp.Header) {
		return &NetworkError{Err: errNotHub, Msg: NotHub(c.Base)}
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		if lim, ok := limitOf(resp, data); ok {
			return &NetworkError{Err: ErrLimit, Msg: lim.message()}
		}

		return &NetworkError{Err: errBusy, Msg: BusyReply(resp.Header.Get("Retry-After"), data)}
	}

	if resp.StatusCode >= http.StatusMultipleChoices {
		return refusal(resp, data)
	}

	if out == nil {
		return nil
	}

	err := json.Unmarshal(data, out)
	if err != nil {
		return &RefusedError{
			Status:  resp.StatusCode,
			Message: unreadable,
			Code:    "",
		}
	}

	return nil
}

func refusal(resp *http.Response, data []byte) *RefusedError {
	ans := reply(data)

	switch {
	case ans.text != "":
	case resp.StatusCode == http.StatusNotFound:
		ans.text = resp.Request.URL.Path + " was not found on the hub (404)"
	case resp.StatusCode == http.StatusRequestEntityTooLarge:
		ans.text = "the hub refused the archive as too large (413)"
	default:
		ans.text = http.StatusText(resp.StatusCode)
	}

	return &RefusedError{Status: resp.StatusCode, Message: ans.text, Code: ans.code}
}

func Message(data []byte) string {
	return reply(data).text
}

type answer struct{ code, text string }

func reply(data []byte) answer {
	var body struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}

	if json.Unmarshal(data, &body) == nil && body.Error != "" {
		if body.Message != "" {
			return answer{code: body.Error, text: body.Message}
		}

		return answer{code: body.Error, text: body.Error}
	}

	return answer{code: "", text: ""}
}
