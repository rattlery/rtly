package fetch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/recheck"
)

const (
	resultMatch  = "match"
	shownProved  = "proved"
	UnsignedWait = 2 * time.Second
	UnsignedNote = "by an older check without a signature, which min_tier does not count"
)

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
	Tier     string      `json:"tier"`
}

type logPointer struct {
	Index int64 `json:"log_index"` //nolint:tagliatelle // the hub fixes this name
}

// The hub only says where the re-check entry is and whether a dispute stands, which can only lower a tier.
func (c *Client) rechecked(ctx context.Context, dir string, want *Want) (bool, error) {
	listed, err := c.recheckListed(ctx, want)
	if err != nil || listed.Recheck == nil {
		return false, err
	}

	proven, err := c.proven(ctx, dir, want, listed.Recheck.Index)

	// The hub's word only adds this warning.
	if proven && listed.Tier != "" && listed.Tier != shownProved {
		c.warnf("%s@%s: every listed claim was proved again, but rattlery.dev shows this version "+
			"as Partial. It was added. https://rattlery.dev/packages/%s",
			want.Spec.Full(), want.Version, want.Spec.Full())
	}

	return proven, err
}

// recheckListed is the page's row for the version, with no Recheck when there is none that counts.
func (c *Client) recheckListed(ctx context.Context, want *Want) (recheckPointer, error) {
	var none recheckPointer

	body, err := c.getPage(ctx, "/v0/packages/"+want.Spec.Owner+"/"+want.Spec.Name)
	if errors.Is(err, ErrRefused) {
		return none, nil
	}

	if err != nil {
		return none, err
	}

	var pointers recheckPointers

	err = json.Unmarshal(body, &pointers)
	if err != nil {
		return none, fmt.Errorf("%w: package %s: %w", ErrVerify, want.Spec.Full(), err)
	}

	for _, ver := range pointers.Versions {
		if ver.Version != want.Version {
			continue
		}

		if ver.Recheck == nil || ver.Recheck.Index <= 0 || ver.Disputed != "" {
			return none, nil
		}

		return ver, nil
	}

	return none, nil
}

// ProvedByRecheck names the properties that the checker's signed verdict proves, none without one.
func (c *Client) ProvedByRecheck(
	ctx context.Context, dir string, spec Spec, got *Result,
) (map[string]bool, error) {
	spec.Signed = got.Signed
	want := &Want{
		Spec: spec, Version: spec.Version, SHA256: normHex(got.SHA256), Size: -1, Index: got.Index,
	}

	none := map[string]bool{}

	listed, err := c.recheckListed(ctx, want)
	if err != nil || listed.Recheck == nil {
		return none, err
	}

	logged, err := c.loggedMatch(ctx, dir, want, listed.Recheck.Index)
	if err != nil || !logged {
		return none, err
	}

	verdict, counts, err := c.checkerVerdict(ctx, want)
	if errors.Is(err, ErrRefused) {
		return none, nil
	}

	if err != nil || !counts {
		return none, err
	}

	return provedNames(verdict.Properties), nil
}

// provedNames keeps a name that several properties share only when all of them are proved.
func provedNames(props []recheck.Property) map[string]bool {
	out := map[string]bool{}

	for _, prop := range props {
		before, seen := out[prop.Name]
		out[prop.Name] = prop.Proved && (before || !seen)
	}

	return out
}

func (c *Client) checkerVerdict(ctx context.Context, want *Want) (recheck.Verdict, bool, error) {
	var none recheck.Verdict

	body, err := c.getPage(ctx, signedPath(want.Spec.Owner+"/"+want.Spec.Name, want.Version))
	if err != nil {
		return none, false, err
	}

	c.keepNeeded(signedPath(want.Spec.Owner+"/"+want.Spec.Name, want.Version), body)

	trusted, err := c.trust(ctx)
	if err != nil {
		return none, false, err
	}

	line, envelope, _ := strings.Cut(strings.TrimSuffix(string(body), "\n"), "\n")
	verdict, matched := verdictOf([]byte(line), want)

	return verdict, matched && signedBy(trusted.checkers, []byte(line), []byte(envelope)), nil
}

func (c *Client) proven(ctx context.Context, dir string, want *Want, index int64) (bool, error) {
	logged, err := c.loggedMatch(ctx, dir, want, index)
	if err != nil || !logged {
		return false, err
	}

	return c.signedVerdict(ctx, want)
}

func (c *Client) loggedMatch(
	ctx context.Context,
	dir string,
	want *Want,
	index int64,
) (bool, error) {
	point, err := c.covering(ctx, dir, &Want{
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

	sameArchive := rec.Name == want.Spec.SignedName() && rec.Version == want.Version &&
		normHex(rec.SHA256) == want.SHA256

	return sameArchive && rec.Kind == recheck.KindVerdict && rec.Result == resultMatch &&
		rec.Total > 0, nil
}

func signedPath(name, version string) string {
	return "/v0/packages/" + name + "/" + version + "/recheck/signed"
}

// Unsigned asks once, since the answer only adds a note.
func (c *Client) Unsigned(ctx context.Context, name, version string) bool {
	ctx, cancel := context.WithTimeout(context.WithValue(ctx, oneTry{}, true), UnsignedWait)
	defer cancel()

	_, err := c.getPage(ctx, signedPath(name, version))

	return errors.Is(err, ErrRefused)
}

// The log entry is signed by the hub, so only the checker's own signature shows the re-check happened.
func (c *Client) signedVerdict(ctx context.Context, want *Want) (bool, error) {
	unmet := Fail(ErrRefused, fmt.Sprintf(
		"%s@%s does not meet re-checked: the hub gave no verdict signed by the checker that proves this archive. "+
			"Wait for the re-check, or lower min_tier in rtly.toml.",
		want.Spec.Full(),
		want.Version,
	))

	verdict, counts, err := c.checkerVerdict(ctx, want)
	if errors.Is(err, ErrRefused) {
		c.warnf("%s@%s was re-checked but has no signed verdict, so it counts as not re-checked",
			want.Spec.Full(), want.Version)

		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf(
			"%s@%s needs the checker's signed verdict to count as re-checked, and it could not be read: %w",
			want.Spec.Full(),
			want.Version,
			err,
		)
	}

	if !counts {
		return false, unmet
	}

	if !recheck.AllProved(verdict.Properties) {
		return false, Fail(ErrRefused, fmt.Sprintf(
			"%s@%s does not meet re-checked: %s. Lower min_tier in rtly.toml to install it.",
			want.Spec.Full(), want.Version, partlyProved,
		))
	}

	return true, nil
}

func signedBy(keys []hybrid.PublicKey, line, envelope []byte) bool {
	_, err := hybrid.Open(func(id string) (hybrid.PublicKey, bool) {
		at := slices.IndexFunc(keys, func(key hybrid.PublicKey) bool { return key.ID() == id })
		if at < 0 {
			return hybrid.PublicKey{}, false
		}

		return keys[at], true
	}, hybrid.ContextStatement, line, envelope)

	return err == nil
}

// verdictOf reads a verdict and says whether it counts for this archive.
func verdictOf(line []byte, want *Want) (recheck.Verdict, bool) {
	verdict, err := recheck.ParseVerdict(line)

	return verdict, err == nil && verdict.Name == want.Spec.SignedName() &&
		verdict.Version == want.Version &&
		normHex(verdict.SHA256) == want.SHA256 &&
		verdict.Method >= recheck.Method &&
		len(verdict.Properties) > 0
}
