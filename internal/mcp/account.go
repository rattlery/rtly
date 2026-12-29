package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/keep"
	"github.com/rattlery/rtly/internal/login"
)

const (
	keyHub     = "hub"
	keyAccount = "account"
	keyStatus  = "status"
	keyNote    = "note"
	keyURL     = "url"
	keyFrom    = "from"
	fromEnv    = "default"
)

var errHubEnv = errors.New("RTLY_HUB is not a valid hub address")

type signIn struct {
	expires time.Time
	failed  error
	url     string
	code    string
	over    bool
}

func (s *signIn) waiting() bool { return s != nil && !s.over && time.Now().Before(s.expires) }

func (s *signIn) reply() map[string]any {
	return map[string]any{
		keyStatus: "waiting", keyURL: s.url, "code": s.code,
		"expires_at": s.expires.Format(time.RFC3339),
		keyNote: "Give the user the url and code. Only they confirm it, in their browser. " +
			"Then call get_login_status.",
	}
}

type emptyIn struct{}

type createIn struct {
	Agents  *bool  `json:"agents,omitempty"`
	Name    string `json:"name"`
	Dir     string `json:"dir,omitempty"`
	License string `json:"license,omitempty"`
	Bin     bool   `json:"bin,omitempty"`
}

func jsonText(reply map[string]any) (*sdk.CallToolResult, any, error) {
	out, err := json.Marshal(reply)
	if err != nil {
		return failure(fmt.Errorf("encode: %w", err))
	}

	return text(string(out)), nil, nil
}

// plain drops what could hold a secret from an address.
func plain(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return "unreadable"
	}

	parsed.User, parsed.RawQuery, parsed.Fragment = nil, "", ""

	return parsed.String()
}

// hubBase is the address the command line keys its saved login by.
func (s *Server) hubBase() (string, error) {
	err := hub.CheckEnv()
	if s.Hub != "" {
		err = nil
	}

	if err != nil {
		return "", errHubEnv
	}

	base, err := hub.Check(s.hub())
	if err != nil {
		return "", errHubEnv
	}

	return base, nil
}

func (s *Server) loginStatus(
	_ context.Context, _ *sdk.CallToolRequest, _ emptyIn,
) (*sdk.CallToolResult, any, error) {
	base, err := s.hubBase()
	if err != nil {
		return failure(err)
	}

	entry, found := keep.Default(base).Load()
	inCI := login.InCI(os.Getenv)
	reply := map[string]any{
		keyHub: plain(base), "logged_in": found, "in_ci": inCI,
		"missing_for_publish": missing(entry.Login),
	}

	if found {
		reply[keyAccount] = entry.Login
		reply["expires"] = "no date is stored: it lasts until rtly logout or the hub revokes it"
		reply[keyNote] = "Read from this machine, not checked against the hub."

		return jsonText(reply)
	}

	s.signing.Lock()
	defer s.signing.Unlock()

	now := s.signed
	if now.waiting() {
		reply["login"] = now.reply()
	} else if now != nil && now.failed != nil {
		reply["last_login_error"] = loginProblem(now.failed)
	}

	return jsonText(reply)
}

func loginProblem(err error) string {
	if errors.Is(err, login.ErrDenied) {
		return "GitHub login was not finished (it was denied or the code expired): " +
			"call start_login again"
	}

	return err.Error()
}

func missing(account string) []string {
	lacks := []string{}
	if login.InCI(os.Getenv) {
		return lacks
	}

	if account == "" {
		lacks = append(lacks,
			"a login: call start_login, or the user runs rtly login --remember")
	}

	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		lacks = append(lacks, "x86-64 Linux, where the upload proves first: "+
			"publish from CI, which write_manifest with ci sets up")
	}

	return lacks
}

func (s *Server) startLogin(
	ctx context.Context, _ *sdk.CallToolRequest, _ emptyIn,
) (*sdk.CallToolResult, any, error) {
	if login.InCI(os.Getenv) {
		return jsonText(map[string]any{
			keyStatus: "not_needed", keyNote: "In CI publish_package uses the job's identity.",
		})
	}

	base, err := s.hubBase()
	if err != nil {
		return failure(err)
	}

	store := keep.Default(base)
	if entry, found := store.Load(); found {
		return jsonText(map[string]any{keyStatus: "logged_in", keyAccount: entry.Login})
	}

	s.signing.Lock()
	defer s.signing.Unlock()

	if s.signed.waiting() {
		return jsonText(s.signed.reply())
	}

	return s.askGitHub(ctx, base, store)
}

func (s *Server) askGitHub(
	ctx context.Context, base string, store *keep.Store,
) (*sdk.CallToolResult, any, error) {
	client := hub.New()
	client.Base = base

	runner := login.New(client, agent.Client(nil), os.Getenv, io.Discard)
	runner.Keep, runner.Remember = store, true
	runner.GitHub, runner.Poll = s.GitHub, s.Poll

	quick, cancel := context.WithTimeout(ctx, hubTimeout)
	defer cancel()

	device, err := runner.Start(quick)
	if err != nil {
		return failure(err)
	}

	if device.Code == "" {
		return failure(login.ErrReply)
	}

	now := &signIn{
		url: device.URI, code: device.Code, over: false, failed: nil,
		expires: time.Now().Add(time.Duration(device.Expiry) * time.Second),
	}
	s.signed = now

	// The request ends long before the person confirms.
	after := context.WithoutCancel(ctx)

	go func() {
		_, failed := runner.Finish(after, device)

		s.signing.Lock()
		defer s.signing.Unlock()

		now.over, now.failed = true, failed
	}()

	return jsonText(now.reply())
}

func (s *Server) create(
	ctx context.Context, _ *sdk.CallToolRequest, input createIn,
) (*sdk.CallToolResult, any, error) {
	name := strings.TrimSpace(input.Name)

	for _, value := range []string{name, input.License} {
		if strings.HasPrefix(value, "-") {
			return failure(fmt.Errorf("%w: %q", errBadArg, clip(value)))
		}
	}

	if name == "" {
		return failure(errNoSpec)
	}

	res, extra, err := s.call(ctx, input.Dir, newArgs(name, input)...)
	if res != nil {
		for _, content := range res.Content {
			if said, isText := content.(*sdk.TextContent); isText {
				said.Text = asTools(said.Text)
			}
		}
	}

	return res, extra, err
}

func newArgs(name string, input createIn) []string {
	args := []string{"new", name}
	if input.Bin {
		args = append(args, "--bin")
	}

	if input.License != "" {
		args = append(args, "--license", input.License)
	}

	if input.Agents != nil && !*input.Agents {
		args = append(args, "--no-agents")
	}

	return args
}

func keyNames(keys []string) []string {
	names := make([]string, 0, len(keys))

	for _, key := range keys {
		name, _, found := strings.Cut(key, "+")
		if !found {
			name = "unreadable"
		}

		names = append(names, name)
	}

	return names
}

func mirrorFrom(cfg *config.Config) string {
	_, set := os.LookupEnv("RTLY_MIRROR")

	switch {
	case set:
		return "RTLY_MIRROR"
	case cfg.FilesMirror != nil:
		return config.FileName
	default:
		return fromEnv
	}
}

func (s *Server) settings(
	_ context.Context, _ *sdk.CallToolRequest, input dirIn,
) (*sdk.CallToolResult, any, error) {
	base, err := s.hubBase()
	if err != nil {
		return failure(err)
	}

	here := filepath.Clean(dirOrDot(input.Dir))
	if !filepath.IsAbs(here) {
		here = filepath.Join(s.root, here)
	}

	info, err := os.Stat(here)
	if err != nil || !info.IsDir() {
		return failure(fmt.Errorf("%w: %q", errNoDir, clip(input.Dir)))
	}

	project := bazel.ProjectDir(here)

	cfg, err := config.Load(project)
	if err != nil {
		return failure(err)
	}

	hubFrom := fromEnv
	if os.Getenv("RTLY_HUB") != "" {
		hubFrom = "RTLY_HUB"
	}

	return jsonText(map[string]any{
		"project": project,
		keyHub:    map[string]any{keyURL: plain(base), keyFrom: hubFrom},
		"mirror": map[string]any{
			keyURL:  shown(fetch.MirrorURL(project)),
			keyFrom: mirrorFrom(&cfg),
		},
		"files_host": shown(os.Getenv("RTLY_FILES")),
		"trust":      trust(&cfg),
		"statistics": !agent.StatsOff(),
		"offline":    agent.Offline(),
	})
}

func shown(address string) string {
	if address == "" {
		return ""
	}

	return plain(address)
}

func trust(cfg *config.Config) map[string]any {
	quorum, err := strconv.Atoi(os.Getenv("RTLY_WITNESS_QUORUM"))
	if err != nil {
		quorum = 0
	}

	own := strings.FieldsFunc(os.Getenv("RTLY_WITNESS_KEYS"), func(r rune) bool {
		return strings.ContainsRune(", \n;", r)
	})

	return map[string]any{
		"min_tier":            cfg.MinTier,
		"refuse_disputed":     cfg.RefuseDisputed,
		"allowed_licenses":    append([]string{}, cfg.AllowedLicenses...),
		"witness_keys":        keyNames(cfg.WitnessKeys),
		"witness_quorum":      cfg.WitnessQuorum,
		"your_witness_keys":   keyNames(own),
		"your_witness_quorum": quorum,
	}
}
