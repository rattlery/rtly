package main

import (
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/rattlery/core/hybrid"
)

var errUsage = errors.New("usage: rootsign key-import [-pub file] <key file>")

//nolint:ireturn // the contract returns the interface
func storedSigner(store vault, builtin hybrid.PublicKey) (hybrid.Signer, error) {
	text, err := store.load()
	if err != nil {
		return nil, fmt.Errorf("root key: %w", err)
	}

	signer, err := hybrid.ParseKeyFile(text)
	if err != nil {
		return nil, fmt.Errorf("parse stored root key: %w", err)
	}

	if signer.Public().ID() != builtin.ID() {
		return nil, errNotRoot
	}

	return signer, nil
}

func keyImport(args []string, store vault, builtin hybrid.PublicKey) error {
	flags := flag.NewFlagSet("key-import", flag.ContinueOnError)
	pubPath := flags.String("pub", "", "root public key file, default the key file with .pub")

	err := flags.Parse(args)
	if err != nil {
		return fmt.Errorf("flags: %w", err)
	}

	if flags.NArg() != 1 {
		return errUsage
	}

	keyPath := flags.Arg(0)
	if *pubPath == "" {
		*pubPath = strings.TrimSuffix(keyPath, filepath.Ext(keyPath)) + ".pub"
	}

	text, err := readFile(keyPath)
	if err != nil {
		return fmt.Errorf("read root key: %w", err)
	}

	signer, err := hybrid.ParseKeyFile(text)
	if err != nil {
		return fmt.Errorf("parse root key: %w", err)
	}

	pub, err := readKey(*pubPath)
	if err != nil {
		return err
	}

	if signer.Public().ID() != pub.ID() || pub.ID() != builtin.ID() {
		return errNotRoot
	}

	err = store.save(text)
	if err != nil {
		return fmt.Errorf("store root key: %w", err)
	}

	return nil
}
