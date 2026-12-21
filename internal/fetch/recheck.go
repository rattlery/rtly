package fetch

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
)

const statusRechecked = "rechecked"

//nolint:tagliatelle // the log entry format is snake_case
type LoggedRecheck struct {
	Kind          string `json:"kind"`
	Name          string `json:"name"`
	Version       string `json:"version"`
	SHA256        string `json:"sha256"`
	Checker       string `json:"checker"`
	Result        string `json:"result"`
	CompilerHash  string `json:"compiler_hash"`
	ToolchainHash string `json:"toolchain_hash"`
	VerdictSHA256 string `json:"verdict_sha256"`
	Time          string `json:"time"`
	Proved        int    `json:"proved"`
	Total         int    `json:"total"`
	Differs       int    `json:"differs"`
}

type recheckStatus struct {
	Status   string `json:"status"`
	LogIndex int64  `json:"log_index"` //nolint:tagliatelle // the hub's contract is snake_case
}

// Recheck returns the re-check result the hub logged for a version, checked against the signed log,
// or nil when the hub has none yet.
func (c *Client) Recheck(
	ctx context.Context, dir string, spec Spec, sha256 string,
) (*LoggedRecheck, error) {
	body, err := c.get(
		ctx, c.hub("/v0/packages/"+spec.Owner+"/"+spec.Name+"/"+spec.Version), maxSmall,
	)
	if err != nil {
		return nil, err
	}

	var reply struct {
		Recheck *recheckStatus `json:"recheck"`
	}

	err = json.Unmarshal(body, &reply)
	if err != nil {
		return nil, fmt.Errorf(
			"%w: re-check of %s@%s: %w", ErrVerify, spec.Full(), spec.Version, err,
		)
	}

	if reply.Recheck == nil || reply.Recheck.Status != statusRechecked {
		return nil, nil //nolint:nilnil // no result yet is not an error
	}

	line, err := c.logLine(ctx, dir, &Want{
		Spec: spec, Version: spec.Version, SHA256: sha256, Size: -1, Index: reply.Recheck.LogIndex,
	})
	if err != nil {
		return nil, err
	}

	return parseRecheck(line, spec, sha256)
}

func parseRecheck(line []byte, spec Spec, sha256 string) (*LoggedRecheck, error) {
	var logged LoggedRecheck

	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()

	err := dec.Decode(&logged)
	if err != nil || dec.More() {
		return nil, fmt.Errorf("%w: the logged re-check is not in the expected form", ErrVerify)
	}

	if logged.Kind != "recheck" || logged.Name != spec.Full() || logged.Version != spec.Version ||
		normHex(logged.SHA256) != sha256 {
		return nil, fmt.Errorf(
			"%w: the logged re-check is not for %s@%s", ErrVerify, spec.Full(), spec.Version,
		)
	}

	return &logged, nil
}
