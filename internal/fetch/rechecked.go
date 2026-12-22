package fetch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/rattlery/core/recheck"
)

const resultMatch = "match"

type recheckRecord struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Result  string `json:"result"`
	Total   int    `json:"total"`
}

type recheckPointers struct {
	Versions []recheckPointer `json:"versions"`
}

type recheckPointer struct {
	Recheck  *logPointer `json:"recheck"`
	Version  string      `json:"version"`
	Disputed string      `json:"disputed"`
}

type logPointer struct {
	Index int64 `json:"log_index"` //nolint:tagliatelle // the hub fixes this name
}

// The hub only says where the re-check entry is and whether a dispute stands, which can only lower a tier.
func (c *Client) rechecked(ctx context.Context, dir string, want *Want) (bool, error) {
	body, err := c.getStatic(ctx, "/v0/packages/"+want.Spec.Owner+"/"+want.Spec.Name)
	if errors.Is(err, ErrRefused) {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	var pointers recheckPointers

	err = json.Unmarshal(body, &pointers)
	if err != nil {
		return false, fmt.Errorf("%w: package %s: %w", ErrVerify, want.Spec.Full(), err)
	}

	for _, ver := range pointers.Versions {
		if ver.Version != want.Version {
			continue
		}

		if ver.Recheck == nil || ver.Recheck.Index <= 0 || ver.Disputed != "" {
			return false, nil
		}

		return c.loggedMatch(ctx, dir, want, ver.Recheck.Index)
	}

	return false, nil
}

func (c *Client) loggedMatch(
	ctx context.Context,
	dir string,
	want *Want,
	index int64,
) (bool, error) {
	point, err := c.pinnedCheckpoint(ctx, dir)
	if err != nil {
		return false, err
	}

	err = point.covers(&Want{
		Spec: want.Spec, Version: want.Version, SHA256: want.SHA256, Size: want.Size, Index: index,
	})
	if err != nil {
		return false, err
	}

	line, err := c.logLine(ctx, index, point)
	if err != nil {
		return false, err
	}

	var rec recheckRecord

	err = json.Unmarshal(line, &rec)
	if err != nil {
		return false, fmt.Errorf("%w: re-check entry: %w", ErrVerify, err)
	}

	sameArchive := rec.Name == want.Spec.Full() && rec.Version == want.Version &&
		normHex(rec.SHA256) == want.SHA256

	return sameArchive && rec.Kind == recheck.KindVerdict && rec.Result == resultMatch &&
		rec.Total > 0, nil
}
