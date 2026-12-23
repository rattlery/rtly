package main

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/rtly/internal/root"
)

var (
	errListed    = errors.New("the root file already names this re-check key")
	errNotListed = errors.New("the root file does not name this re-check key")
	errNoChecker = errors.New("the root file needs at least one re-check key")
)

func commaList(list string) []string {
	return strings.FieldsFunc(list, func(r rune) bool { return r == ',' })
}

func readKeys(list string) ([]hybrid.PublicKey, error) {
	paths := commaList(list)
	keys := make([]hybrid.PublicKey, 0, len(paths))

	for _, path := range paths {
		key, err := readKey(path)
		if err != nil {
			return nil, err
		}

		keys = append(keys, key)
	}

	return keys, nil
}

func newestCheckers(builtin hybrid.PublicKey, files ...[]byte) ([]hybrid.PublicKey, error) {
	var newest root.File

	for _, data := range files {
		file, err := root.Verify(data, []hybrid.PublicKey{builtin}, 1)
		if err != nil {
			return nil, fmt.Errorf("current root file: %w", err)
		}

		if file.Version > newest.Version {
			newest = file
		}
	}

	return newest.Recheck.Keys, nil
}

func changeCheckers(
	now, add []hybrid.PublicKey, drop []string, out io.Writer,
) ([]hybrid.PublicKey, error) {
	next := slices.Clone(now)

	for _, key := range add {
		if position(next, key.ID()) >= 0 {
			return nil, fmt.Errorf("%w: %s", errListed, key.ID())
		}

		next = append(next, key)
	}

	for _, id := range drop {
		at := position(next, id)
		if at < 0 || position(now, id) < 0 {
			return nil, fmt.Errorf("%w: %s", errNotListed, id)
		}

		next = slices.Delete(next, at, at+1)
	}

	if len(next) == 0 {
		return nil, errNoChecker
	}

	return next, printCheckers(out, now, next, drop)
}

func position(keys []hybrid.PublicKey, id string) int {
	return slices.IndexFunc(keys, func(k hybrid.PublicKey) bool { return k.ID() == id })
}

func printCheckers(out io.Writer, now, next []hybrid.PublicKey, dropped []string) error {
	var text strings.Builder

	_, _ = fmt.Fprintf(&text, "re-check keys of the new root file: %d\n", len(next))

	for _, key := range next {
		state := "kept"
		if position(now, key.ID()) < 0 {
			state = "added"
		}

		_, _ = fmt.Fprintf(&text, "  %s %s\n", key.ID(), state)
	}

	for _, id := range dropped {
		_, _ = fmt.Fprintf(&text, "no longer named: %s\n", id)
	}

	_, err := io.WriteString(out, text.String())
	if err != nil {
		return fmt.Errorf("print the re-check keys: %w", err)
	}

	return nil
}
