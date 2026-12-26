// Package login gets a hub pass from GitHub on a laptop, or from the CI provider's identity.
package login

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/keep"
	"github.com/rattlery/rtly/internal/say"
)

const (
	ciTrue        = "true"
	jwtParts      = 3
	audience      = "rattlery.dev"
	githubURL     = "https://github.com"
	maxReply      = 1 << 20
	minPoll       = 5 * time.Second
	slowDown      = 5 * time.Second
	grantType     = "urn:ietf:params:oauth:grant-type:device_code"
	gitlabMissing = "publishing from GitLab CI needs the identity token: " +
		"add an id_tokens entry named RATTLERY_ID_TOKEN with aud api.rattlery.dev to the job"
	oidcMissing = "publishing from GitHub Actions needs the workflow permission: " +
		`add "permissions: id-token: write" to the job`
)

var (
	ErrOIDCPermission = errors.New(oidcMissing)
	ErrGitLabToken    = errors.New(gitlabMissing)
	ErrDenied         = errors.New(
		"GitHub login was not finished (it was denied or the code expired). Run: rtly login --remember",
	)
	ErrReply = errors.New("unreadable reply")
)

type Login struct {
	Keep   *keep.Store
	Hub    *hub.Client
	HTTP   *http.Client
	Env    func(string) string
	Out    io.Writer
	GitHub string
	token  string
	Poll   time.Duration

	Remember bool
}

func New(
	client *hub.Client,
	httpClient *http.Client,
	env func(string) string,
	out io.Writer,
) *Login {
	return &Login{
		Hub: client, HTTP: httpClient, Env: env, Out: out,
		Keep: nil, GitHub: "", Poll: 0, Remember: false, token: "",
	}
}

func (l *Login) Pass(ctx context.Context) (hub.Pass, error) {
	if l.Env("GITLAB_CI") == ciTrue {
		return l.gitlab(ctx)
	}

	if l.Env("GITHUB_ACTIONS") == ciTrue {
		return l.ci(ctx)
	}

	if l.Keep != nil && !l.Remember {
		entry, ok := l.Keep.Load()
		if ok {
			return hub.Pass{Token: entry.Pass, Login: entry.Login}, nil
		}
	}

	if l.token != "" {
		return l.exchange(ctx)
	}

	return l.device(ctx)
}

func InCI(env func(string) string) bool {
	return env("GITHUB_ACTIONS") == ciTrue || env("GITLAB_CI") == ciTrue
}

func (l *Login) gitlab(ctx context.Context) (hub.Pass, error) {
	token := l.Env("RATTLERY_ID_TOKEN")
	if token == "" {
		return hub.Pass{}, ErrGitLabToken
	}

	return l.Hub.LoginGitLab(ctx, token) //nolint:wrapcheck // hub errors are typed
}

func (l *Login) ci(ctx context.Context) (hub.Pass, error) {
	reqURL, reqToken := l.Env(
		"ACTIONS_ID_TOKEN_REQUEST_URL",
	), l.Env(
		"ACTIONS_ID_TOKEN_REQUEST_TOKEN",
	)
	if reqURL == "" || reqToken == "" {
		return hub.Pass{}, ErrOIDCPermission
	}

	sep := "?"
	if strings.Contains(reqURL, "?") {
		sep = "&"
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		reqURL+sep+"audience="+url.QueryEscape(audience),
		http.NoBody,
	)
	if err != nil {
		return hub.Pass{}, fmt.Errorf("build token request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+reqToken)
	req.Header.Set("Accept", "application/json")

	var reply struct {
		Value string `json:"value"`
	}

	err = l.json(req, &reply)
	if err != nil {
		return hub.Pass{}, fmt.Errorf("get the workflow token: %w", err)
	}

	if reply.Value == "" {
		return hub.Pass{}, ErrOIDCPermission
	}

	if l.Hub.Renew == nil && l.waitsForLimit(reply.Value) {
		l.Hub.Renew = func(ctx context.Context) (string, error) {
			pass, err := l.ci(ctx)

			return pass.Token, err
		}
	}

	return l.Hub.LoginOIDC(ctx, reply.Value) //nolint:wrapcheck // hub errors are typed
}

// Waiting uses the job's minutes, which are free only for a public repository.
func (l *Login) waitsForLimit(token string) bool {
	switch l.Env("RTLY_WAIT_FOR_LIMIT") {
	case "1":
		return true
	case "0":
		return false
	}

	parts := strings.Split(token, ".")
	if len(parts) != jwtParts {
		return false
	}

	data, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}

	var claims struct {
		Visibility string `json:"repository_visibility"` //nolint:tagliatelle // GitHub's claim name
	}

	return json.Unmarshal(data, &claims) == nil && claims.Visibility == "public"
}

func (l *Login) device(ctx context.Context) (hub.Pass, error) {
	cfg, err := l.Hub.Config(ctx)
	if err != nil {
		return hub.Pass{}, err //nolint:wrapcheck // hub errors are typed
	}

	clientID := cfg["github_client_id"]
	if clientID == "" {
		return hub.Pass{}, &hub.RefusedError{
			Status:  http.StatusOK,
			Message: "the hub sent a reply rtly cannot read. Run rtly self update, then try again.",
			Code:    "",
		}
	}

	//nolint:tagliatelle // GitHub's wire format is snake_case
	var code struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
		URI        string `json:"verification_uri"`
		Expires    int    `json:"expires_in"`
		Interval   int    `json:"interval"`
	}

	form := url.Values{"client_id": {clientID}, "scope": {cfg["scope"]}}

	err = l.post(ctx, "/login/device/code", form, &code)
	if err != nil {
		return hub.Pass{}, fmt.Errorf("start the GitHub login: %w", err)
	}

	say.Printf(l.Out, "Open %s and enter the code %s\n", code.URI, code.UserCode)

	l.token, err = l.wait(ctx, clientID, code.DeviceCode, code.Interval, code.Expires)
	if err != nil {
		return hub.Pass{}, err
	}

	return l.exchange(ctx)
}

// A plain hub pass lapses after minutes, so a long build trades the GitHub token for a fresh one.
func (l *Login) exchange(ctx context.Context) (hub.Pass, error) {
	pass, err := l.Hub.LoginGitHub(ctx, l.token, l.Remember)
	if err != nil {
		return hub.Pass{}, err //nolint:wrapcheck // hub errors are typed
	}

	if l.Remember && l.Keep != nil {
		err = l.Keep.Save(keep.Entry{Pass: pass.Token, Login: pass.Login})
		if err != nil {
			return hub.Pass{}, fmt.Errorf("remember this device: %w", err)
		}
	}

	return pass, nil
}

func (l *Login) wait(
	ctx context.Context,
	clientID, device string,
	interval, expires int,
) (string, error) {
	delay := max(time.Duration(interval)*time.Second, minPoll)
	if l.Poll > 0 {
		delay = l.Poll
	}

	deadline := time.Now().Add(time.Duration(expires) * time.Second)
	form := url.Values{"client_id": {clientID}, "device_code": {device}, "grant_type": {grantType}}

	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("login: %w", ctx.Err())
		case <-time.After(delay):
		}

		//nolint:tagliatelle // GitHub's wire format is snake_case
		var reply struct {
			Token string `json:"access_token"`
			Error string `json:"error"`
		}

		err := l.post(ctx, "/login/oauth/access_token", form, &reply)
		if err != nil {
			return "", fmt.Errorf("poll the GitHub login: %w", err)
		}

		switch reply.Error {
		case "":
			return reply.Token, nil
		case "authorization_pending":
		case "slow_down":
			delay += slowDown
		default:
			return "", fmt.Errorf("%w (GitHub said %s)", ErrDenied, reply.Error)
		}
	}

	return "", ErrDenied
}

func (l *Login) post(ctx context.Context, path string, form url.Values, out any) error {
	base := l.GitHub
	if base == "" {
		base = githubURL
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		base+path,
		strings.NewReader(form.Encode()),
	)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	err = l.json(req, out)

	refused, isRefused := errors.AsType[*hub.RefusedError](err)
	if isRefused {
		refused.Message = fmt.Sprintf(
			"GitHub did not accept the login (%d). Run: rtly login --remember", refused.Status,
		)
		refused.Status = http.StatusOK
	}

	network, isNetwork := errors.AsType[*hub.NetworkError](err)
	if isNetwork {
		network.Msg = "cannot reach GitHub: " + network.Err.Error()
	}

	return err
}

func (l *Login) json(req *http.Request, out any) error {
	resp, err := l.HTTP.Do(req)
	if err != nil {
		return &hub.NetworkError{Err: err, Msg: ""}
	}

	defer resp.Body.Close() //nolint:errcheck // a failed close of a read body is harmless

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxReply))
	if err != nil {
		return &hub.NetworkError{Err: err, Msg: ""}
	}

	if resp.StatusCode >= http.StatusMultipleChoices {
		return &hub.RefusedError{
			Status:  resp.StatusCode,
			Message: strings.TrimSpace(string(data)),
			Code:    "",
		}
	}

	err = json.Unmarshal(data, out)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrReply, err)
	}

	return nil
}
