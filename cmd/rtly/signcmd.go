package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/ownerkey"
	"github.com/rattlery/rtly/internal/say"
)

const (
	signUsage      = "Usage: rtly sign <archive> [--claims <file>] [--key <file>] -o <signature-file>"
	signValueFlags = 3
	signArgs       = 1 + 2*signValueFlags
	sigPerm        = 0o600
	flagKey        = "--key"
	flagSigOut     = "-o"
	flagClaims     = "--claims"
	flagSignature  = "--signature"
)

func valueFlags(args []string, targets map[string]*string) ([]string, bool) {
	var rest []string

	for idx := 0; idx < len(args); idx++ {
		target, found := targets[args[idx]]
		if !found {
			rest = append(rest, args[idx])

			continue
		}

		if idx+1 >= len(args) {
			return nil, false
		}

		*target = args[idx+1]
		idx++
	}

	return rest, true
}

func readFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err == nil && !info.Mode().IsRegular() {
		return nil, usageError(path + " is not a file")
	}

	data, err := os.ReadFile(path) //nolint:gosec // the user chooses the file
	if err != nil {
		return nil, usageError("read " + path + ": " + err.Error())
	}

	return data, nil
}

func writeSignature(path, text string) error {
	const flags = os.O_WRONLY | os.O_CREATE | os.O_EXCL

	file, err := os.OpenFile(path, flags, sigPerm) //nolint:gosec // the user chooses the file
	if errors.Is(err, os.ErrExist) {
		return usageError(path + " already exists: choose a file that is not there yet")
	}

	if err != nil {
		return usageError("write " + path + ": " + err.Error())
	}

	_, err = file.WriteString(text)

	err = errors.Join(err, file.Close())
	if err != nil {
		return usageError("write " + path + ": " + err.Error())
	}

	return nil
}

func signCmd(_ context.Context, deps env, args []string) error {
	var keyPath, out, claimsPath string

	rest, ok := valueFlags(args, map[string]*string{
		flagKey: &keyPath, flagSigOut: &out, flagClaims: &claimsPath,
	})
	if !ok || len(rest) != 1 || out == "" {
		return usageError(signUsage)
	}

	if keyPath == "" {
		path, err := ownerkey.Path()
		if err != nil {
			return err //nolint:wrapcheck // worded by ownerkey
		}

		keyPath = path
	}

	inputs, err := readSignInputs(rest[0], claimsPath)
	if err != nil {
		return err
	}

	sig, err := signWith(keyPath, inputs.info.Name, inputs.info.Version, inputs.data, inputs.claims)
	if err != nil {
		return err
	}

	err = writeSignature(out, sig+"\n")
	if err != nil {
		return err
	}

	say.Printf(
		deps.stdout, "Signed %s %s with claims %s: wrote %s\n",
		inputs.info.Name, inputs.info.Version, inputs.claimsPath, out,
	)

	return nil
}

type signInputs struct {
	info         ownerkey.Archive
	claimsPath   string
	data, claims []byte
}

func readSignInputs(archivePath, claimsPath string) (signInputs, error) {
	data, err := readFile(archivePath)
	if err != nil {
		return signInputs{}, err
	}

	info, err := ownerkey.Inspect(data)
	if err != nil {
		return signInputs{}, usageError(archivePath + ": " + err.Error())
	}

	if claimsPath == "" {
		claimsPath = filepath.Join(filepath.Dir(archivePath), initman.ClaimsFile)
	}

	raw, err := readFile(claimsPath)

	return signInputs{info: info, claimsPath: claimsPath, data: data, claims: raw}, err
}
