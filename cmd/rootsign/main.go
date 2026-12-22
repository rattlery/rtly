// Command rootsign signs the root file with the root key. It is run by the operator, never shipped.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/rtly/internal/root"
	"github.com/rattlery/rtly/internal/rootcred"
)

const fileMode = 0o600

var errNotRoot = errors.New("the stored key is not the built-in root key")

type vault struct {
	load func() ([]byte, error)
	save func([]byte) error
}

func main() {
	err := dispatch(os.Args[1:], vault{load: rootcred.Load, save: rootcred.Store})
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "rootsign:", err)

		os.Exit(1)
	}
}

func readFile(path string) ([]byte, error) {
	text, err := os.ReadFile(path) //nolint:gosec // operator-supplied path
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	return text, nil
}

func readKey(path string) (hybrid.PublicKey, error) {
	var key hybrid.PublicKey

	text, err := readFile(path)
	if err != nil {
		return key, err
	}

	err = key.UnmarshalText([]byte(strings.TrimSpace(string(text))))
	if err != nil {
		return key, fmt.Errorf("parse %s: %w", path, err)
	}

	return key, nil
}

func dispatch(args []string, store vault) error {
	if len(args) == 0 || args[0] != "key-import" && args[0] != "release" {
		return run(args, store)
	}

	builtin, err := root.Builtin()
	if err != nil {
		return fmt.Errorf("built-in root key: %w", err)
	}

	if args[0] == "key-import" {
		return keyImport(args[1:], store, builtin)
	}

	sign := signing{store: store, run: gh, out: os.Stdout, builtin: builtin, served: fetchServed}

	return sign.release(context.Background(), args[1:])
}

func run(args []string, store vault) error {
	flags := flag.NewFlagSet("rootsign", flag.ContinueOnError)
	keyPaths := flags.String(
		"key",
		"",
		"root private key files, comma separated, for keys the stored root key does not cover",
	)
	rootPaths := flags.String(
		"root",
		"",
		"root public key files of the new file, comma separated, default the built-in root",
	)
	spec := flags.String("spec", "", "JSON file with version, origin, sources and witnesses")
	hubPub := flags.String("hub", "", "hub public key file")
	checkerPub := flags.String("checker", "", "re-check public key file")
	witnessFile := flags.String("witness", "", "witness verifier key file")
	out := flags.String("out", "", "file to write")

	err := flags.Parse(args)
	if err != nil {
		return fmt.Errorf("flags: %w", err)
	}

	builtin, err := root.Builtin()
	if err != nil {
		return fmt.Errorf("built-in root key: %w", err)
	}

	file, err := build(*spec, *rootPaths, *hubPub, *checkerPub, *witnessFile)
	if err != nil {
		return err
	}

	withDefaults(&file, builtin)

	err = aboveTheRootFiles(context.Background(), file.Version)
	if err != nil {
		return err
	}

	signers, err := readSigners(*keyPaths, builtin, store)
	if err != nil {
		return err
	}

	data, err := root.Sign(signers[0], &file, signers[1:]...)
	if err != nil {
		return fmt.Errorf("sign: %w", err)
	}

	_, err = root.Verify(data, []hybrid.PublicKey{builtin}, file.Version)
	if err != nil {
		return fmt.Errorf("verify: %w", err)
	}

	err = os.WriteFile(*out, data, fileMode)
	if err != nil {
		return fmt.Errorf("write: %w", err)
	}

	return nil
}

func withDefaults(file *root.File, builtin hybrid.PublicKey) {
	if len(file.Root.Keys) == 0 {
		file.Root.Keys = []hybrid.PublicKey{builtin}
	}

	withRelease(file)
}

func withRelease(file *root.File) {
	file.Release.Keys = slices.Clone(file.Root.Keys)
}

func readSigners(list string, builtin hybrid.PublicKey, store vault) ([]hybrid.Signer, error) {
	paths := strings.FieldsFunc(list, func(r rune) bool { return r == ',' })
	signers := make([]hybrid.Signer, 0, len(paths)+1)

	for _, path := range paths {
		text, err := readFile(path)
		if err != nil {
			return nil, err
		}

		signer, err := hybrid.ParseKeyFile(text)
		if err != nil {
			return nil, fmt.Errorf("parse root key: %w", err)
		}

		signers = append(signers, signer)
	}

	isBuiltin := func(s hybrid.Signer) bool { return s.Public().ID() == builtin.ID() }

	if !slices.ContainsFunc(signers, isBuiltin) {
		stored, err := storedSigner(store, builtin)
		if err != nil {
			return nil, err
		}

		signers = append([]hybrid.Signer{stored}, signers...)
	}

	return signers, nil
}

func build(
	specPath, rootList string,
	hubPath, checkerPath, witnessPath string,
) (root.File, error) {
	var file root.File

	raw, err := os.ReadFile(specPath) //nolint:gosec // operator-supplied path
	if err != nil {
		return file, fmt.Errorf("read spec: %w", err)
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()

	err = dec.Decode(&file)
	if err != nil {
		return file, fmt.Errorf("parse spec: %w", err)
	}

	for _, path := range strings.FieldsFunc(rootList, func(r rune) bool { return r == ',' }) {
		key, keyErr := readKey(path)
		if keyErr != nil {
			return file, keyErr
		}

		file.Root.Keys = append(file.Root.Keys, key)
	}

	hub, err := readKey(hubPath)
	if err != nil {
		return file, err
	}

	checker, err := readKey(checkerPath)
	if err != nil {
		return file, err
	}

	vkey, err := os.ReadFile(witnessPath) //nolint:gosec // operator-supplied path
	if err != nil {
		return file, fmt.Errorf("read witness key: %w", err)
	}

	file.Hub.Keys = []hybrid.PublicKey{hub}
	file.Recheck.Keys = []hybrid.PublicKey{checker}
	file.Witnesses.Keys = []string{strings.TrimSpace(string(vkey))}

	return file, nil
}
