package fetch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/core/recheck"
)

const (
	statusRechecked = "rechecked"
	maxClaims       = 4 << 20
)

//nolint:tagliatelle // the log entry format is snake_case
type loggedRecheck struct {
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

func sumHex(data []byte) string {
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:])
}

// VerifiedClaims returns the claims of a fetched version, read from the exact file whose hash the
// signed log holds.
func (c *Client) VerifiedClaims(
	ctx context.Context, dir string, spec Spec, got *Result,
) ([]claims.Property, error) {
	entry, err := c.CheckLog(ctx, dir, &Want{
		Spec: spec, Version: spec.Version, SHA256: normHex(got.SHA256), Size: -1, Index: got.Index,
	})
	if err != nil {
		return nil, err
	}

	want := normHex(entry.ClaimsSHA256)
	if want == "" {
		return nil, Fail(ErrRefused, fmt.Sprintf(
			"the log holds no claims hash for %s@%s, so its claims cannot be checked against the log",
			spec.Full(),
			spec.Version,
		))
	}

	raw, err := c.get(ctx, c.archiveURL(want), maxClaims)
	if errors.As(err, new(absent)) {
		return nil, Fail(ErrRefused, fmt.Sprintf(
			"the hub has no claims file for %s@%s, so its claims cannot be checked against the log",
			spec.Full(), spec.Version,
		))
	}

	if err != nil {
		return nil, err
	}

	if sumHex(raw) != want {
		return nil, fmt.Errorf("%w: the claims do not match the hash in the log", ErrVerify)
	}

	var file claims.Claims

	err = json.Unmarshal(raw, &file)
	if err != nil {
		return nil, fmt.Errorf("%w: the claims file is malformed: %w", ErrVerify, err)
	}

	return file.Properties, nil
}

// Recheck returns the verdict Rattlery logged for a version, or nil when the hub has none yet. The
// line is trusted only because its hash is in the signed log.
func (c *Client) Recheck(
	ctx context.Context, dir string, spec Spec, sum string,
) (*recheck.Verdict, error) {
	path := "/v0/packages/" + spec.Owner + "/" + spec.Name + "/" + spec.Version

	body, err := c.get(ctx, c.hub(path), maxSmall)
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
		Spec: spec, Version: spec.Version, SHA256: sum, Size: -1, Index: reply.Recheck.LogIndex,
	})
	if err != nil {
		return nil, err
	}

	logged, err := parseRecheck(line, spec, sum)
	if err != nil {
		return nil, err
	}

	raw, err := c.get(ctx, c.hub(path+"/recheck"), recheck.MaxLine)
	if errors.As(err, new(absent)) {
		return nil, nil //nolint:nilnil // the hub serves no verdict line yet
	}

	if err != nil {
		return nil, err
	}

	if sumHex(raw) != normHex(logged.VerdictSHA256) {
		return nil, fmt.Errorf("%w: the verdict does not match the hash in the log", ErrVerify)
	}

	return parseVerdict(raw, spec, sum)
}

func parseVerdict(raw []byte, spec Spec, sum string) (*recheck.Verdict, error) {
	verdict, err := recheck.ParseVerdict(bytes.TrimSuffix(raw, []byte("\n")))
	if err != nil {
		return nil, fmt.Errorf("%w: the verdict is malformed: %w", ErrVerify, err)
	}

	if verdict.Name != spec.Full() || verdict.Version != spec.Version ||
		normHex(verdict.SHA256) != sum {
		return nil, fmt.Errorf(
			"%w: the verdict is not for %s@%s", ErrVerify, spec.Full(), spec.Version,
		)
	}

	return &verdict, nil
}

func parseRecheck(line []byte, spec Spec, sum string) (*loggedRecheck, error) {
	var logged loggedRecheck

	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()

	err := dec.Decode(&logged)
	if err != nil || dec.More() {
		return nil, fmt.Errorf("%w: the logged re-check is not in the expected form", ErrVerify)
	}

	if logged.Kind != "recheck" || logged.Name != spec.Full() || logged.Version != spec.Version ||
		normHex(logged.SHA256) != sum {
		return nil, fmt.Errorf(
			"%w: the logged re-check is not for %s@%s", ErrVerify, spec.Full(), spec.Version,
		)
	}

	return &logged, nil
}
