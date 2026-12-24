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

	"github.com/rattlery/rtly/internal/lock"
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
	if !c.Reuse || c.CacheDir == "" {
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
	path := c.keptPath(url)
	if path == "" {
		return "", nil
	}

	data, err := readWithin(cacheWait, path)
	if err != nil {
		return "", nil
	}

	etag, body, found := bytes.Cut(data, []byte("\n"))
	if !found {
		return "", nil
	}

	return string(etag), body
}

func (c *Client) keep(url, etag string, body []byte) {
	path := c.keptPath(url)
	if path == "" || etag == "" || hasFailed(c.CacheDir) {
		return
	}

	err := saveWithin(cacheWait, path, append([]byte(etag+"\n"), body...))
	if err != nil {
		markFailed(c.CacheDir)
		c.memo.warned.Do(func() { c.warnf("cannot save to %s: %v", c.CacheDir, err) })
	}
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

func (c *Client) Restore(dir string, pkg *lock.Package) error {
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

	err = pkgdir.Unlink(dir, spec.Owner, spec.Name, pkg.Version)
	if err != nil {
		return err //nolint:wrapcheck // worded by pkgdir
	}

	err = unpack(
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

	if !c.Offline {
		// A clone that never fetched has no checkpoint yet: checking the log saves one.
		_, err = c.CheckLog(ctx, dir, &Want{
			Spec:    spec,
			Version: pkg.Version,
			SHA256:  hexSum,
			Size:    int64(len(data)),
			Index:   pkg.Index,
		})
		if err != nil {
			return err
		}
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
