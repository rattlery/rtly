package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"

	"github.com/rattlery/core/publish"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/login"
	"github.com/rattlery/rtly/internal/ownerkey"
	"github.com/rattlery/rtly/internal/say"
)

const (
	subNew      = "new"
	subAdd      = "add"
	subRemove   = "remove"
	subRequire  = "require"
	subOptional = "optional"
	keyUsage    = "Usage: rtly key new | add <owner> | remove <owner> <key-id> | " +
		"require <owner/name> | optional <owner/name>"
)

var errKeyCI = usageError("keys are managed from your laptop, not from CI")

func keyCmd(ctx context.Context, deps env, args []string) error {
	if len(args) == 0 {
		return usageError(keyUsage)
	}

	if args[0] == subNew && len(args) == 1 {
		return keyNew(deps)
	}

	if login.InCI(os.Getenv) {
		return errKeyCI
	}

	return keyOnHub(ctx, deps, args[0], args[1:])
}

func keyOnHub(ctx context.Context, deps env, sub string, rest []string) error {
	switch {
	case sub == subAdd && len(rest) == 1:
		return keyAdd(ctx, deps, rest[0])
	case sub == subRemove && len(rest) == 2:
		return keyChange(
			ctx,
			deps,
			"Removed key "+rest[1],
			func(pass string) (hub.Published, error) {
				return deps.client.RemoveKey(ctx, pass, rest[0], rest[1])
			},
		)
	case (sub == subRequire || sub == subOptional) && len(rest) == 1:
		return keyRule(ctx, deps, sub, rest[0])
	default:
		return usageError(keyUsage)
	}
}

func keyNew(deps env) error {
	path, err := ownerkey.Path()
	if err != nil {
		return err //nolint:wrapcheck // worded by ownerkey
	}

	pub, err := ownerkey.Create(path)
	if err != nil {
		return err //nolint:wrapcheck // worded by ownerkey
	}

	say.Printf(
		deps.stdout,
		"Wrote %s\nkey id %s\nRegister it with: rtly key add <owner>\n",
		path,
		pub.ID(),
	)

	return nil
}

func keyAdd(ctx context.Context, deps env, owner string) error {
	path, err := ownerkey.Path()
	if err != nil {
		return err //nolint:wrapcheck // worded by ownerkey
	}

	signer, err := ownerkey.Load(path)
	if errors.Is(err, fs.ErrNotExist) {
		return usageError("no key at " + path + ": run rtly key new first")
	}

	if err != nil {
		return err //nolint:wrapcheck // worded by ownerkey
	}

	text, err := ownerkey.PublicText(signer.Public())
	if err != nil {
		return err //nolint:wrapcheck // worded by ownerkey
	}

	return keyChange(
		ctx,
		deps,
		"Added key "+signer.Public().ID(),
		func(pass string) (hub.Published, error) {
			return deps.client.AddKey(ctx, pass, owner, text)
		},
	)
}

func keyRule(ctx context.Context, deps env, sub, name string) error {
	if !strings.Contains(name, "/") {
		return usageError("name the package as owner/name. " + keyUsage)
	}

	if sub == subRequire {
		return keyChange(
			ctx,
			deps,
			"Key required for "+name,
			func(pass string) (hub.Published, error) {
				return deps.client.RequireKey(ctx, pass, name)
			},
		)
	}

	return keyChange(
		ctx, deps, "Key no longer required for "+name, func(pass string) (hub.Published, error) {
			return deps.client.OptionalKey(ctx, pass, name)
		},
	)
}

func keyChange(
	ctx context.Context,
	deps env,
	verb string,
	act func(pass string) (hub.Published, error),
) error {
	pass, err := newLogin(deps.client, deps.stdout).Pass(ctx)
	if err != nil {
		return err //nolint:wrapcheck // the login error is already worded for the user
	}

	res, err := act(pass.Token)
	if err != nil {
		return err
	}

	say.Printf(deps.stdout, "%s\nlog entry %d\n", verb, res.Index)

	return nil
}

func signUpload(name, version string, data, claims []byte) (string, error) {
	path, err := ownerkey.Path()
	if err != nil {
		return "", err //nolint:wrapcheck // worded by ownerkey
	}

	sig, err := signWith(path, name, version, data, claims)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}

	return sig, err
}

func signWith(keyPath, name, version string, data, claims []byte) (string, error) {
	signer, err := ownerkey.Load(keyPath)
	if err != nil {
		return "", err //nolint:wrapcheck // worded by ownerkey
	}

	sum, err := ownerkey.ArchiveSum(data)
	if err != nil {
		return "", err //nolint:wrapcheck // worded by ownerkey
	}

	sig, err := ownerkey.Sign(signer, name, version, sum, claims)
	if err != nil {
		return "", err //nolint:wrapcheck // worded by ownerkey
	}

	return sig, nil
}

func knownPublicKey(path string) (string, error) {
	if path != "" {
		raw, err := readFile(path, maxSmallFile)
		if err != nil {
			return "", err
		}

		text := strings.TrimSpace(string(raw))
		if text == "" {
			return "", usageError(path + " is empty: it must hold the owner's public key")
		}

		return text, nil
	}

	keyPath, err := ownerkey.Path()
	if err != nil {
		return "", err //nolint:wrapcheck // worded by ownerkey
	}

	signer, err := ownerkey.Load(keyPath)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}

	if err != nil {
		return "", err //nolint:wrapcheck // worded by ownerkey
	}

	text, err := ownerkey.PublicText(signer.Public())

	return text, err //nolint:wrapcheck // worded by ownerkey
}

func checkSignature(publicKeyPath string, rel *release, sum string) (bool, error) {
	keyText, err := knownPublicKey(publicKeyPath)
	if err != nil || keyText == "" {
		return false, err
	}

	_, err = ownerkey.Verify(
		keyText, rel.signature, rel.name, rel.version, sum, publish.ClaimsHash(rel.claims),
	)
	if err != nil {
		return false, usageError(
			"the signature does not fit this archive and claims file: " + err.Error(),
		)
	}

	return true, nil
}
