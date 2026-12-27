package mcp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
)

type readmeIn struct {
	pkgIn

	Version string `json:"version,omitempty"`
}

type contractsIn struct {
	pkgIn

	Version string `json:"version,omitempty"`
	Item    string `json:"item,omitempty"`
}

func (s *Server) contracts(
	ctx context.Context,
	_ *sdk.CallToolRequest,
	input contractsIn,
) (*sdk.CallToolResult, any, error) {
	args := map[string]any{"version": input.Version, "item": input.Item}

	res := s.hosted(ctx, "contracts", input.pkgIn, args)
	if input.Item == "" || !says(res, "Nothing is named that") {
		cut(res, moreContracts)

		return res, nil, nil
	}

	rest, found := s.withoutLibrary(ctx, input.name(), input.Version, input.Item)
	if !found {
		cut(res, moreContracts)

		return res, nil, nil
	}

	args["item"] = rest

	res = s.hosted(ctx, "contracts", input.pkgIn, args)
	cut(res, moreContracts)

	return res, nil, nil
}

const (
	maxAnswer     = 48 << 10
	moreContracts = "Call get_contracts with item set to one function or type to read it."
	moreReadme    = "No argument reads further: the whole README is in the repository named " +
		"at the top, and get_contracts with item gives single functions."
)

// cut ends an oversized answer at a line, closes its code fences and says what was left out.
func cut(res *sdk.CallToolResult, rest string) {
	if res == nil || res.IsError {
		return
	}

	for _, content := range res.Content {
		text, ok := content.(*sdk.TextContent)
		if !ok || len(text.Text) <= maxAnswer {
			continue
		}

		kept := text.Text[:maxAnswer]
		if end := strings.LastIndex(kept, "\n"); end > 0 {
			kept = kept[:end]
		}

		kept = strings.ToValidUTF8(kept, "")
		left := len(text.Text) - len(kept)
		text.Text = fmt.Sprintf("%s%s\n\nCut here: %d of %d bytes are left out. %s",
			kept, closing(kept), left, len(text.Text), rest)
	}
}

// closing is the line that ends the code fence text leaves open, or nothing.
func closing(text string) string {
	open := ""

	for line := range strings.Lines(text) {
		marks := line[:len(line)-len(strings.TrimLeft(line, "`"))]

		switch {
		case open == "" && len(marks) >= 3:
			open = marks
		case open != "" && strings.TrimSpace(line) == open:
			open = ""
		default:
		}
	}

	if open == "" {
		return ""
	}

	return "\n" + open
}

func (s *Server) withoutLibrary(ctx context.Context, spec, version, item string) (string, bool) {
	prefix, rest, _ := strings.Cut(item, "::")

	return rest, s.isLibrary(ctx, spec, version, prefix)
}

// ItemWithoutLibrary drops a library prefix from an item, which the hub's lookup does not take.
func ItemWithoutLibrary(ctx context.Context, base, spec, version, item string) (string, bool) {
	if !strings.Contains(item, "::") {
		return "", false
	}

	server := &Server{Backend: nil, Hub: base, Version: "", listed: sync.Map{}}

	return server.withoutLibrary(ctx, spec, version, item)
}

func says(res *sdk.CallToolResult, words string) bool {
	return slices.ContainsFunc(res.Content, func(content sdk.Content) bool {
		text, ok := content.(*sdk.TextContent)

		return ok && strings.Contains(text.Text, words)
	})
}

type pkgRow struct {
	entry map[string]any
	full  string
}

func (s *Server) row(ctx context.Context, spec, version string) (pkgRow, error) {
	full, pinned, _ := strings.Cut(spec, "@")

	owner, name, err := manifest.ParseName(fetch.FromAddress(full))
	if err != nil {
		return pkgRow{}, fmt.Errorf("%s: %w", spec, err)
	}

	doc, err := s.document(ctx, "/v0/packages/"+owner+"/"+name, cmp.Or(version, pinned))
	if err != nil {
		return pkgRow{}, err
	}

	root := object(doc)
	if versions, ok := array(root["versions"]); ok && len(versions) > 0 {
		root = object(versions[0])
	}

	return pkgRow{full: owner + "/" + name, entry: root}, nil
}

func (s *Server) isLibrary(ctx context.Context, spec, version, library string) bool {
	row, err := s.row(ctx, spec, version)
	if err != nil {
		return false
	}

	libraries, _ := array(row.entry["libraries"])

	return slices.ContainsFunc(
		libraries,
		func(each any) bool { return object(each)["name"] == library },
	)
}

func (s *Server) noteReadme(ctx context.Context, res *sdk.CallToolResult, spec, version string) {
	const said = "Trust tier: " + fetch.TierRechecked

	if !says(res, said) {
		return
	}

	row, err := s.row(ctx, spec, version)
	if err != nil {
		return
	}

	s.noteVersions(ctx, row.full, row.entry)

	tier := str(row.entry["trust_tier"])
	if tier == "" {
		return
	}

	noted := "Trust tier: " + tier
	if note := str(row.entry["recheck_note"]); note != "" {
		noted += ", " + note
	}

	for _, content := range res.Content {
		if text, is := content.(*sdk.TextContent); is {
			text.Text = strings.Replace(text.Text, said, noted, 1)
		}
	}
}

func (s *Server) readme(
	ctx context.Context, _ *sdk.CallToolRequest, input readmeIn,
) (*sdk.CallToolResult, any, error) {
	res := s.hosted(ctx, "readme", input.pkgIn, map[string]any{"version": input.Version})
	s.noteReadme(ctx, res, input.name(), input.Version)
	cut(res, moreReadme)

	return res, nil, nil
}

// Ask calls one tool of the hub's own MCP server, which already words the answer.
func Ask(
	ctx context.Context, base, version, tool string, args map[string]any,
) (*sdk.CallToolResult, error) {
	return call(ctx, base, version, tool, args, 0)
}

// AskWaiting is Ask for a person at the command line, who waits out a busy hub.
func AskWaiting(
	ctx context.Context, base, version, tool string, args map[string]any,
) (*sdk.CallToolResult, error) {
	return call(ctx, base, version, tool, args, hub.RetryBudget)
}

func call(
	ctx context.Context, base, version, tool string, args map[string]any, patience time.Duration,
) (*sdk.CallToolResult, error) {
	ctx, cancel := context.WithTimeout(ctx, patience+hubTimeout)
	defer cancel()

	busy := ""
	wire := agent.Client(nil)
	wire.Transport = patient(ctx, wire.Transport, patience, &busy)
	failed := func(err error) error {
		if busy != "" {
			return errors.New(busy) //nolint:err113 // the hub's own words
		}

		return err
	}

	client := sdk.NewClient(&sdk.Implementation{
		Name:        "rtly",
		Version:     version,
		Title:       "",
		Description: "",
		WebsiteURL:  "",
		Icons:       nil,
	}, nil)

	session, err := client.Connect(ctx, &sdk.StreamableClientTransport{
		Endpoint:             strings.TrimRight(base, "/") + "/mcp",
		HTTPClient:           wire,
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
		MaxEventSize:         0,
		OAuthHandler:         nil,
	}, nil)
	if err != nil {
		return nil, failed(hub.Unreachable(base, err))
	}

	defer func() { _ = session.Close() }() //nolint:errcheck // the answer is already read

	res, err := session.CallTool(ctx, &sdk.CallToolParams{
		Meta:           nil,
		Name:           tool,
		Arguments:      args,
		InputResponses: nil,
		RequestState:   "",
	})
	if err != nil {
		return nil, failed(fmt.Errorf("%s: %w", tool, err))
	}

	return res, nil
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// patient gives each try hubTimeout to answer, and waits out a busy reply for patience in all.
func patient(
	ctx context.Context, next http.RoundTripper, patience time.Duration, busy *string,
) roundTrip {
	start := hub.Now()

	return func(req *http.Request) (*http.Response, error) {
		for attempt := 0; ; attempt++ {
			try, cancel := context.WithTimeout(ctx, hubTimeout)
			sent := req.Clone(try)

			if req.GetBody != nil {
				body, err := req.GetBody()
				if err != nil {
					cancel()

					return nil, fmt.Errorf("read the request: %w", err)
				}

				sent.Body = body
			}

			resp, err := next.RoundTrip(sent)
			if err != nil {
				cancel()

				return nil, err //nolint:wrapcheck // a transport hands on the error as it is
			}

			if req.Method != http.MethodPost || !hub.Busy(resp.StatusCode) {
				resp.Body = cancelled{ReadCloser: resp.Body, cancel: cancel}

				return resp, nil
			}

			after := resp.Header.Get("Retry-After")
			if patience > 0 && hub.BackoffUntil(ctx, start, start.Add(patience), attempt, after) {
				_ = resp.Body.Close() //nolint:errcheck // a busy reply is thrown away

				cancel()

				continue
			}

			//nolint:errcheck // worded without it
			said, _ := io.ReadAll(io.LimitReader(resp.Body, busyReply))
			*busy = hub.BusyReply(after, said)
			resp.Body = cancelled{ReadCloser: resp.Body, cancel: cancel}

			return resp, nil
		}
	}
}

type cancelled struct {
	io.ReadCloser

	cancel context.CancelFunc
}

func (c cancelled) Close() error {
	defer c.cancel()

	return c.ReadCloser.Close() //nolint:wrapcheck // a body hands on the error as it is
}

const busyReply = 4096

func (s *Server) hosted(
	ctx context.Context, tool string, pkg pkgIn, args map[string]any,
) *sdk.CallToolResult {
	if pkg.name() == "" {
		return refused(errNoSpec)
	}

	args["name"] = pkg.name()

	for key, value := range args {
		if value == "" {
			delete(args, key)
		}
	}

	res, err := Ask(ctx, s.hub(), s.Version, tool, args)
	if err != nil {
		return refused(err)
	}

	return res
}
