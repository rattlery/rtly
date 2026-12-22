package fetch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/lock"
)

type Advisory struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Severity  string   `json:"severity"`
	Summary   string   `json:"summary"`
	URL       string   `json:"url"`
	Versions  []string `json:"versions"`
	Withdrawn bool     `json:"withdrawn"`
}

type deprecationNote struct {
	Message   string `json:"message"`
	Successor string `json:"successor"`
}

type packageNote struct {
	Deprecated *deprecationNote `json:"deprecated"`
}

func (a *Advisory) hits(name, version string) bool {
	return !a.Withdrawn && a.Name == name &&
		(slices.Contains(a.Versions, "*") || slices.Contains(a.Versions, version))
}

func (a *Advisory) line() string {
	text := fmt.Sprintf("advisory %s (%s): %s", a.ID, a.Severity, a.Summary)
	if a.URL != "" {
		text += " " + a.URL
	}

	return text
}

func (c *Client) Advisories(ctx context.Context) ([]Advisory, error) {
	body, err := c.getStatic(ctx, "/v0/advisories")
	if err != nil {
		return nil, err
	}

	var feed struct {
		Advisories []Advisory `json:"advisories"`
	}

	err = json.Unmarshal(body, &feed)
	if err != nil {
		return nil, fmt.Errorf("%w: advisory feed: %w", ErrVerify, err)
	}

	return feed.Advisories, nil
}

func (c *Client) deprecation(ctx context.Context, spec Spec) (string, error) {
	body, err := c.getStatic(ctx, "/v0/packages/"+spec.Owner+"/"+spec.Name)
	if errors.Is(err, ErrRefused) {
		return "", nil
	}

	if err != nil {
		return "", err
	}

	var note packageNote

	err = json.Unmarshal(body, &note)
	if err != nil {
		return "", fmt.Errorf("%w: package %s: %w", ErrVerify, spec.Full(), err)
	}

	if note.Deprecated == nil {
		return "", nil
	}

	text := "deprecated: " + note.Deprecated.Message
	if note.Deprecated.Successor != "" {
		text += " Use " + note.Deprecated.Successor + " instead."
	}

	return text, nil
}

func (c *Client) yankNote(ctx context.Context, spec Spec) (string, error) {
	body, err := c.getStatic(ctx, "/index/"+spec.Owner+"/"+spec.Name)
	if err != nil {
		return "", err
	}

	rows, err := parseIndex(body, spec)
	if err != nil {
		return "", err
	}

	for idx := range rows {
		if rows[idx].Vers != spec.Version || !rows[idx].Yanked {
			continue
		}

		if rows[idx].YankReason == "" {
			return "yanked", nil
		}

		return "yanked: " + rows[idx].YankReason, nil
	}

	return "", nil
}

func (c *Client) problems(ctx context.Context, spec Spec, feed []Advisory) ([]string, error) {
	var out []string

	yanked, err := c.yankNote(ctx, spec)
	if err != nil {
		return nil, err
	}

	deprecated, err := c.deprecation(ctx, spec)
	if err != nil {
		return nil, err
	}

	for _, line := range []string{yanked, deprecated} {
		if line != "" {
			out = append(out, line)
		}
	}

	for i := range feed {
		if feed[i].hits(spec.Full(), spec.Version) {
			out = append(out, feed[i].line())
		}
	}

	return out, nil
}

func (c *Client) Notices(ctx context.Context, name, version string) ([]string, error) {
	owner, pkg, _ := strings.Cut(name, "/")
	spec := Spec{Owner: owner, Name: pkg, Version: version}

	feed, feedErr := c.Advisories(ctx)
	if errors.Is(feedErr, ErrRefused) {
		feedErr = nil
	}

	out, err := c.problems(ctx, spec, feed)

	return out, errors.Join(feedErr, err)
}

type Finding struct {
	Name     string
	Version  string
	Problems []string
}

func (c *Client) Audit(ctx context.Context, file lock.File) ([]Finding, error) {
	feed, err := c.Advisories(ctx)
	if err != nil {
		return nil, err
	}

	var out []Finding

	for _, pkg := range file.Packages {
		owner, name, _ := strings.Cut(pkg.Name, "/")

		found, err := c.problems(ctx, Spec{Owner: owner, Name: name, Version: pkg.Version}, feed)
		if err != nil {
			return nil, err
		}

		if len(found) > 0 {
			out = append(out, Finding{Name: pkg.Name, Version: pkg.Version, Problems: found})
		}
	}

	return out, nil
}
