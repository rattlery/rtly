package fetch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"

	"github.com/rattlery/rtly/internal/lock"
)

const (
	CacheEnv   = "RTLY_CACHE"
	VendorPath = "vendor/rtly"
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
func (c *Client) kept(url string) (string, []byte) {
	path := c.keptPath(url)
	if path == "" {
		return "", nil
	}

	data, err := readShared(path)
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
	if path == "" || etag == "" {
		return
	}

	err := save(path, append([]byte(etag+"\n"), body...))
	if err != nil {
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

	tmp, err := os.CreateTemp(dir, ".tmp-*")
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

	return spec, hexSum, nil
}

func (c *Client) Restore(dir string, pkg *lock.Package) error {
	spec, hexSum, err := lockedSum(pkg)
	if err != nil {
		return err
	}

	pinned, err := readPinned(filepath.Join(dir, ".rtly", "checkpoint"))
	if err != nil {
		return err
	}

	if pkg.Index >= pinned.Size {
		return Fail(ErrVerify, fmt.Sprintf(
			"%s@%s is not covered by the saved checkpoint: run rtly fetch once with the hub reachable",
			pkg.Name,
			pkg.Version,
		))
	}

	data := c.local(hexSum)
	if data == nil {
		return Fail(ErrNetwork, fmt.Sprintf(
			"%s@%s is in neither the cache nor %s: run rtly fetch without --offline",
			pkg.Name, pkg.Version, VendorPath,
		))
	}

	return unpack(
		data,
		filepath.Join(dir, ".rtly", "pkgs", spec.Owner, spec.Name, pkg.Version),
	)
}

func (c *Client) Vendor(ctx context.Context, dir string, pkg *lock.Package) error {
	_, hexSum, err := lockedSum(pkg)
	if err != nil {
		return err
	}

	data, err := c.download(ctx, hexSum, 0)
	if err != nil {
		return err
	}

	return store(filepath.Join(dir, VendorPath), hexSum, data)
}
