package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/ownerkey"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/swap"
)

const (
	signUsage      = "Usage: rtly sign <archive> [--claims <file>] [--key <file>] -o <signature-file>"
	signValueFlags = 3
	signArgs       = 1 + 2*signValueFlags
	sigPerm        = swap.FilePerm
	flagKey        = "--key"
	flagSigOut     = "-o"
	flagClaims     = "--claims"
	flagSignature  = "--signature"
	flagPublicKey  = "--public-key"

	maxClaimsFile = claims.MaxBytes
	maxSmallFile  = 16 << 10

	codeBadSignature = "BAD_SIGNATURE"
	codeKeyRequired  = "KEY_REQUIRED"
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

type readError struct{ error }

func (readError) Is(target error) bool { return target == errUsage }

func (e readError) Unwrap() error { return e.error }

func unread(path string, err error) error {
	return readError{fmt.Errorf("read %s: %w", path, err)}
}

func readFile(path string, limit int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err == nil && !info.Mode().IsRegular() {
		return nil, usageError(path + " is not a file")
	}

	file, err := os.Open(path) //nolint:gosec // the user chooses the file
	if err != nil {
		return nil, unread(path, err)
	}

	data, err := io.ReadAll(io.LimitReader(file, limit+1))

	err = errors.Join(err, file.Close())
	if err != nil {
		return nil, unread(path, err)
	}

	if int64(len(data)) > limit {
		return nil, usageError(fmt.Sprintf("%s is over %d bytes: too big", path, limit))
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

	err = checkClaimsFile(&inputs)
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

func checkClaimsFile(inputs *signInputs) error {
	var fields map[string]json.RawMessage

	err := json.Unmarshal(inputs.claims, &fields)
	if err != nil {
		return usageError(inputs.claimsPath + " is not a valid claims file: " + err.Error())
	}

	if fields == nil {
		return usageError(inputs.claimsPath + " is not a valid claims file: it holds no object")
	}

	return nil
}

func readSignInputs(archivePath, claimsPath string) (signInputs, error) {
	data, err := readFile(archivePath, fetch.MaxArchive)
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

	raw, err := readFile(claimsPath, maxClaimsFile)

	return signInputs{info: info, claimsPath: claimsPath, data: data, claims: raw}, err
}
