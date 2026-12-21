package main

import (
	"context"
	"os"
	"strings"

	"github.com/rattlery/rtly/internal/ownerkey"
	"github.com/rattlery/rtly/internal/say"
)

const (
	signUsage = "Usage: rtly sign <archive> --name owner/name --version V [--key <file>] -o <signature-file>"
	signArgs  = 9
	sigPerm   = 0o600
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

func signCmd(_ context.Context, deps env, args []string) error {
	var name, version, keyPath, out string

	rest, ok := valueFlags(args, map[string]*string{
		flagName: &name, flagVersion: &version, "--key": &keyPath, "-o": &out,
	})
	if !ok || len(rest) != 1 || out == "" || version == "" || !strings.Contains(name, "/") {
		return usageError(signUsage)
	}

	if keyPath == "" {
		path, err := ownerkey.Path()
		if err != nil {
			return err //nolint:wrapcheck // worded by ownerkey
		}

		keyPath = path
	}

	sig, err := signArchive(rest[0], keyPath, name, version)
	if err != nil {
		return err
	}

	err = os.WriteFile(out, []byte(sig+"\n"), sigPerm)
	if err != nil {
		return usageError("write " + out + ": " + err.Error())
	}

	say.Printf(deps.stdout, "Wrote %s\n", out)

	return nil
}

func signArchive(archivePath, keyPath, name, version string) (string, error) {
	data, err := os.ReadFile(archivePath) //nolint:gosec // the user chooses the archive
	if err != nil {
		return "", usageError("read " + archivePath + ": " + err.Error())
	}

	signer, err := ownerkey.Load(keyPath)
	if err != nil {
		return "", err //nolint:wrapcheck // worded by ownerkey
	}

	sum, err := ownerkey.ArchiveSum(data)
	if err != nil {
		return "", err //nolint:wrapcheck // worded by ownerkey
	}

	sig, err := ownerkey.Sign(signer, name, version, sum)
	if err != nil {
		return "", err //nolint:wrapcheck // worded by ownerkey
	}

	return sig, nil
}
