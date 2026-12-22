package fetch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/rattlery/core/logcheck"
	"github.com/rattlery/core/rootfile"
	"github.com/rattlery/core/witness"
)

const rootName = "root.json"

type trust struct {
	hubs      []logcheck.Keys
	witnesses witness.Policy
}

func (c *Client) trust(ctx context.Context) (trust, error) {
	builtin := trust{hubs: []logcheck.Keys{c.Keys}, witnesses: witness.Policy{}}
	if len(c.RootKeys) == 0 {
		return builtin, nil
	}

	saved := c.savedRoot()

	data, fetchErr := c.get(ctx, c.staticURL("/"+rootName), maxSmall)
	if fetchErr != nil {
		if saved == nil {
			return builtin, nil
		}

		return trustOf(saved)
	}

	file, err := c.parseRoot(data)
	if err == nil && saved != nil {
		err = file.NotOlder(saved.Version)
	}

	if err != nil {
		return builtin, fmt.Errorf("%w: the root file at %s was refused: %w",
			ErrVerify, c.FilesURL, err)
	}

	err = c.saveState(rootName, data)
	if err != nil {
		return builtin, err
	}

	return trustOf(&file)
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

func (c *Client) savedRoot() *rootfile.Root {
	if c.StateDir == "" {
		return nil
	}

	data, err := os.ReadFile(filepath.Join(c.StateDir, rootName))
	if err != nil {
		return nil
	}

	file, err := c.parseRoot(data)
	if err != nil {
		return nil
	}

	return &file
}

func (c *Client) saveState(name string, data []byte) error {
	if c.StateDir == "" {
		return nil
	}

	return save(filepath.Join(c.StateDir, name), data)
}

func trustOf(file *rootfile.Root) (trust, error) {
	out := trust{hubs: nil, witnesses: file.Witnesses}

	for _, key := range file.Hub {
		keys, err := logcheck.NewKeys(key)
		if err != nil {
			return out, asVerify(err)
		}

		out.hubs = append(out.hubs, keys)
	}

	return out, nil
}
