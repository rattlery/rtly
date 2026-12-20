package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	claimsKey  = "claims_as_claimed_by_publisher"
	maxBody    = 4 << 20
	hubTimeout = 20 * time.Second
)

var (
	errBackend = errors.New("this build has no backend for that tool")
	errHub     = errors.New("hub refused")
	errBadName = errors.New("name is not owner/name")
	errBadVer  = errors.New("version is not valid")
	errNoSpec  = errors.New("spec is empty")
	pkgRe      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	verRe      = regexp.MustCompile(`^[0-9A-Za-z.+-]+$`)
)

type searchIn struct {
	Query  string `json:"query"            jsonschema:"search words"`
	Proved bool   `json:"proved,omitempty" jsonschema:"only fully proved packages"`
	Page   int    `json:"page,omitempty"   jsonschema:"result page, from 1"`
}

type inspectIn struct {
	Name    string `json:"name"              jsonschema:"owner/name"`
	Version string `json:"version,omitempty" jsonschema:"one version, optional"`
}

type addIn struct {
	Spec string `json:"spec"          jsonschema:"owner/name or owner/name@version"`
	Dir  string `json:"dir,omitempty" jsonschema:"project folder, default current"`
}

type dirIn struct {
	Dir string `json:"dir,omitempty" jsonschema:"project folder, default current"`
}

type noIn struct{}

func text(s string) *sdk.CallToolResult {
	content := &sdk.TextContent{Text: s, Meta: nil, Annotations: nil}

	return &sdk.CallToolResult{
		Meta:              nil,
		Content:           []sdk.Content{content},
		StructuredContent: nil,
		IsError:           false,
		InputRequests:     nil,
		RequestState:      "",
	}
}

func failure(err error) (*sdk.CallToolResult, any, error) {
	res := text(err.Error())
	res.IsError = true

	return res, nil, nil
}

func dirOrDot(dir string) string {
	if dir == "" {
		return "."
	}

	return dir
}

func (s *Server) get(ctx context.Context, path string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, hubTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		strings.TrimRight(s.hub(), "/")+path,
		http.NoBody,
	)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}

	req.Header.Set("Accept", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reach hub: %w", err)
	}

	defer func() { _ = resp.Body.Close() }() //nolint:errcheck // nothing to do when a read-only body fails to close

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("read hub reply: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf(
			"%w: %d %s",
			errHub,
			resp.StatusCode,
			strings.TrimSpace(string(body)),
		)
	}

	return body, nil
}

func (s *Server) search(
	ctx context.Context,
	_ *sdk.CallToolRequest,
	input searchIn,
) (*sdk.CallToolResult, any, error) {
	query := url.Values{"q": {input.Query}}
	if input.Proved {
		query.Set("proved", "1")
	}

	if input.Page > 1 {
		query.Set("page", strconv.Itoa(input.Page))
	}

	body, err := s.get(ctx, "/v0/search?"+query.Encode())
	if err != nil {
		return failure(err)
	}

	return text(string(body)), nil, nil
}

func relabel(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, val := range typed {
			if k == "claims" {
				k = claimsKey
			}

			out[k] = relabel(val)
		}

		return out
	case []any:
		for i := range typed {
			typed[i] = relabel(typed[i])
		}
	default:
	}

	return value
}

func (s *Server) inspect(
	ctx context.Context,
	_ *sdk.CallToolRequest,
	input inspectIn,
) (*sdk.CallToolResult, any, error) {
	owner, name, ok := strings.Cut(input.Name, "/")
	if !ok || !pkgRe.MatchString(owner) || !pkgRe.MatchString(name) {
		return failure(fmt.Errorf("%w: %q", errBadName, input.Name))
	}

	path := "/v0/packages/" + owner + "/" + name

	if input.Version != "" {
		if !verRe.MatchString(input.Version) {
			return failure(fmt.Errorf("%w: %q", errBadVer, input.Version))
		}

		path += "/" + input.Version
	}

	body, err := s.get(ctx, path)
	if err != nil {
		return failure(err)
	}

	var doc any

	err = json.NewDecoder(bytes.NewReader(body)).Decode(&doc)
	if err != nil {
		return failure(fmt.Errorf("hub sent invalid JSON: %w", err))
	}

	out, err := json.MarshalIndent(relabel(doc), "", "  ")
	if err != nil {
		return failure(fmt.Errorf("encode: %w", err))
	}

	return text(string(out)), nil, nil
}

func (s *Server) add(
	ctx context.Context,
	_ *sdk.CallToolRequest,
	input addIn,
) (*sdk.CallToolResult, any, error) {
	if s.Backend == nil {
		return failure(errBackend)
	}

	if strings.TrimSpace(input.Spec) == "" {
		return failure(errNoSpec)
	}

	err := s.Backend.Add(ctx, s.hub(), dirOrDot(input.Dir), input.Spec)
	if err != nil {
		return failure(err)
	}

	return text("added " + input.Spec), nil, nil
}

func (s *Server) verify(
	ctx context.Context,
	_ *sdk.CallToolRequest,
	input dirIn,
) (*sdk.CallToolResult, any, error) {
	if s.Backend == nil {
		return failure(errBackend)
	}

	err := s.Backend.VerifyAll(ctx, s.hub(), dirOrDot(input.Dir))
	if err != nil {
		return failure(err)
	}

	return text("every locked package verified"), nil, nil
}

func (s *Server) doctor(
	ctx context.Context,
	_ *sdk.CallToolRequest,
	_ noIn,
) (*sdk.CallToolResult, any, error) {
	if s.Backend == nil {
		return failure(errBackend)
	}

	var buf bytes.Buffer

	code := s.Backend.Doctor(ctx, &buf)
	res := text(fmt.Sprintf("%sexit code %d", buf.String(), code))
	res.IsError = code != 0

	return res, nil, nil
}
