package fetch

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/lock"
	"golang.org/x/mod/sumdb/tlog"
)

// ErrNotSaved says that a check or a read needs something no earlier online run has saved here.
var ErrNotSaved = errors.New("not saved here")

type notSavedError struct{ error }

func (n notSavedError) Unwrap() error { return n.error }

func (notSavedError) Is(target error) bool { return target == ErrNotSaved }

func missingHere(format string, args ...any) error {
	return notSavedError{Fail(ErrNetwork, fmt.Sprintf(format, args...))}
}

func damaged(what, run string) error {
	return Fail(ErrVerify, what+" is damaged. Once online, run: "+run)
}

// NotCheckedf says, once, what an offline run had to leave out. kind names the check for a summary.
func (c *Client) NotCheckedf(kind, format string, args ...any) {
	line := fmt.Sprintf(format, args...)

	c.memo.missed.Add(1)

	if _, said := c.memo.leftOut.LoadOrStore(line, kind); !said && !c.SumsUp {
		c.warnf("offline, not checked: %s", line)
	}
}

// Kinds lists the sorts of check left out so far.
func (c *Client) Kinds() []string {
	var out []string

	c.memo.leftOut.Range(func(_, kind any) bool {
		// The lines only said once are kept here too, without a kind.
		if name, ok := kind.(string); ok {
			out = append(out, name)
		}

		return true
	})
	slices.Sort(out)

	return slices.Compact(out)
}

// LeftOut counts the checks left out so far.
func (c *Client) LeftOut() int64 { return c.memo.missed.Load() }

type logProof struct {
	Checkpoint []byte           `json:"checkpoint"`
	Record     []byte           `json:"record"`
	Proof      tlog.RecordProof `json:"proof"`
}

func (c *Client) proofPath(index int64) string {
	if c.CacheDir == "" {
		return ""
	}

	return filepath.Join(c.CacheDir, "proof",
		sumHex([]byte(strings.TrimRight(c.HubURL, "/"))), strconv.FormatInt(index, 10))
}

// A proof that cannot be saved costs a later offline run its check, which that run says.
func (c *Client) keepProof(index int64, proof logProof) {
	path := c.proofPath(index)
	if path == "" || hasFailed(c.CacheDir) {
		return
	}

	data, err := json.Marshal(proof)
	if err == nil {
		err = saveWithin(cacheWait, path, data)
	}

	if err != nil {
		markFailed(c.CacheDir)
		c.memo.warned.Do(func() { c.warnf("cannot save to %s: %v", c.CacheDir, err) })
	}
}

func (c *Client) savedProof(index int64) (logProof, error) {
	var out logProof

	none := missingHere("no log proof of entry %d is saved here", index)

	path := c.proofPath(index)
	if path == "" {
		return out, none
	}

	data, err := readWithin(cacheWait, path)
	if err != nil || data == nil {
		return out, none
	}

	err = json.Unmarshal(data, &out)
	if err != nil {
		return out, damaged("the saved log proof "+path, "rtly verify")
	}

	return out, nil
}

// savedPoint opens the checkpoint saved with the entry's proof. The log only grows, so it stays
// valid after longer ones were seen, but one of the same size with another root contradicts it.
func (c *Client) savedPoint(dir string, index int64) (checkpoint, error) {
	var none checkpoint

	proof, err := c.savedProof(index)
	if err != nil {
		return none, err
	}

	point, err := c.openSaved(dir, proof.Checkpoint)
	if err != nil {
		return none, err
	}

	return point, c.agrees(dir, point)
}

// agrees fails a saved proof that contradicts a checkpoint seen before.
func (c *Client) agrees(dir string, point checkpoint) error {
	pins := []string{c.cachePin()}
	if dir != "" {
		pins = append(pins, filepath.Join(dir, ".rtly", checkpointFile))
	}

	for _, path := range pins {
		if path == "" {
			continue
		}

		seen, err := readPinned(busyWait, path)
		if errors.Is(err, ErrVerify) && path == c.cachePin() {
			return damaged("the saved checkpoint "+path, "rtly verify")
		}

		if err != nil {
			return err
		}

		if seen.Size == point.Size && seen.Root != point.Root {
			return Fail(ErrVerify,
				"the saved log proof and the checkpoint in "+path+" are of different logs")
		}
	}

	return nil
}

// onDisk keeps the versions whose archive is at hand, which are all an offline run can take.
func (c *Client) onDisk(rows []indexRow, spec Spec) ([]indexRow, error) {
	if !c.Offline {
		return rows, nil
	}

	rows = slices.DeleteFunc(rows, func(row indexRow) bool {
		return c.local(row.SHA256) == nil || spec.Version != "" && row.Vers != spec.Version
	})
	if len(rows) == 0 {
		return nil, notCached("the files of", spec)
	}

	return rows, nil
}

// keepInstalled puts the archive of a package installed in dir back into the cache.
func (c *Client) keepInstalled(dir string, spec Spec) {
	file, err := lock.Read(dir)
	if err != nil {
		return
	}

	for _, pkg := range file.Packages {
		locked, hexSum, err := lockedSum(&pkg)
		if err != nil || locked.Full() != spec.Full() || c.local(hexSum) != nil {
			continue
		}

		folder := filepath.Join(dir, ".rtly", "pkgs", locked.Owner, locked.Name, pkg.Version)
		if data := Repacked(folder, hexSum); data != nil {
			_ = store(c.CacheDir, hexSum, data) //nolint:errcheck // onDisk then says it is missing
		}
	}
}

const versionList = "the version list of"

func notCached(what string, spec Spec) error {
	text := spec.Full()
	if spec.Version != "" {
		text += "@" + spec.Version
	}

	return missingHere(
		"not in the local cache: %s %s. Once online, run: rtly add %s",
		what,
		text,
		text,
	)
}
