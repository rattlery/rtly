// Command rootsign signs the root file with the root key. It is run by the operator, never shipped.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/rtly/internal/root"
)

const fileMode = 0o600

var errNotRoot = errors.New("none of the keys is the built-in root key")

func main() {
	err := run(os.Args[1:])
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "rootsign:", err)

		os.Exit(1)
	}
}

func readKey(path string) (hybrid.PublicKey, error) {
	var key hybrid.PublicKey

	text, err := os.ReadFile(path) //nolint:gosec // operator-supplied path
	if err != nil {
		return key, fmt.Errorf("read %s: %w", path, err)
	}

	err = key.UnmarshalText([]byte(strings.TrimSpace(string(text))))
	if err != nil {
		return key, fmt.Errorf("parse %s: %w", path, err)
	}

	return key, nil
}

func run(args []string) error {
	flags := flag.NewFlagSet("rootsign", flag.ContinueOnError)
	keyPaths := flags.String(
		"key",
		"",
		"root private key files, comma separated: the built-in root and any key the file names",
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

	if len(file.Root.Keys) == 0 {
		file.Root.Keys = []hybrid.PublicKey{builtin}
	}

	withRelease(&file)

	signers, err := readSigners(*keyPaths, builtin)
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

func withRelease(file *root.File) {
	file.Release.Keys = slices.Clone(file.Root.Keys)
}

func readSigners(list string, builtin hybrid.PublicKey) ([]hybrid.Signer, error) {
	paths := strings.Split(list, ",")
	signers := make([]hybrid.Signer, 0, len(paths))

	for _, path := range paths {
		text, err := os.ReadFile(path) //nolint:gosec // operator-supplied path
		if err != nil {
			return nil, fmt.Errorf("read root key: %w", err)
		}

		signer, err := hybrid.ParseKeyFile(text)
		if err != nil {
			return nil, fmt.Errorf("parse root key: %w", err)
		}

		signers = append(signers, signer)
	}

	if !slices.ContainsFunc(
		signers,
		func(s hybrid.Signer) bool { return s.Public().ID() == builtin.ID() },
	) {
		return nil, errNotRoot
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
