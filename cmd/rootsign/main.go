// Command rootsign signs the root file with the root key. It is run by the operator, never shipped.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/rtly/internal/root"
)

const fileMode = 0o600

var errNotRoot = errors.New("the key is not the built-in root key")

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
	keyPath := flags.String("key", "", "root private key file")
	spec := flags.String("spec", "", "JSON file with origin, sources and witnesses")
	hubPub := flags.String("hub", "", "hub public key file")
	checkerPub := flags.String("checker", "", "re-check public key file")
	witnessFile := flags.String("witness", "", "witness verifier key file")
	out := flags.String("out", "", "file to write")

	err := flags.Parse(args)
	if err != nil {
		return fmt.Errorf("flags: %w", err)
	}

	file, err := build(*spec, *hubPub, *checkerPub, *witnessFile)
	if err != nil {
		return err
	}

	keyText, err := os.ReadFile(*keyPath)
	if err != nil {
		return fmt.Errorf("read root key: %w", err)
	}

	signer, err := hybrid.ParseKeyFile(keyText)
	if err != nil {
		return fmt.Errorf("parse root key: %w", err)
	}

	builtin, err := root.Builtin()
	if err != nil {
		return fmt.Errorf("built-in root key: %w", err)
	}

	if signer.Public().ID() != builtin.ID() {
		return errNotRoot
	}

	data, err := root.Sign(signer, &file)
	if err != nil {
		return fmt.Errorf("sign: %w", err)
	}

	_, err = root.Verify(data, builtin)
	if err != nil {
		return fmt.Errorf("verify: %w", err)
	}

	err = os.WriteFile(*out, data, fileMode) //nolint:gosec // operator-supplied path
	if err != nil {
		return fmt.Errorf("write: %w", err)
	}

	return nil
}

func build(specPath, hubPath, checkerPath, witnessPath string) (root.File, error) {
	var file root.File

	raw, err := os.ReadFile(specPath) //nolint:gosec // operator-supplied path
	if err != nil {
		return file, fmt.Errorf("read spec: %w", err)
	}

	err = json.Unmarshal(raw, &file)
	if err != nil {
		return file, fmt.Errorf("parse spec: %w", err)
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
	file.Release.Keys = []hybrid.PublicKey{}
	file.Witnesses.Keys = []string{strings.TrimSpace(string(vkey))}

	return file, nil
}
