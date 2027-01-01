package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/core/publish"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/login"
	"github.com/rattlery/rtly/internal/ownerkey"
	"github.com/rattlery/rtly/internal/say"
)

const (
	subNew     = "new"
	subAdd     = "add"
	subRemove  = "remove"
	subRequire = "require"
	subOff     = "off"
	flagSign   = "--sign-with"

	codeFreshLogin = "FRESH_LOGIN_REQUIRED"
	keyUsage       = "Usage: rtly key new | add <owner> [--yes] | remove <owner> <key-id> | " +
		"require <github.com/owner/name> | off <owner>. add, remove and off take --sign-with <key file>"

	keyWarning = "After this, every new version of every package of %s needs a signature by a registered key.\n" +
		"Publishing from CI without the key stops.\n" +
		"The key helps only when it stays off GitHub, for example on a laptop. For everyone else,\n" +
		"publishing from CI with the GitHub login is the recommended way.\n" +
		"Switching it off again needs a registered key: rtly key off %s. Keep a second key somewhere safe.\n" +
		"Lost the key? Write to security@rattlery.dev.\n" +
		"Register the key? [y/N] "
)

var (
	errSignInUnfinished = errors.New(
		"the key was not added: the GitHub sign-in was denied or the code expired. Run the command again",
	)
	errKeyCI    = usageError("keys are managed from your laptop, not from CI")
	errNotAdded = usageError("nothing was registered: answer y to confirm, or pass --yes")
)

type keyOpts struct {
	signWith string
	rest     []string
	yes      bool
}

func parseKey(args []string) (keyOpts, error) {
	opts := keyOpts{signWith: "", rest: nil, yes: false}

	for idx := 0; idx < len(args); idx++ {
		switch {
		case args[idx] == flagYes:
			opts.yes = true
		case args[idx] == flagSign && idx+1 < len(args):
			idx++
			opts.signWith = args[idx]
		case strings.HasPrefix(args[idx], "-"):
			return opts, usageError(keyUsage)
		default:
			opts.rest = append(opts.rest, args[idx])
		}
	}

	return opts, nil
}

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

func keyOnHub(ctx context.Context, deps env, sub string, args []string) error {
	opts, err := parseKey(args)
	if err != nil {
		return err
	}

	if !wellFormed(sub, opts) {
		return usageError(keyUsage)
	}

	rest := opts.rest

	if sub == subRequire {
		return keyRule(ctx, deps, rest[0])
	}

	owner := strings.ToLower(rest[0])
	if !manifest.HasHost(owner) {
		return usageError(fetch.UnknownAs(owner, lock.ShortHost+owner).Error())
	}

	switch sub {
	case subAdd:
		return keyAdd(ctx, deps, owner, opts)
	case subRemove:
		return keyRemove(ctx, deps, owner, rest[1], opts.signWith)
	default:
		return keyOff(ctx, deps, owner, opts.signWith)
	}
}

func wellFormed(sub string, opts keyOpts) bool {
	words := len(opts.rest)

	switch sub {
	case subAdd:
		return words == 1
	case subRemove:
		return words == 2 && !opts.yes
	case subOff:
		return words == 1 && !opts.yes
	default:
		return sub == subRequire && words == 1 && !opts.yes && opts.signWith == ""
	}
}

func keyRemove(ctx context.Context, deps env, owner, keyID, signWith string) error {
	proof, err := keyProof(signWith, subRemove, owner, keyID)
	if err != nil {
		return err
	}

	return keyChange(
		ctx,
		deps,
		signInPlain,
		"Removed key "+keyID,
		func(pass string) (hub.Published, error) {
			return deps.client.RemoveKey(ctx, pass, owner, keyID, proof)
		},
		func() effect {
			keys, ok := lookUpKeys(ctx, deps, owner)
			if !ok {
				return cannotTell
			}

			return keys.removed(keyID)
		},
	)
}

func keyOff(ctx context.Context, deps env, owner, signWith string) error {
	proof, err := keyProof(signWith, subOff, owner, "")
	if err != nil {
		return err
	}

	return keyChange(
		ctx,
		deps,
		signInPlain,
		"Key no longer required for "+owner+". All its keys were removed: add them again with rtly key add",
		func(pass string) (hub.Published, error) {
			res, err := deps.client.KeyOff(ctx, pass, owner, proof)
			res.RequiredOff = false

			return res, err //nolint:wrapcheck // the hub error is already worded for the user
		},
		nil,
	)
}

// keyProof returns no proof when there is no key file, and the hub decides whether one is needed.
func keyProof(path, action, owner, keyID string) (hub.KeyProof, error) {
	none := hub.KeyProof{Signature: "", Time: 0}
	given := path != ""

	if !given {
		def, err := ownerkey.Path()
		if err != nil {
			return none, err //nolint:wrapcheck // worded by ownerkey
		}

		path = def
	}

	signer, err := ownerkey.Load(path)
	if errors.Is(err, fs.ErrNotExist) && !given {
		return none, nil
	}

	if err != nil {
		return none, err //nolint:wrapcheck // worded by ownerkey
	}

	nowSec := time.Now().Unix()

	sig, err := ownerkey.SignChange(signer, action, owner, keyID, nowSec)
	if err != nil {
		return none, err //nolint:wrapcheck // worded by ownerkey
	}

	return hub.KeyProof{Signature: sig, Time: nowSec}, nil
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

func keyAdd(ctx context.Context, deps env, owner string, opts keyOpts) error {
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

	proof := hub.KeyProof{Signature: "", Time: 0}

	if opts.signWith != "" {
		proof, err = keyProof(opts.signWith, subAdd, owner, signer.Public().ID())
		if err != nil {
			return err
		}
	}

	if !opts.yes {
		err = confirmAdd(deps, owner)
		if err != nil {
			return err
		}
	}

	before, known := lookUpKeys(ctx, deps, owner)

	return keyChange(
		ctx,
		deps,
		signInToAdd,
		"Added key "+signer.Public().ID(),
		func(pass string) (hub.Published, error) {
			return deps.client.AddKey(ctx, pass, owner, text, proof)
		},
		func() effect {
			after, ok := lookUpKeys(ctx, deps, owner)

			return addEffect(after, ok, known && !before.Required)
		},
	)
}

// addEffect can tell only from whether the owner needs a signature now and did not before.
func addEffect(after ownerKeys, read, wasOff bool) effect {
	switch {
	case !read:
		return cannotTell
	case !after.Required:
		return noEffect
	case wasOff:
		return tookEffect
	default:
		return cannotTell
	}
}

func confirmAdd(deps env, owner string) error {
	say.Printf(deps.stdout, keyWarning, owner, owner)

	answer, err := bufio.NewReader(deps.stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read the answer: %w", err)
	}

	if strings.ToLower(strings.TrimSpace(answer)) != "y" {
		return errNotAdded
	}

	return nil
}

func keyRule(ctx context.Context, deps env, name string) error {
	if !strings.Contains(name, "/") {
		return usageError("name the package as github.com/owner/name. " + keyUsage)
	}

	return keyChange(
		ctx,
		deps,
		signInPlain,
		"Key required for "+name,
		func(pass string) (hub.Published, error) {
			return deps.client.RequireKey(ctx, pass, name)
		},
		nil,
	)
}

func keyChange(
	ctx context.Context,
	deps env,
	signIn func(context.Context, io.Writer, *login.Login) (hub.Pass, error),
	verb string,
	act func(pass string) (hub.Published, error),
	check func() effect,
) error {
	runner := newLogin(deps.client, deps.stdout)

	pass, err := signIn(ctx, deps.stdout, runner)
	if err != nil {
		return err
	}

	res, err := act(pass.Token)

	refused, isRefused := errors.AsType[*hub.RefusedError](err)
	if isRefused && refused.Code == codeFreshLogin {
		say.Printf(
			deps.stdout,
			"The first key needs a fresh GitHub sign-in. Your saved login stays as it is.\n",
		)

		runner.Keep = nil

		pass, err = signIn(ctx, deps.stdout, runner)
		if err != nil {
			return err
		}

		res, err = act(pass.Token)
	}

	if err != nil {
		return lostKeyChange(deps, verb, err, check)
	}

	say.Printf(deps.stdout, "%s\nlog entry %d\n", verb, res.Index)

	if res.RequiredOff {
		say.Printf(deps.stdout, "That was the last key, so signatures are no longer required.\n")
	}

	if len(res.OtherKeys) > 0 {
		say.Printf(
			deps.stdout,
			"Also registered: %s\nRemove any you do not know with rtly key remove.\n",
			strings.Join(res.OtherKeys, " "),
		)
	}

	return nil
}

func signInPlain(ctx context.Context, _ io.Writer, runner *login.Login) (hub.Pass, error) {
	return runner.Pass(ctx) //nolint:wrapcheck // the login error is already worded for the user
}

// signInToAdd names the account after a GitHub sign-in, so that a wrong one is seen.
func signInToAdd(ctx context.Context, out io.Writer, runner *login.Login) (hub.Pass, error) {
	saved := false
	if runner.Keep != nil {
		_, saved = runner.Keep.Load()
	}

	pass, err := runner.Pass(ctx)

	if errors.Is(err, login.ErrDenied) {
		return hub.Pass{}, errSignInUnfinished
	}

	if err != nil {
		return hub.Pass{}, err //nolint:wrapcheck // the login error is already worded for the user
	}

	if !saved {
		say.Printf(out, "Signed in to GitHub as %s\n", pass.Login)
	}

	return pass, nil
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

	sum, _, err := ownerkey.ArchiveSum(data)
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
