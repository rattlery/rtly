package fetch

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/logcheck"
	"github.com/rattlery/core/rootfile"
	"github.com/rattlery/core/witness"
)

const rootName = "root.json"

type trust struct {
	hubs      []logcheck.Keys
	checkers  []hybrid.PublicKey
	witnesses witness.Policy
}

func (c *Client) trust(ctx context.Context) (trust, error) {
	c.memo.root.Do(func() { c.memo.roots, c.memo.rootErr = c.readTrust(ctx) })

	return c.memo.roots, c.memo.rootErr
}

func (c *Client) readTrust(ctx context.Context) (trust, error) {
	builtin := trust{hubs: []logcheck.Keys{c.Keys}, checkers: nil, witnesses: witness.Policy{}}
	if len(c.RootKeys) == 0 {
		return builtin, nil
	}

	floor := c.floorRoot()

	data, fetchErr := c.get(ctx, c.staticURL("/"+rootName), maxSmall)
	if fetchErr != nil {
		if floor == nil {
			c.warnf("cannot fetch the root file, using the built-in keys")

			return builtin, nil
		}

		file, err := c.parseRoot(floor)
		if err != nil {
			return builtin, asVerify(err)
		}

		c.warnf("cannot fetch the root file, using version %d", file.Version)

		return trustOf(&file)
	}

	file, err := c.parseRoot(data)
	if err == nil && floor != nil {
		err = c.notBehind(&file, data, floor)
	}

	if err != nil {
		return builtin, fmt.Errorf("%w: the root file at %s was refused: %w",
			ErrVerify, c.FilesURL, err)
	}

	c.saveState(rootName, data)

	return trustOf(&file)
}

func (c *Client) notBehind(file *rootfile.Root, data, floorData []byte) error {
	floor, err := c.parseRoot(floorData)
	if err != nil {
		return err
	}

	err = file.NotOlder(floor.Version)
	if err != nil {
		return fmt.Errorf("root file: %w", err)
	}

	if file.Version == floor.Version && !bytes.Equal(data, floorData) {
		return fmt.Errorf("%w: it differs from the version %d already seen",
			rootfile.ErrInvalid, floor.Version)
	}

	return nil
}

func (c *Client) parseRoot(data []byte) (rootfile.Root, error) {
	file, err := rootfile.Parse(data, c.RootKeys)
	if err != nil {
		return file, fmt.Errorf("root file: %w", err)
	}

	if file.Origin != logcheck.Origin {
		return file, fmt.Errorf("%w: it is for another log", rootfile.ErrInvalid)
	}

	return file, nil
}

// localTrust is the trust at hand without the network, for offline runs.
func (c *Client) localTrust() (trust, error) {
	builtin := trust{hubs: []logcheck.Keys{c.Keys}, checkers: nil, witnesses: witness.Policy{}}

	floor := c.floorRoot()
	if len(c.RootKeys) == 0 || floor == nil {
		return builtin, nil
	}

	file, err := c.parseRoot(floor)
	if err != nil {
		return builtin, asVerify(err)
	}

	return trustOf(&file)
}

// floorRoot is the newest root file at hand, the one built in or the one saved, and nil if neither parses.
func (c *Client) floorRoot() []byte {
	var (
		saved, newest []byte
		version       int64
	)

	if c.StateDir != "" {
		saved, _ = readShared(filepath.Join(c.StateDir, rootName)) //nolint:errcheck // none yet
	}

	for _, data := range [][]byte{c.RootFloor, saved} {
		file, err := c.parseRoot(data)
		if err == nil && file.Version > version {
			newest, version = data, file.Version
		}
	}

	return newest
}

// A state folder that cannot be written costs the memory of this run, not the run.
func (c *Client) saveState(name string, data []byte) {
	if c.StateDir == "" {
		return
	}

	err := save(filepath.Join(c.StateDir, name), data)
	if err != nil {
		c.memo.warned.Do(func() { c.warnf("cannot save to %s: %v", c.StateDir, err) })
	}
}

func trustOf(file *rootfile.Root) (trust, error) {
	out := trust{hubs: nil, checkers: file.Recheck, witnesses: file.Witnesses}

	for _, old := range file.Retired {
		keys, err := logcheck.NewKeys(old.Key)
		if err != nil {
			return out, asVerify(err)
		}

		keys.Below = old.Below
		out.hubs = append(out.hubs, keys)
	}

	for _, key := range file.Hub {
		keys, err := logcheck.NewKeys(key)
		if err != nil {
			return out, asVerify(err)
		}

		out.hubs = append(out.hubs, keys)
	}

	return out, nil
}
