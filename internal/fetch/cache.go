package fetch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/ownerkey"
	"github.com/rattlery/rtly/internal/pkgdir"
	"github.com/rattlery/rtly/internal/swap"
)

const (
	CacheEnv   = "RTLY_CACHE"
	VendorPath = "vendor/rtly"

	checkpointFile = "checkpoint"
)

func DefaultCacheDir() string {
	dir := os.Getenv(CacheEnv)
	if dir != "" {
		return dir
	}

	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}

	return filepath.Join(base, "rtly", "archives")
}

// Holds reports whether the archive is in the cache or in vendor/rtly.
func (c *Client) Holds(hexSum string) bool { return c.local(hexSum) != nil }

func (c *Client) local(hexSum string) []byte {
	for _, dir := range []string{c.CacheDir, c.VendorDir} {
		if dir == "" {
			continue
		}

		data, err := os.ReadFile( //nolint:gosec // the name is a checked hex digest
			filepath.Join(dir, hexSum),
		)
		if err != nil || len(data) > MaxArchive {
			continue
		}

		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) == hexSum {
			return data
		}
	}

	return nil
}

func (c *Client) keptPath(url string) string {
	if c.CacheDir == "" {
		return ""
	}

	return filepath.Join(c.CacheDir, "http", sumHex([]byte(url)))
}

// kept returns the ETag and the body saved for url, both empty when there are none.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (c *Client) kept(
	url string,
) (string, []byte) {
	if !c.Reuse {
		return "", nil
	}

	etag, body, found := c.copyOf(url)
	if !found {
		return "", nil
	}

	return etag, body
}

// copyOf reads what an earlier run saved of url.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (c *Client) copyOf(url string) (string, []byte, bool) {
	path := c.keptPath(url)
	if path == "" {
		return "", nil, false
	}

	data, err := readWithin(cacheWait, path)
	if err != nil {
		return "", nil, false
	}

	etag, body, found := bytes.Cut(data, []byte("\n"))

	return string(etag), body, found
}

// saved answers an offline run with the copy an earlier run got.
func (c *Client) saved(url string, limit int64) ([]byte, error) {
	_, body, found := c.copyOf(url)
	if !found {
		return nil, missingHere("offline, and no earlier run saved %s", url)
	}

	if int64(len(body)) > limit {
		return nil, tooLarge(url, limit)
	}

	c.sayAsOf(url)

	return body, nil
}

// SavedAt is when the page of a package was last saved, which dates what an offline run knows.
func (c *Client) SavedAt(name string) (time.Time, bool) {
	info, err := os.Stat(c.keptPath(c.hub("/v0/packages/" + name)))
	if err != nil {
		return time.Time{}, false
	}

	return info.ModTime(), true
}

// sayAsOf dates the saved yanks and warnings, which may be out of date.
func (c *Client) sayAsOf(url string) {
	what := strings.TrimPrefix(url, strings.TrimRight(c.HubURL, "/"))

	name, index := strings.CutPrefix(what, "/index/")

	switch {
	case index:
	case strings.HasPrefix(what, "/v0/search"):
		name = "this search"
	default:
		var page bool

		name, page = strings.CutPrefix(what, "/v0/packages/")

		_, _, err := manifest.ParseName(name)
		if !page || err != nil {
			return
		}
	}

	info, err := os.Stat(c.keptPath(url))
	if err != nil {
		return
	}

	line := fmt.Sprintf("offline, what is known of %s dates from %s",
		name, info.ModTime().Format("2006-01-02 15:04"))

	if _, said := c.memo.leftOut.LoadOrStore(line, true); !said {
		c.warnf("%s", line)
	}
}

func (c *Client) keep(url, etag string, body []byte) {
	path := c.keptPath(url)
	if path == "" || hasFailed(c.CacheDir) {
		return
	}

	err := saveWithin(cacheWait, path, append([]byte(etag+"\n"), body...))
	if err != nil {
		markFailed(c.CacheDir)
		c.memo.warned.Do(func() { c.warnf("cannot save to %s: %v", c.CacheDir, err) })
	}
}

func (c *Client) keepNeeded(path string, body []byte) {
	if c.Offline {
		return
	}

	url := c.hub(path)
	if _, have, found := c.copyOf(url); !found || !bytes.Equal(have, body) {
		c.keep(url, "", body)

		return
	}

	// The file's time is the date an offline run states.
	now := time.Now()
	_ = os.Chtimes(c.keptPath(url), now, now) //nolint:errcheck // only the stated date
}

func store(dir, hexSum string, data []byte) error {
	if dir == "" {
		return nil
	}

	err := os.MkdirAll(dir, dirPerm)
	if err != nil {
		return fmt.Errorf("make %s: %w", dir, err)
	}

	tmp, err := swap.Temp(dir, ".tmp-", swap.FilePerm)
	if err != nil {
		return fmt.Errorf("write %s: %w", dir, err)
	}

	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()

	if writeErr != nil || closeErr != nil {
		_ = os.Remove(tmp.Name()) //nolint:errcheck // best-effort cleanup

		return fmt.Errorf("write %s: %w", dir, firstErr(writeErr, closeErr))
	}

	err = os.Rename(tmp.Name(), filepath.Join(dir, hexSum))
	if err != nil {
		_ = os.Remove(tmp.Name()) //nolint:errcheck // best-effort cleanup

		return fmt.Errorf("write %s: %w", dir, err)
	}

	return nil
}

func firstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}

	return nil
}

func lockedSum(pkg *lock.Package) (Spec, string, error) {
	spec, err := ParseSpec(pkg.Name + "@" + pkg.Version)
	if err != nil {
		return Spec{}, "", fmt.Errorf("%w: rtly.lock row %s: %w", ErrVerify, pkg.Name, err)
	}

	hexSum := normHex(pkg.SHA256)
	if !hexRE.MatchString(hexSum) {
		return Spec{}, "", Fail(
			ErrVerify,
			fmt.Sprintf("rtly.lock row %s@%s has no valid sha256", pkg.Name, pkg.Version),
		)
	}

	spec.Signed = pkg.Signed

	return spec, hexSum, nil
}

func (c *Client) Restore(ctx context.Context, dir string, pkg *lock.Package) error {
	spec, hexSum, err := lockedSum(pkg)
	if err != nil {
		return err
	}

	covered, err := c.covered(dir, pkg.Index)
	if err != nil {
		return err
	}

	data := c.local(hexSum)
	if data == nil {
		return Fail(ErrNetwork, fmt.Sprintf(
			"%s@%s is in neither the cache nor %s: run rtly fetch without --offline",
			pkg.Name, pkg.Version, VendorPath,
		))
	}

	err = c.restoredKeys(ctx, dir, spec, hexSum, pkg)
	if err != nil {
		return err
	}

	err = pkgdir.Unlink(dir, spec.Owner, spec.Name, pkg.Version)
	if err != nil {
		return err //nolint:wrapcheck // worded by pkgdir
	}

	err = Unpack(
		data,
		filepath.Join(dir, ".rtly", "pkgs", spec.Owner, spec.Name, pkg.Version),
	)
	if err != nil {
		return err
	}

	IgnoreInstalled(dir)

	if !covered {
		c.warnf("no saved checkpoint covers %s@%s, so only its sha256 in rtly.lock was checked, "+
			"not the log, its signature or witnesses", pkg.Name, pkg.Version)
	}

	return nil
}

// unpinned stands for the checkpoint an offline run does not pin.
var unpinned checkpoint //nolint:gochecknoglobals // a zero value that nothing writes

// restoredKeys applies the saved key rules to a locked row whose entry an earlier run proved.
func (c *Client) restoredKeys(
	ctx context.Context, dir string, spec Spec, hexSum string, pkg *lock.Package,
) error {
	want := &Want{Spec: spec, Version: pkg.Version, SHA256: hexSum, Size: -1, Index: pkg.Index}

	line, err := c.savedLine(pkg.Index)
	if err == nil {
		var entry Entry

		entry, err = parseEntry(line)
		if err == nil && entry.check(want) == nil {
			keyID, _ := ownerkey.KeyID(entry.PublisherKey) //nolint:errcheck // unsigned has none
			listed, owner := c.judge(ctx, dir, unpinned, &entry, want, keyID)

			// Once more, for an owner that the read has only now saved as having no list.
			if keyID != "" {
				c.noteSigns(spec.Owner)
			}

			return c.refuseListed(&listed, owner, &entry, want, keyID)
		}
	}

	c.ownerRules(ctx, dir, unpinned, spec.Owner, 0)

	return nil
}

// Cached reports whether an offline run finds every package, installed under dir or as an
// archive. With no dir only archives count.
func (c *Client) Cached(dir string, pkgs []lock.Package) bool {
	for _, pkg := range pkgs {
		spec, hexSum, err := lockedSum(&pkg)
		if err != nil {
			return false
		}

		folder := filepath.Join(dir, ".rtly", "pkgs", spec.Owner, spec.Name, pkg.Version)

		_, statErr := os.Stat(folder)
		if (dir == "" || statErr != nil) && c.local(hexSum) == nil {
			return false
		}
	}

	return true
}

// covered reports whether a checkpoint saved in the project, the cache or vendor/rtly holds the entry.
func (c *Client) covered(dir string, index int64) (bool, error) {
	pinned, err := readPinned(busyWait, filepath.Join(dir, ".rtly", checkpointFile))
	if err != nil || index < pinned.Size {
		return err == nil, err
	}

	if path := c.cachePin(); path != "" {
		pinned, err = readPinned(cacheWait, path)
		if err == nil && index < pinned.Size {
			return true, nil
		}
	}

	point, err := c.vendored(dir)

	return err == nil && index < point.Size, err
}

func (c *Client) Vendor(ctx context.Context, dir string, pkg *lock.Package) error {
	spec, hexSum, err := lockedSum(pkg)
	if err != nil {
		return err
	}

	data, err := c.download(ctx, hexSum, 0)
	if err != nil {
		return err
	}

	// A clone that never fetched has no checkpoint yet: checking the log saves one.
	_, err = c.CheckLog(ctx, dir, &Want{
		Spec:    spec,
		Version: pkg.Version,
		SHA256:  hexSum,
		Size:    int64(len(data)),
		Index:   pkg.Index,
	})

	switch {
	case c.Offline && errors.Is(err, ErrNotSaved):
		c.NotCheckedf(
			"log proofs and signatures",
			"the log proof and signatures of %s@%s (%v)",
			pkg.Name,
			pkg.Version,
			err,
		)
	case err != nil:
		return err
	default:
	}

	return store(filepath.Join(dir, VendorPath), hexSum, data)
}

// vendored opens the checkpoint committed beside the vendored archives, with the signature
// and witness checks of one served by the hub. No file is an empty checkpoint.
func (c *Client) vendored(dir string) (checkpoint, error) {
	var none checkpoint

	body, err := readShared(filepath.Join(dir, VendorPath, checkpointFile))
	if err != nil || body == nil {
		return none, err
	}

	return c.openSaved(dir, body)
}

func (c *Client) openSaved(dir string, body []byte) (checkpoint, error) {
	var none checkpoint

	policy, err := LoadPolicy(dir)
	if err != nil {
		return none, policyProblem(err)
	}

	trusted, err := c.localTrust()
	if err != nil {
		return none, err
	}

	return openCheckpoint(body, &trusted, policy)
}

// VendorCheckpoint saves the signed checkpoint beside the vendored archives, for offline fetch.
// An unreachable hub is a warning, since the archives are vendored all the same.
func (c *Client) VendorCheckpoint(ctx context.Context, dir string, pkgs []lock.Package) error {
	point, body, err := c.checkpointToVendor(ctx, dir)
	if errors.Is(err, ErrNetwork) {
		c.warnf(
			"no checkpoint saved in %s, so offline fetch on a new clone will fail: %v",
			VendorPath,
			err,
		)

		return nil
	}

	if err != nil {
		return err
	}

	kept, keptErr := c.vendored(dir)
	if keptErr != nil || kept.Size <= point.Size {
		err = save(filepath.Join(dir, VendorPath, checkpointFile), body)
		if err != nil {
			return err
		}

		kept = point
	}

	for _, pkg := range pkgs {
		if pkg.Index >= kept.Size {
			c.warnf(
				"%s@%s is not covered by the checkpoint in %s yet: run rtly vendor again shortly",
				pkg.Name,
				pkg.Version,
				VendorPath,
			)
		}
	}

	return nil
}

func (c *Client) checkpointToVendor(ctx context.Context, dir string) (checkpoint, []byte, error) {
	var none checkpoint

	if !c.Offline {
		point, err := c.pinnedCheckpoint(ctx, dir)
		if err != nil {
			return none, nil, err
		}

		return point, point.sealed.body, nil
	}

	body, err := readShared(filepath.Join(dir, ".rtly", witnessedFile))
	if err != nil {
		return none, nil, err
	}

	if body == nil {
		return none, nil, Fail(
			ErrNetwork,
			"none is saved here: run rtly vendor with the hub reachable",
		)
	}

	point, err := c.openSaved(dir, body)

	return point, body, err
}
