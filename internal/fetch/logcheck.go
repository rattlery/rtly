package fetch

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/rattlery/core/hybrid"
	"golang.org/x/mod/sumdb/note"
	"golang.org/x/mod/sumdb/tlog"
)

const (
	dirPerm   = 0o750
	filePerm  = 0o600
	logOrigin = "rattlery.dev/log"

	hybridName      = "rattlery.dev/log-hybrid"
	hybridSigPrefix = "— "
	hybridIDHex     = 8
	maxProof        = 64
	pinLines        = 2
	headLines       = 3
	rootLine        = 2
	sizeLine        = 1
	kindPublic      = "publish"
)

var errMismatch = errors.New("the log entry does not match the package")

type Publisher struct {
	GitHub string `json:"github,omitempty"`
	CI     string `json:"ci,omitempty"`
	Ref    string `json:"ref,omitempty"`
	SHA    string `json:"sha,omitempty"`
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

type Want struct {
	Spec    Spec
	Version string
	SHA256  string
	Size    int64
	Index   int64
}

type checkpoint struct {
	root tlog.Hash
	size int64
}

func (c *Client) checkpoint(ctx context.Context, policy Policy) (checkpoint, error) {
	var none checkpoint

	body, err := c.get(ctx, c.hub("/log/checkpoint"), maxSmall)
	if err != nil {
		return none, err
	}

	signed, err := note.Open(body, note.VerifierList(c.Keys.Note))
	if err != nil {
		return none, fmt.Errorf("%w: checkpoint signature: %w", ErrVerify, err)
	}

	err = c.checkHybrid(body, signed.Text)
	if err != nil {
		return none, err
	}

	err = policy.check(body, signed.Text)
	if err != nil {
		return none, err
	}

	lines := strings.Split(signed.Text, "\n")
	if len(lines) < headLines || lines[0] != logOrigin {
		return none, fmt.Errorf("%w: checkpoint is for another log", ErrVerify)
	}

	size, err := strconv.ParseInt(lines[sizeLine], 10, 64)
	if err != nil || size < 1 {
		return none, fmt.Errorf("%w: checkpoint size", ErrVerify)
	}

	root, err := decodeHash(lines[rootLine])
	if err != nil {
		return none, err
	}

	return checkpoint{root: root, size: size}, nil
}

func (c *Client) checkHybrid(body []byte, text string) error {
	cut := bytes.LastIndex(body, []byte("\n\n"))
	if cut < 0 || string(body[:cut+1]) != text {
		return fmt.Errorf("%w: checkpoint is malformed", ErrVerify)
	}

	idPrefix, err := hex.DecodeString(c.Keys.Hybrid.ID()[:hybridIDHex])
	if err != nil {
		return fmt.Errorf("%w: hybrid key id: %w", ErrVerify, err)
	}

	want := hybridSigPrefix + hybridName + " "
	present := false

	for line := range strings.SplitSeq(string(body[cut+2:]), "\n") {
		encoded, found := strings.CutPrefix(line, want)
		if !found {
			continue
		}

		present = true

		if c.hybridLineOK(encoded, idPrefix, text) {
			return nil
		}
	}

	if present {
		return fmt.Errorf("%w: the hybrid checkpoint signature is invalid", ErrVerify)
	}

	return nil
}

func (c *Client) hybridLineOK(encoded string, idPrefix []byte, text string) bool {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) < len(idPrefix) || !bytes.Equal(raw[:len(idPrefix)], idPrefix) {
		return false
	}

	return hybrid.Verify(
		c.Keys.Hybrid, hybrid.ContextCheckpoint, []byte(text), raw[len(idPrefix):],
	) == nil
}

func decodeHash(text string) (tlog.Hash, error) {
	var out tlog.Hash

	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil || len(raw) != len(out) {
		return out, fmt.Errorf("%w: a log hash is not valid", ErrVerify)
	}

	copy(out[:], raw)

	return out, nil
}

func decodeHashes(body []byte) ([]tlog.Hash, error) {
	text := strings.TrimSpace(string(body))
	lines := strings.Split(text, "\n")

	if strings.HasPrefix(text, "{") {
		var reply struct {
			Proof []string `json:"proof"`
		}

		err := json.Unmarshal([]byte(text), &reply)
		if err != nil {
			return nil, fmt.Errorf("%w: the proof is not valid JSON: %w", ErrVerify, err)
		}

		lines = reply.Proof
	}

	var out []tlog.Hash

	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}

		hash, err := decodeHash(line)
		if err != nil {
			return nil, err
		}

		out = append(out, hash)
		if len(out) > maxProof {
			return nil, fmt.Errorf("%w: the proof is too long", ErrVerify)
		}
	}

	return out, nil
}

func (c *Client) proof(ctx context.Context, index, size int64) (tlog.RecordProof, error) {
	url := c.hub(
		"/v0/log/proof/" + strconv.FormatInt(index, 10) + "?size=" + strconv.FormatInt(size, 10),
	)

	body, err := c.get(ctx, url, maxSmall)
	if err != nil {
		return nil, err
	}

	hashes, err := decodeHashes(body)
	if err != nil {
		return nil, err
	}

	return tlog.RecordProof(hashes), nil
}

func (c *Client) openRecord(record []byte) ([]byte, error) {
	line, envelope, found := bytes.Cut(record, []byte("\n"))
	if !found {
		return nil, fmt.Errorf("%w: the log record has no signature", ErrVerify)
	}

	keys := func(id string) (hybrid.PublicKey, bool) {
		if id == c.Keys.Hybrid.ID() {
			return c.Keys.Hybrid, true
		}

		return hybrid.PublicKey{}, false
	}

	_, err := hybrid.Open(keys, hybrid.ContextStatement, line, bytes.TrimSpace(envelope))
	if err != nil {
		return nil, fmt.Errorf("%w: entry signature: %w", ErrVerify, err)
	}

	return line, nil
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
	same := e.Kind == kindPublic && e.Name == want.Spec.Full() && e.Version == want.Version &&
		normHex(e.SHA256) == want.SHA256 && (want.Size < 0 || e.Size == want.Size)
	if !same {
		return fmt.Errorf("%w: %w: %s@%s", ErrVerify, errMismatch, want.Spec.Full(), want.Version)
	}

	return nil
}

func (c *Client) pinnedCheckpoint(ctx context.Context, dir string) (checkpoint, error) {
	var none checkpoint

	policy, err := LoadPolicy(dir)
	if err != nil {
		return none, fmt.Errorf("%w: %w", ErrVerify, err)
	}

	point, err := c.checkpoint(ctx, policy)
	if err != nil {
		return none, err
	}

	err = c.pin(ctx, dir, point)
	if err != nil {
		return none, err
	}

	return point, nil
}

func (c *Client) CheckLog(ctx context.Context, dir string, want *Want) (Entry, error) {
	var none Entry

	point, err := c.pinnedCheckpoint(ctx, dir)
	if err != nil {
		return none, err
	}

	if want.Index >= point.size {
		return none, fmt.Errorf("%w: log index %d is beyond the checkpoint", ErrVerify, want.Index)
	}

	record, err := c.get(ctx, c.hub("/log/entries/"+strconv.FormatInt(want.Index, 10)), maxSmall)
	if err != nil {
		return none, err
	}

	line, err := c.openRecord(record)
	if err != nil {
		return none, err
	}

	proof, err := c.proof(ctx, want.Index, point.size)
	if err != nil {
		return none, err
	}

	err = tlog.CheckRecord(proof, point.size, point.root, want.Index, tlog.RecordHash(record))
	if err != nil {
		return none, fmt.Errorf("%w: inclusion proof: %w", ErrVerify, err)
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

func (c *Client) pin(ctx context.Context, dir string, point checkpoint) error {
	if dir == "" {
		return nil
	}

	path := filepath.Join(dir, ".rtly", "checkpoint")

	old, err := readPinned(path)
	if err != nil {
		return err
	}

	err = c.extends(ctx, old, point)
	if err != nil {
		return err
	}

	err = os.MkdirAll(filepath.Dir(path), dirPerm)
	if err != nil {
		return fmt.Errorf("make .rtly: %w", err)
	}

	text := fmt.Sprintf("%d\n%s\n", point.size, base64.StdEncoding.EncodeToString(point.root[:]))

	err = os.WriteFile(path, []byte(text), filePerm)
	if err != nil {
		return fmt.Errorf("save checkpoint: %w", err)
	}

	return nil
}

func (c *Client) extends(ctx context.Context, old, point checkpoint) error {
	switch {
	case old.size == 0:
		return nil
	case point.size < old.size:
		return fmt.Errorf(
			"%w: the log shrank from %d to %d records",
			ErrVerify,
			old.size,
			point.size,
		)
	case point.size == old.size && point.root != old.root:
		return fmt.Errorf("%w: the log has a different root at size %d", ErrVerify, point.size)
	case point.size > old.size:
		return c.consistent(ctx, old, point)
	default:
		return nil
	}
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

	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != pinLines {
		return none, fmt.Errorf("%w: the saved checkpoint is malformed", ErrVerify)
	}

	size, err := strconv.ParseInt(lines[0], 10, 64)
	if err != nil || size < 1 {
		return none, fmt.Errorf("%w: the saved checkpoint is malformed", ErrVerify)
	}

	root, err := decodeHash(lines[1])
	if err != nil {
		return none, err
	}

	return checkpoint{root: root, size: size}, nil
}

func (c *Client) consistent(ctx context.Context, old, point checkpoint) error {
	url := c.hub("/v0/log/consistency?old=" + strconv.FormatInt(old.size, 10) +
		"&new=" + strconv.FormatInt(point.size, 10))

	body, err := c.get(ctx, url, maxSmall)
	if err != nil {
		return err
	}

	hashes, err := decodeHashes(body)
	if err != nil {
		return err
	}

	err = tlog.CheckTree(tlog.TreeProof(hashes), point.size, point.root, old.size, old.root)
	if err != nil {
		return fmt.Errorf(
			"%w: the log is not an extension of the one seen before: %w",
			ErrVerify,
			err,
		)
	}

	return nil
}
