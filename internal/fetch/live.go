package fetch

import (
	"context"
	"errors"
	"fmt"

	"golang.org/x/mod/semver"
)

func (c *Client) LiveSHA256(ctx context.Context, spec Spec) (string, error) {
	body, err := c.getStatic(ctx, "/index/"+spec.Owner+"/"+spec.Name)
	if err != nil {
		return "", err
	}

	rows, err := parseIndex(body, spec)
	if err != nil {
		return "", err
	}

	for i := range rows {
		if rows[i].Vers == spec.Version {
			return rows[i].SHA256, nil
		}
	}

	return "", Fail(
		ErrRefused,
		fmt.Sprintf("%s@%s is not in the hub's index", spec.Full(), spec.Version),
	)
}

// Release is what the index says of one version: its digest, empty when it is not
// published, and the highest version that is not yanked.
type Release struct {
	SHA256, Newest string
	Yanked         bool
}

// NeverPublished tells that the hub itself answered 404, as JSON or as a page of the site.
func NeverPublished(err error) bool { return errors.As(err, new(lacking)) }

// NotOnHub reports that the hub does not have the package or the version asked for.
func NotOnHub(err error) bool { return NeverPublished(err) || errors.As(err, new(noVersionError)) }

type noVersionError struct{ error }

func (n noVersionError) Unwrap() error { return n.error }

// unanswered is a 404 of the files host after the hub failed.
type unanswered struct{ error }

func (u unanswered) Unwrap() error { return u.error }

// Released looks spec's version up in the index.
func (c *Client) Released(ctx context.Context, spec Spec) (Release, error) {
	var out Release

	body, err := c.getStatic(ctx, "/index/"+spec.Owner+"/"+spec.Name)
	if err != nil {
		return out, err
	}

	rows, err := parseIndex(body, spec)
	if err != nil {
		return out, err
	}

	for index := range rows {
		row := &rows[index]
		if row.Vers == spec.Version {
			out.SHA256, out.Yanked = row.SHA256, row.Yanked
		}

		if !row.Yanked && (out.Newest == "" || semver.Compare("v"+row.Vers, "v"+out.Newest) > 0) {
			out.Newest = row.Vers
		}
	}

	return out, nil
}
