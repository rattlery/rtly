package fetch

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
)

func (c *Client) Package(ctx context.Context, full string) ([]byte, error) {
	path := "/v0/packages/" + full

	body, err := c.get(ctx, c.hub(path), maxClaims)
	if err == nil {
		c.keepNeeded(path, body)
	}

	if errors.As(err, new(absent)) && errors.Is(err, ErrRefused) {
		err = missing{err}
	}

	c.notLookedUp(err)

	return body, err
}

// RegistryDeps reads them from the module file that the hub's Bazel registry makes of the manifest.
func (c *Client) RegistryDeps(ctx context.Context, name, version string) ([]graph.Dep, bool) {
	owner, pkg := lock.SplitName(name)

	row, err := c.pickRow(ctx, Spec{Owner: owner, Name: pkg, Version: version})
	if err != nil {
		return nil, false
	}

	module := row.Module
	if module == "" {
		module = bazel.ModuleName(name)
	}

	body, err := c.get(
		ctx,
		bazel.RegistryURL(c.HubURL)+"/modules/"+module+"/"+version+"/MODULE.bazel",
		maxSmall,
	)
	if err != nil || !strings.Contains(string(body), strconv.Quote(module)) {
		return nil, false
	}

	deps := []graph.Dep{}

	bazel.EachDep(string(body), func(pkg, pin string) {
		if pkg != name {
			deps = append(deps, graph.Dep{Name: pkg, Version: pin})
		}
	})

	return deps, true
}

func (c *Client) Search(ctx context.Context, query string, page int) ([]byte, error) {
	path := "/v0/search?q=" + url.QueryEscape(query)
	if page > 1 {
		path += "&page=" + strconv.Itoa(page)
	}

	return c.keptRead(ctx, path)
}

// A search is saved in small letters, so the same words in capitals find it offline.
func (c *Client) keptRead(ctx context.Context, path string) ([]byte, error) {
	saved := strings.ToLower(path)
	if c.Offline {
		path = saved
	}

	body, err := c.get(ctx, c.hub(path), maxSmall)
	if err == nil {
		c.keepNeeded(saved, body)
	}

	return body, err
}

// SaveAnswer saves an answer that did not come through get, for SavedAnswer to read offline.
func (c *Client) SaveAnswer(path string, body []byte) { c.keepNeeded(path, body) }

// LastAnswer is what SaveAnswer last kept, read without asking anyone.
func (c *Client) LastAnswer(path string) ([]byte, bool) {
	_, body, found := c.copyOf(c.hub(path))

	return body, found
}

func (c *Client) SavedAnswer(ctx context.Context, path string) ([]byte, error) {
	return c.get(ctx, c.hub(path), maxSmall)
}

func (c *Client) SearchFunctions(ctx context.Context, query string, page int) ([]byte, error) {
	path := "/v0/search/functions?q=" + url.QueryEscape(query)
	if page > 1 {
		path += "&page=" + strconv.Itoa(page)
	}

	return c.keptRead(ctx, path)
}

func (c *Client) Publisher(ctx context.Context, owner string) ([]byte, error) {
	return c.get(ctx, c.hub("/v0/publishers/"+owner), maxClaims)
}
