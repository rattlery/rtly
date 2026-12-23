package fetch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/core/recheck"
	"golang.org/x/sync/errgroup"
)

const (
	walkers = 16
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

func sumHex(data []byte) string {
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:])
}

func (c *Client) VerifiedClaims(
	ctx context.Context, dir string, spec Spec, got *Result,
) (claims.Claims, error) {
	var none claims.Claims

	spec.Signed = got.Signed

	entry, err := c.CheckLog(ctx, dir, &Want{
		Spec: spec, Version: spec.Version, SHA256: normHex(got.SHA256), Size: -1, Index: got.Index,
	})
	if err != nil {
		return none, err
	}

	want := normHex(entry.ClaimsSHA256)
	if want == "" {
		return none, Fail(ErrRefused, fmt.Sprintf(
			"the log holds no claims hash for %s@%s, so its claims cannot be checked against the log",
			spec.Full(),
			spec.Version,
		))
	}

	raw, err := c.get(ctx, c.archiveURL(want), maxClaims)
	if errors.As(err, new(absent)) {
		return none, Fail(ErrRefused, fmt.Sprintf(
			"the hub has no claims file for %s@%s, so its claims cannot be checked against the log",
			spec.Full(), spec.Version,
		))
	}

	if err != nil {
		return none, err
	}

	if sumHex(raw) != want {
		return none, fmt.Errorf("%w: the claims do not match the hash in the log", ErrVerify)
	}

	var file claims.Claims

	err = json.Unmarshal(raw, &file)
	if err != nil {
		return none, fmt.Errorf("%w: the claims file is malformed: %w", ErrVerify, err)
	}

	return file, nil
}

func (c *Client) Recheck(
	ctx context.Context, dir string, spec Spec, got *Result,
) (*recheck.Verdict, error) {
	spec.Signed = got.Signed
	sum := normHex(got.SHA256)

	point, err := c.pinnedCheckpoint(ctx, dir)
	if err != nil {
		return nil, err
	}

	newest, err := c.newestRecheck(ctx, spec, sum, got.Index+1, point)
	if err != nil {
		return nil, err
	}

	if newest == nil {
		return nil, nil //nolint:nilnil // the log holds no re-check yet
	}

	logged, err := parseRecheck(newest, spec, sum)
	if err != nil {
		return nil, err
	}

	return c.loggedVerdict(ctx, spec, sum, logged)
}

// newestRecheck checks every later line, so the hub cannot hide a re-check.
func (c *Client) newestRecheck(
	ctx context.Context, spec Spec, sum string, first int64, point checkpoint,
) ([]byte, error) {
	found := make([][]byte, max(0, point.Size-first))
	group, walk := errgroup.WithContext(ctx)
	group.SetLimit(walkers)

	for offset := range found {
		group.Go(func() error {
			line, err := c.logLine(walk, first+int64(offset), point)
			if err == nil && isRecheckOf(line, spec, sum) {
				found[offset] = line
			}

			return err
		})
	}

	err := group.Wait()
	if err != nil {
		return nil, err //nolint:wrapcheck // logLine words its own errors
	}

	for _, line := range slices.Backward(found) {
		if line != nil {
			return line, nil
		}
	}

	return nil, nil
}

func isRecheckOf(line []byte, spec Spec, sum string) bool {
	var head struct {
		Kind    string `json:"kind"`
		Name    string `json:"name"`
		Version string `json:"version"`
		SHA256  string `json:"sha256"`
	}

	err := json.Unmarshal(line, &head)

	return err == nil && head.Kind == "recheck" && head.Name == spec.SignedName() &&
		head.Version == spec.Version && normHex(head.SHA256) == sum
}

func (c *Client) loggedVerdict(
	ctx context.Context, spec Spec, sum string, logged *loggedRecheck,
) (*recheck.Verdict, error) {
	path := "/v0/packages/" + spec.Owner + "/" + spec.Name + "/" + spec.Version + "/recheck"

	raw, err := c.get(ctx, c.hub(path), recheck.MaxLine)
	if errors.As(err, new(absent)) {
		return nil, fmt.Errorf(
			"%w: the log holds a re-check of %s@%s but the hub serves no verdict for it",
			ErrVerify, spec.Full(), spec.Version,
		)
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

	if verdict.Name != spec.SignedName() || verdict.Version != spec.Version ||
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

	if logged.Kind != "recheck" || logged.Name != spec.SignedName() ||
		logged.Version != spec.Version ||
		normHex(logged.SHA256) != sum {
		return nil, fmt.Errorf(
			"%w: the logged re-check is not for %s@%s", ErrVerify, spec.Full(), spec.Version,
		)
	}

	return &logged, nil
}
