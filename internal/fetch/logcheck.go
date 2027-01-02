package fetch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rattlery/core/logcheck"
	"github.com/rattlery/core/witness"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/swap"
	"golang.org/x/mod/sumdb/tlog"
)

const (
	dirPerm      = swap.DirPerm
	filePerm     = swap.FilePerm
	kindPublic   = logcheck.KindPublish
	kindImport   = "import"
	importPrefix = "import:"

	cacheProofWait = 5 * time.Second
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
	Version string
	SHA256  string
	Spec    Spec
	Size    int64
	Index   int64
}

type sealed struct {
	body  []byte
	trust trust
}

type checkpoint struct {
	sealed              *sealed
	short               string
	logcheck.Checkpoint //nolint:embeddedstructfieldcheck // fieldalignment wants sealed first
	waiting             bool
}

const witnessedFile = "witnessed"

func (c *Client) checkpoint(
	ctx context.Context,
	dir string,
	policy *Policy,
) (checkpoint, error) {
	var none checkpoint

	trusted, err := c.trust(ctx)
	if err != nil {
		return none, err
	}

	body, err := c.getStatic(ctx, "/log/checkpoint")
	if err != nil {
		return none, err
	}

	point, err := openCheckpoint(body, &trusted, policy)
	if err == nil || errors.Is(err, witness.ErrUnmet) {
		c.sayWithoutPQ(body)
	}

	if !errors.Is(err, witness.ErrUnmet) {
		return point, err
	}

	best := none

	for _, saved := range c.witnessed(ctx, dir) {
		old, openErr := openCheckpoint(saved, &trusted, policy)
		if openErr == nil && old.Size > best.Size {
			best = old
		}
	}

	if best.Size == 0 {
		return none, err
	}

	best.waiting = true
	best.short = policy.short(body, &trusted)

	return best, nil
}

// witnessed returns the checkpoints that may carry the cosignatures the newest one lacks:
// the ones saved here and the last one the hub saw witnessed.
func (c *Client) witnessed(ctx context.Context, dir string) [][]byte {
	var paths []string

	if dir != "" {
		paths = append(paths, filepath.Join(dir, ".rtly", witnessedFile))
	}

	if c.StateDir != "" {
		paths = append(paths, filepath.Join(c.StateDir, witnessedFile))
	}

	var out [][]byte

	served, err := c.getStatic(ctx, "/log/checkpoint.witnessed")
	if err == nil {
		out = append(out, served)
	}

	for _, path := range paths {
		saved, readErr := os.ReadFile(path) //nolint:gosec // a fixed name under rtly's folders
		if readErr == nil {
			out = append(out, saved)
		}
	}

	return out
}

var saidWithoutPQ sync.Map //nolint:gochecknoglobals // once per hub in a run, over all clients

// sayWithoutPQ warns about a checkpoint with a valid classical signature only, which is accepted.
func (c *Client) sayWithoutPQ(body []byte) {
	if c.Warnings == nil || bytes.Contains(body, []byte("\n— rattlery.dev/log-hybrid ")) {
		return
	}

	if _, said := saidWithoutPQ.LoadOrStore(c.HubURL, true); !said {
		c.warnf("the hub's checkpoint has no post-quantum signature, so only its classical " +
			"signature was checked")
	}
}

// The user's, the project's and the root file's requirements all hold, so none can weaken another.
func openCheckpoint(body []byte, trusted *trust, policy *Policy) (checkpoint, error) {
	var (
		none   checkpoint
		failed error
	)

	own, err := policy.own(trusted.listed)
	if err != nil {
		return none, err
	}

	for _, keys := range trusted.hubs {
		point, err := logcheck.Open(body, keys, own)
		if policy.number > 0 && errors.Is(err, witness.ErrUnmet) {
			return none, policy.ownUnmet(policy.number)
		}

		if err == nil {
			_, err = logcheck.Open(body, keys, policy.project)
			if errors.Is(err, witness.ErrUnmet) {
				return none, policy.projectUnmet()
			}
		}

		if err == nil {
			_, err = logcheck.Open(body, keys, trusted.witnesses)
		}

		if err == nil {
			return checkpoint{
				Checkpoint: point,
				sealed:     &sealed{trust: *trusted, body: body},
				waiting:    false,
				short:      "",
			}, nil
		}

		failed = shortWitness(asVerify(err))
		if errors.Is(err, witness.ErrUnmet) {
			break
		}
	}

	return none, failed
}

func (c *Client) proof(
	ctx context.Context,
	index int64,
	point checkpoint,
) (tlog.RecordProof, error) {
	size := point.Size

	path := "/v0/log/proof/" + strconv.FormatInt(index, 10) + "?size=" + strconv.FormatInt(size, 10)

	body, err := c.getHub(ctx, path, maxSmall)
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
	same := (e.Kind == kindPublic || e.Kind == kindImport) && e.Name == want.Spec.SignedName() &&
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

	if c.Offline {
		return none, missingHere("offline, so the log's newest state was not asked for")
	}

	policy, err := LoadPolicy(dir)
	if err != nil {
		return none, policyProblem(err)
	}

	point, err := c.currentCheckpoint(ctx, dir, policy)
	if err != nil {
		return none, err
	}

	err = c.pin(ctx, dir, point)
	if err != nil {
		return none, err
	}

	if policy.active() || point.sealed.trust.witnesses.Active() {
		if dir != "" && ctx.Value(leaveProject{}) == nil {
			err = save(filepath.Join(dir, ".rtly", witnessedFile), point.sealed.body)
			if err != nil {
				c.warnf("cannot save the witnessed checkpoint: %v", err)
			}
		}

		c.saveState(witnessedFile, point.sealed.body)
	}

	return point, nil
}

// atLeast carries the log size that a run needs a checkpoint to have.
type atLeast struct{}

// currentCheckpoint asks past the mirror when its checkpoint is older than the run needs. Such a copy
// lags and is no sign of tampering. What the hub or the files host then sends is held to the pin.
func (c *Client) currentCheckpoint(
	ctx context.Context, dir string, policy *Policy,
) (checkpoint, error) {
	point, err := c.checkpoint(ctx, dir, policy)
	if err != nil || point.waiting || !c.memo.mirrorUsed.Load() ||
		point.Size >= neededSize(ctx, dir) {
		return point, err
	}

	newer, err := c.checkpoint(context.WithValue(ctx, filesOnly{}, true), dir, policy)
	if errors.Is(err, ErrNetwork) {
		return newer, Fail(ErrNetwork, "the mirror "+hub.Host(c.MirrorURL)+
			" is behind the log this project needs, and nothing sent a newer one: "+err.Error())
	}

	return newer, err
}

func neededSize(ctx context.Context, dir string) int64 {
	need, ok := ctx.Value(atLeast{}).(int64)
	if !ok {
		need = 0
	}

	if dir != "" {
		// pin reports a pin that cannot be read.
		pinned, err := readPinned(busyWait, filepath.Join(dir, ".rtly", checkpointFile))
		if err == nil {
			need = max(need, pinned.Size)
		}
	}

	return need
}

func (c *Client) CheckLog(ctx context.Context, dir string, want *Want) (Entry, error) {
	var none Entry

	point, err := c.covering(ctx, dir, want)
	if err != nil {
		return none, err
	}

	line, err := c.logLine(ctx, want.Index, point)
	if err != nil {
		return none, err
	}

	entry, err := parseEntry(line)
	if err != nil {
		return none, err
	}

	err = c.checkMove(ctx, want, entry.Name, point)
	if err != nil {
		return none, err
	}

	err = entry.check(want)
	if err != nil {
		return none, err
	}

	err = c.checkPublisher(ctx, dir, point, &entry, want)
	if err != nil {
		return none, err
	}

	return entry, nil
}

func OffLogText(row *lock.Package) string {
	return "the version, sha256 or index in the rtly.lock row of " + row.Name + "@" + row.Version +
		" does not match the signed log: run rtly lock"
}

// OffLog reports whether no log entry is the row, and the version the log has for the row's sha256.
func (c *Client) OffLog(ctx context.Context, dir string, row *lock.Package) (string, bool) {
	logged, off, _ := c.lookUp(ctx, dir, row) //nolint:errcheck // a row not read is not reported

	return logged, off
}

// AskLog is OffLog that writes nothing into the project and fails when the log was not read.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (c *Client) AskLog(
	ctx context.Context, dir string, row *lock.Package,
) (string, bool, error) {
	return c.lookUp(context.WithValue(ctx, leaveProject{}, true), dir, row)
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (c *Client) lookUp(
	ctx context.Context, dir string, row *lock.Package,
) (string, bool, error) {
	spec, hexSum, err := lockedSum(row)
	if err != nil {
		return "", false, nil //nolint:nilerr // a row without a sum names nothing to look up
	}

	want := &Want{Spec: spec, Version: row.Version, SHA256: hexSum, Size: -1, Index: row.Index}

	err = c.checkRow(ctx, dir, want)
	if !errors.Is(err, logcheck.ErrMismatch) && !errors.Is(err, ErrNotLogged) {
		return "", false, err
	}

	return c.loggedVersion(ctx, dir, want, row), true, nil
}

func (c *Client) loggedVersion(
	ctx context.Context, dir string, want *Want, row *lock.Package,
) string {
	point, err := c.covering(ctx, dir, want)
	if err != nil {
		return row.Version
	}

	line, err := c.logLine(ctx, row.Index, point)
	if err != nil {
		return row.Version
	}

	entry, err := parseEntry(line)
	if err != nil || entry.Name != want.Spec.SignedName() || normHex(entry.SHA256) != want.SHA256 {
		return row.Version
	}

	return entry.Version
}

func (c *Client) checkRow(ctx context.Context, dir string, want *Want) error {
	_, err := c.CheckLog(ctx, dir, want)
	if err == nil || want.Spec.Moved != 0 ||
		errors.Is(err, logcheck.ErrMismatch) || errors.Is(err, ErrNotLogged) {
		return err
	}

	published := want.Spec
	published.Version = ""

	newest, pickErr := c.pickRow(ctx, published)
	if pickErr != nil || newest.Moved == 0 {
		return err
	}

	want.Spec.Signed, want.Spec.Moved = newest.Signed, newest.Moved

	_, err = c.CheckLog(ctx, dir, want)

	return err
}

// covering pins a checkpoint that holds the entry and reads it anew when the remembered one is older.
func (c *Client) covering(ctx context.Context, dir string, want *Want) (checkpoint, error) {
	if c.Offline {
		point, err := c.savedPoint(dir, want.Index)
		if err != nil {
			return point, err
		}

		err = point.covers(want)

		return point, err
	}

	ctx = context.WithValue(ctx, atLeast{}, want.Index+1)

	point, err := c.pinnedCheckpoint(ctx, dir)
	if err != nil {
		return point, err
	}

	if c.Reuse && want.Index >= point.Size {
		c.memo.answers.Delete(c.hub("/log/checkpoint"))
		c.memo.answers.Delete(c.staticURL("/log/checkpoint"))
		c.memo.answers.Delete(c.mirrorURL("/log/checkpoint"))

		point, err = c.pinnedCheckpoint(ctx, dir)
		if err != nil {
			return point, err
		}
	}

	err = point.covers(want)

	return point, err
}

func (c *Client) logLine(ctx context.Context, index int64, point checkpoint) ([]byte, error) {
	if c.Offline {
		return c.savedLine(index)
	}

	return pastMirror(ctx, c, func(ctx context.Context) ([]byte, error) {
		return c.provenLine(ctx, index, point)
	})
}

// provenLine reads an entry and proves that the checkpoint holds it.
func (c *Client) provenLine(ctx context.Context, index int64, point checkpoint) ([]byte, error) {
	_, line, err := c.provenRecord(ctx, index, point)

	return line, err
}

//nolint:gocritic,revive // nonamedreturns forbids the names they ask for
func (c *Client) provenRecord(
	ctx context.Context, index int64, point checkpoint,
) ([]byte, []byte, error) {
	record, err := c.getStatic(ctx, "/log/entries/"+strconv.FormatInt(index, 10))
	if err != nil {
		return nil, nil, err
	}

	line, err := openRecord(record, index, point.sealed.trust.hubs)
	if err != nil {
		return nil, nil, asVerify(err)
	}

	proof, err := c.proof(ctx, index, point)
	if err != nil {
		return nil, nil, err
	}

	err = logcheck.CheckInclusion(point.Checkpoint, index, record, proof)
	if err != nil {
		return nil, nil, asVerify(err)
	}

	c.keepProof(index, logProof{Checkpoint: point.sealed.body, Record: record, Proof: proof})

	return record, line, nil
}

// savedLine checks an entry against the checkpoint it was proved in when last online.
func (c *Client) savedLine(index int64) ([]byte, error) {
	saved, err := c.savedProof(index)
	if err != nil {
		return nil, err
	}

	point, err := c.openSaved("", saved.Checkpoint)
	if err != nil {
		return nil, err
	}

	line, err := openRecord(saved.Record, index, point.sealed.trust.hubs)
	if err != nil {
		return nil, asVerify(err)
	}

	err = logcheck.CheckInclusion(point.Checkpoint, index, saved.Record, saved.Proof)
	if err != nil {
		return nil, asVerify(err)
	}

	return line, nil
}

func openRecord(record []byte, index int64, hubs []logcheck.Keys) ([]byte, error) {
	var (
		line []byte
		err  = logcheck.ErrNoKey
	)

	for _, keys := range hubs {
		line, err = keys.OpenRecord(record, index)
		if err == nil {
			break
		}
	}

	return line, err //nolint:wrapcheck // the caller wraps it
}

func (p *checkpoint) covers(want *Want) error {
	switch {
	case want.Index < p.Size:
		return nil
	case p.waiting:
		why := p.short
		if why == "" {
			why = "the witness has not signed the log up to it yet"
		}

		return unwitnessed{Fail(ErrNetwork, fmt.Sprintf(
			"%s@%s is waiting for witness: %s. Try again shortly.",
			want.Spec.Full(),
			want.Version,
			why,
		))}
	default:
		return fmt.Errorf("%w: log index %d %w", ErrVerify, want.Index, ErrNotLogged)
	}
}

func (c *Client) pin(ctx context.Context, dir string, point checkpoint) error {
	if dir != "" {
		err := c.pinAt(ctx, filepath.Join(dir, ".rtly", checkpointFile), point, busyWait)
		if err != nil {
			return err
		}
	}

	c.pinCache(ctx, point)

	return nil
}

// pinCache compares the log with what other projects on this PC saw. It never stops a run.
func (c *Client) pinCache(ctx context.Context, point checkpoint) {
	path := c.cachePin()
	if path == "" || hasFailed(path) {
		return
	}

	ctx, cancel := context.WithTimeout(context.WithValue(ctx, oneTry{}, true), cacheProofWait)
	defer cancel()

	err := c.pinAt(ctx, path, point, cacheWait)
	switch {
	case err == nil:
		return
	case errors.Is(err, ErrNetwork), errors.Is(err, ErrRefused):
		c.warnf("the hub gave no proof that its log continues the one other projects on this PC " +
			"saw, so that was not checked")
	case errors.Is(err, ErrVerify):
		c.warnf(
			"this PC has seen a newer log of the hub, or another one: %v (checked against %s)",
			err,
			path,
		)

		return
	case errors.Is(err, fs.ErrExist):
	default:
		c.warnf("cannot save the checkpoint in %s: %v", path, err)
	}

	markFailed(path)
}

func (c *Client) cachePin() string {
	if c.CacheDir == "" {
		return ""
	}

	return filepath.Join(c.CacheDir, "log", sumHex([]byte(strings.TrimRight(c.HubURL, "/"))))
}

func (c *Client) pinAt(
	ctx context.Context, path string, point checkpoint, wait time.Duration,
) error {
	for raced := false; ; raced = true {
		done, err := c.tryPin(ctx, path, point, raced, wait)
		if done || err != nil {
			return err
		}
	}
}

// tryPin reports false when another run moved the pin since it was read here.
func (c *Client) tryPin(
	ctx context.Context,
	path string,
	point checkpoint,
	raced bool,
	wait time.Duration,
) (bool, error) {
	seen, err := readWithin(wait, path)
	if err != nil {
		return false, fmt.Errorf("read checkpoint: %w", err)
	}

	old, err := parsePinned(seen)
	if err != nil && wait == busyWait {
		return false, err
	}

	// A checkpoint that is witnessed late, or overtaken by another run, must be part of the pinned log
	// and leaves the pin as it is.
	behind := (point.waiting || raced) && old.Size > point.Size

	first, next := old, point
	if behind {
		first, next = point, old
	}

	err = c.extends(ctx, first, next)
	if err != nil || c.keeps(ctx, path, behind || bytes.Equal(seen, point.Pin())) {
		return true, err
	}

	return saveIfSame(wait, path, seen, point.Pin())
}

func (c *Client) keeps(ctx context.Context, path string, current bool) bool {
	return current || ctx.Value(leaveProject{}) != nil && path != c.cachePin()
}

func (c *Client) extends(ctx context.Context, first, next checkpoint) error {
	return asVerify(
		logcheck.Extends(first.Checkpoint, next.Checkpoint, func() ([]tlog.Hash, error) {
			return c.consistencyHashes(ctx, first, next)
		}),
	)
}

func readPinned(wait time.Duration, path string) (checkpoint, error) {
	data, err := readWithin(wait, path)
	if err != nil {
		return checkpoint{}, fmt.Errorf("read checkpoint: %w", err)
	}

	return parsePinned(data)
}

func parsePinned(data []byte) (checkpoint, error) {
	var none checkpoint

	if data == nil {
		return none, nil
	}

	if len(bytes.TrimSpace(data)) == 0 {
		return none, fmt.Errorf("%w: the saved checkpoint is malformed", ErrVerify)
	}

	pinned, err := logcheck.ParsePin(data)
	if err != nil {
		return none, asVerify(err)
	}

	return checkpoint{Checkpoint: pinned, sealed: nil, waiting: false, short: ""}, nil
}

func (c *Client) consistencyHashes(
	ctx context.Context, old, point checkpoint,
) ([]tlog.Hash, error) {
	path := "/v0/log/consistency?old=" + strconv.FormatInt(old.Size, 10) +
		"&new=" + strconv.FormatInt(point.Size, 10)

	body, err := c.getHub(ctx, path, maxSmall)
	if errors.Is(err, ErrNetwork) {
		return pastMirror(ctx, c, func(ctx context.Context) (tlog.TreeProof, error) {
			return c.staticConsistency(ctx, old, point)
		})
	}

	if err != nil {
		return nil, err
	}

	return logcheck.DecodeHashes(body) //nolint:wrapcheck // the caller wraps it
}
