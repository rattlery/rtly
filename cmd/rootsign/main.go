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
	"github.com/rattlery/rtly/internal/agent"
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
	agent.Start("rootsign", "dev", "")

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
	builtin, err := root.Builtin()
	if err != nil {
		return fmt.Errorf("built-in root key: %w", err)
	}

	sign := signing{store: store, run: gh, out: os.Stdout, builtin: builtin, served: fetchServed}

	switch {
	case len(args) > 0 && args[0] == "key-import":
		return keyImport(args[1:], store, builtin)
	case len(args) > 0 && args[0] == "release":
		return sign.release(context.Background(), args[1:])
	default:
		return sign.rootFile(context.Background(), args, root.Live())
	}
}

type request struct {
	keys, roots, spec, hub, checkers, drop, witness, out string
}

func parseRequest(args []string) (request, error) {
	var req request

	flags := flag.NewFlagSet("rootsign", flag.ContinueOnError)
	flags.StringVar(
		&req.keys,
		"key",
		"",
		"root private key files, comma separated, for keys the stored root key does not cover",
	)
	flags.StringVar(
		&req.roots,
		"root",
		"",
		"root public key files of the new file, comma separated, default the built-in root",
	)
	flags.StringVar(&req.spec, "spec", "", "JSON file with version, origin, sources and witnesses")
	flags.StringVar(&req.hub, "hub", "", "hub public key file")
	flags.StringVar(
		&req.checkers,
		"checker",
		"",
		"re-check public key files to add, comma separated, the ones already named stay",
	)
	flags.StringVar(&req.drop, "drop-checker", "", "ids of re-check keys to drop, comma separated")
	flags.StringVar(&req.witness, "witness", "", "witness verifier key file")
	flags.StringVar(&req.out, "out", "", "file to write")

	err := flags.Parse(args)
	if err != nil {
		return req, fmt.Errorf("flags: %w", err)
	}

	return req, nil
}

func (s *signing) rootFile(ctx context.Context, args []string, live []byte) error {
	req, err := parseRequest(args)
	if err != nil {
		return err
	}

	file, err := build(req.spec, req.roots, req.hub, req.checkers, req.witness)
	if err != nil {
		return err
	}

	withDefaults(&file, s.builtin)

	served, err := s.served(ctx)
	if err != nil {
		return err
	}

	err = above(file.Version, live, served)
	if err != nil {
		return err
	}

	now, err := newestCheckers(s.builtin, live, served)
	if err != nil {
		return err
	}

	file.Recheck.Keys, err = changeCheckers(now, file.Recheck.Keys, commaList(req.drop), s.out)
	if err != nil {
		return err
	}

	return s.write(&file, &req)
}

func (s *signing) write(file *root.File, req *request) error {
	signers, err := readSigners(req.keys, s.builtin, s.store)
	if err != nil {
		return err
	}

	data, err := root.Sign(signers[0], file, signers[1:]...)
	if err != nil {
		return fmt.Errorf("sign: %w", err)
	}

	_, err = root.Verify(data, []hybrid.PublicKey{s.builtin}, file.Version)
	if err != nil {
		return fmt.Errorf("verify: %w", err)
	}

	err = os.WriteFile(req.out, data, fileMode)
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
	paths := commaList(list)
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
	hubPath, checkerList, witnessPath string,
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

	roots, err := readKeys(rootList)
	if err != nil {
		return file, err
	}

	file.Root.Keys = append(file.Root.Keys, roots...)

	hub, err := readKey(hubPath)
	if err != nil {
		return file, err
	}

	file.Recheck.Keys, err = readKeys(checkerList)
	if err != nil {
		return file, err
	}

	vkey, err := os.ReadFile(witnessPath) //nolint:gosec // operator-supplied path
	if err != nil {
		return file, fmt.Errorf("read witness key: %w", err)
	}

	file.Hub.Keys = []hybrid.PublicKey{hub}
	file.Witnesses.Keys = []string{strings.TrimSpace(string(vkey))}

	return file, nil
}
