package fetch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/rattlery/core/logcheck"
	"github.com/rattlery/core/witness"
	"golang.org/x/mod/sumdb/tlog"
)

const (
	dirPerm      = 0o750
	filePerm     = 0o600
	kindPublic   = logcheck.KindPublish
	kindImport   = "import"
	importPrefix = "import:"
)

type verifyError struct{ err error }

func (e verifyError) Error() string {
	return ErrVerify.Error() + ": " + strings.TrimPrefix(
		e.err.Error(),
		logcheck.ErrInvalid.Error()+": ",
	)
}

func (e verifyError) Unwrap() []error { return []error{ErrVerify, e.err} }

func asVerify(err error) error {
	if err == nil || errors.Is(err, ErrVerify) || !errors.Is(err, logcheck.ErrInvalid) &&
		!errors.Is(err, logcheck.ErrNoKey) {
		return err
	}

	return verifyError{err: err}
}

func shortWitness(err error) error {
	if !errors.Is(err, witness.ErrUnmet) {
		return err
	}

	return fmt.Errorf(
		"%w; witnesses lag the hub by a few seconds after a publish, so try again shortly", err,
	)
}

type Publisher struct {
	GitHub string `json:"github,omitempty"`
	CI     string `json:"ci,omitempty"`
	Ref    string `json:"ref,omitempty"`
	SHA    string `json:"sha,omitempty"`
	Import string `json:"import,omitempty"`
}

type Entry struct {
	Publisher Publisher `json:"publisher"`

	Kind         string `json:"kind"`
	Name         string `json:"name"`
	Version      string `json:"version"`
	SHA256       string `json:"sha256"`
	ClaimsSHA256 string `json:"claims_sha256"` //nolint:tagliatelle // the log entry format fixes this name
	Time         string `json:"time"`
	PublisherKey string `json:"publisher_key,omitempty"` //nolint:tagliatelle // the log entry format fixes this name
	PublisherSig string `json:"publisher_sig,omitempty"` //nolint:tagliatelle // the log entry format fixes this name
	Size         int64  `json:"size"`
}

func (p *Publisher) UnmarshalJSON(data []byte) error {
	var text string

	if json.Unmarshal(data, &text) == nil {
		*p = Publisher{GitHub: "", CI: "", Ref: "", SHA: "", Import: text}

		return nil
	}

	type plain Publisher

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	var out plain

	err := dec.Decode(&out)
	if err != nil {
		return fmt.Errorf("publisher: %w", err)
	}

	*p = Publisher(out)

	return nil
}

func (p Publisher) String() string {
	switch {
	case p.Import != "":
		return p.Import
	case p.GitHub != "":
		return "github:" + p.GitHub
	default:
		return p.CI
	}
}

func (e *Entry) Imported() bool {
	return e.Kind == kindImport || strings.HasPrefix(e.Publisher.String(), importPrefix) ||
		strings.HasPrefix(e.Publisher.GitHub, importPrefix)
}

type Want struct {
	Spec    Spec
	Version string
	SHA256  string
	Size    int64
	Index   int64
}

type checkpoint struct {
	body                []byte
	logcheck.Checkpoint //nolint:embeddedstructfieldcheck // fieldalignment wants body first
	waiting             bool
}

const witnessedFile = "witnessed"

func (c *Client) checkpoint(
	ctx context.Context,
	dir string,
	policy witness.Policy,
) (checkpoint, error) {
	var none checkpoint

	body, err := c.getStatic(ctx, "/log/checkpoint")
	if err != nil {
		return none, err
	}

	point, err := c.openCheckpoint(body, policy)
	if !errors.Is(err, witness.ErrUnmet) || dir == "" {
		return point, err
	}

	saved, readErr := os.ReadFile( //nolint:gosec // the path is inside the project folder
		filepath.Join(dir, ".rtly", witnessedFile),
	)
	if readErr != nil {
		return none, err
	}

	point, openErr := c.openCheckpoint(saved, policy)
	if openErr != nil {
		return none, err
	}

	point.waiting = true

	return point, nil
}

func (c *Client) openCheckpoint(body []byte, policy witness.Policy) (checkpoint, error) {
	var none checkpoint

	point, err := logcheck.Open(body, c.Keys, policy)
	if err != nil {
		return none, shortWitness(asVerify(err))
	}

	return checkpoint{Checkpoint: point, body: body, waiting: false}, nil
}

func (c *Client) proof(
	ctx context.Context,
	index int64,
	point checkpoint,
) (tlog.RecordProof, error) {
	size := point.Size

	url := c.hub(
		"/v0/log/proof/" + strconv.FormatInt(index, 10) + "?size=" + strconv.FormatInt(size, 10),
	)

	body, err := c.get(ctx, url, maxSmall)
	if errors.Is(err, ErrNetwork) {
		return c.staticProof(ctx, index, point)
	}

	if err != nil {
		return nil, err
	}

	hashes, err := logcheck.DecodeHashes(body)
	if err != nil {
		return nil, asVerify(err)
	}

	return tlog.RecordProof(hashes), nil
}

func parseEntry(line []byte) (Entry, error) {
	var entry Entry

	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()

	err := dec.Decode(&entry)
	if err != nil {
		return entry, fmt.Errorf("%w: entry is not in the expected form: %w", ErrVerify, err)
	}

	if dec.More() {
		return entry, fmt.Errorf("%w: entry has trailing data", ErrVerify)
	}

	return entry, nil
}

func (e *Entry) check(want *Want) error {
	same := (e.Kind == kindPublic || e.Kind == kindImport) && e.Name == want.Spec.Full() &&
		e.Version == want.Version &&
		normHex(e.SHA256) == want.SHA256 &&
		(want.Size < 0 || e.Size == want.Size)
	if !same {
		return fmt.Errorf(
			"%w: %w: %s@%s",
			ErrVerify,
			logcheck.ErrMismatch,
			want.Spec.Full(),
			want.Version,
		)
	}

	return nil
}

func (c *Client) pinnedCheckpoint(ctx context.Context, dir string) (checkpoint, error) {
	var none checkpoint

	policy, err := LoadPolicy(dir)
	if err != nil {
		return none, fmt.Errorf("%w: %w", ErrVerify, err)
	}

	point, err := c.checkpoint(ctx, dir, policy)
	if err != nil {
		return none, err
	}

	err = c.pin(ctx, dir, point)
	if err != nil {
		return none, err
	}

	if policy.Active() && !point.waiting {
		err = saveWitnessed(dir, point.body)
		if err != nil {
			return none, err
		}
	}

	return point, nil
}

func (c *Client) logLine(ctx context.Context, dir string, want *Want) ([]byte, error) {
	point, err := c.pinnedCheckpoint(ctx, dir)
	if err != nil {
		return nil, err
	}

	err = point.covers(want)
	if err != nil {
		return nil, err
	}

	return c.lineAt(ctx, point, want.Index)
}

func (c *Client) lineAt(ctx context.Context, point checkpoint, index int64) ([]byte, error) {
	record, err := c.getStatic(ctx, "/log/entries/"+strconv.FormatInt(index, 10))
	if err != nil {
		return nil, err
	}

	line, err := logcheck.OpenRecord(record, c.Keys.Hybrid)
	if err != nil {
		return nil, asVerify(err)
	}

	proof, err := c.proof(ctx, index, point)
	if err != nil {
		return nil, err
	}

	err = logcheck.CheckInclusion(point.Checkpoint, index, record, proof)
	if err != nil {
		return nil, asVerify(err)
	}

	return line, nil
}

func (c *Client) CheckLog(ctx context.Context, dir string, want *Want) (Entry, error) {
	var none Entry

	line, err := c.logLine(ctx, dir, want)
	if err != nil {
		return none, err
	}

	entry, err := parseEntry(line)
	if err != nil {
		return none, err
	}

	err = entry.check(want)
	if err != nil {
		return none, err
	}

	err = c.checkPublisher(ctx, &entry, want)
	if err != nil {
		return none, err
	}

	return entry, nil
}

func (p checkpoint) covers(want *Want) error {
	switch {
	case want.Index < p.Size:
		return nil
	case p.waiting:
		return Fail(ErrNetwork, fmt.Sprintf(
			"%s@%s is waiting for witness: the witness has not signed the log up to it yet. Try again shortly.",
			want.Spec.Full(),
			want.Version,
		))
	default:
		return fmt.Errorf("%w: log index %d is beyond the checkpoint", ErrVerify, want.Index)
	}
}

func saveWitnessed(dir string, body []byte) error {
	if dir == "" {
		return nil
	}

	path := filepath.Join(dir, ".rtly", witnessedFile)

	err := os.MkdirAll(filepath.Dir(path), dirPerm)
	if err != nil {
		return fmt.Errorf("make .rtly: %w", err)
	}

	err = os.WriteFile(path, body, filePerm)
	if err != nil {
		return fmt.Errorf("save witnessed checkpoint: %w", err)
	}

	return nil
}

func (c *Client) pin(ctx context.Context, dir string, point checkpoint) error {
	if dir == "" {
		return nil
	}

	path := filepath.Join(dir, ".rtly", "checkpoint")

	old, err := readPinned(path)
	if err != nil {
		return err
	}

	err = logcheck.Extends(old.Checkpoint, point.Checkpoint, func() ([]tlog.Hash, error) {
		return c.consistencyHashes(ctx, old, point)
	})
	if err != nil {
		return asVerify(err)
	}

	err = os.MkdirAll(filepath.Dir(path), dirPerm)
	if err != nil {
		return fmt.Errorf("make .rtly: %w", err)
	}

	err = os.WriteFile(path, point.Pin(), filePerm)
	if err != nil {
		return fmt.Errorf("save checkpoint: %w", err)
	}

	return nil
}

func readPinned(path string) (checkpoint, error) {
	var none checkpoint

	data, err := os.ReadFile(path) //nolint:gosec // the path is inside the project folder
	if errors.Is(err, os.ErrNotExist) {
		return none, nil
	}

	if err != nil {
		return none, fmt.Errorf("read checkpoint: %w", err)
	}

	if len(bytes.TrimSpace(data)) == 0 {
		return none, fmt.Errorf("%w: the saved checkpoint is malformed", ErrVerify)
	}

	pinned, err := logcheck.ParsePin(data)
	if err != nil {
		return none, asVerify(err)
	}

	return checkpoint{Checkpoint: pinned, body: nil, waiting: false}, nil
}

func (c *Client) consistencyHashes(
	ctx context.Context, old, point checkpoint,
) ([]tlog.Hash, error) {
	url := c.hub("/v0/log/consistency?old=" + strconv.FormatInt(old.Size, 10) +
		"&new=" + strconv.FormatInt(point.Size, 10))

	body, err := c.get(ctx, url, maxSmall)
	if errors.Is(err, ErrNetwork) {
		proof, staticErr := c.staticConsistency(ctx, old, point)

		return proof, staticErr
	}

	if err != nil {
		return nil, err
	}

	return logcheck.DecodeHashes(body) //nolint:wrapcheck // the caller wraps it
}
