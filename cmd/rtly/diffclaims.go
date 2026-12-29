package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/say"
)

const (
	claimsFiles = 2
	claimsMiB   = fetch.MaxClaims >> 20
)

var (
	errClaimsTooLarge = errors.New("too large for a claims file")
	errNotClaims      = errors.New("not a claims file, such as rtly claims --json writes")
)

type claimsDiffJSON struct {
	Changes []changeJSON `json:"changes"`
	Weaker  int          `json:"weaker"`
}

func diffClaimsFiles(deps env, gateBy string, args []string) error {
	args, asJSON := takeJSON(args)

	files := slices.DeleteFunc(args, func(arg string) bool { return arg == flagClaims })
	if len(files) != claimsFiles {
		entry, _ := docFor(cmdDiff)

		return usageError("--claims takes two claims files. Usage: " + entry.usageLine())
	}

	before, err := readClaimsFile(files[0])
	if err != nil {
		return err
	}

	after, err := readClaimsFile(files[1])
	if err != nil {
		return err
	}

	changes := diff.Compare(&before, &after)

	if asJSON {
		out := diffAsJSON("", "", "", changes)

		failed := diffGate(deps, gateBy, "", "", "", changes)
		plain := claimsDiffJSON{Changes: out.Changes, Weaker: out.Weaker}

		return gatedJSON(
			deps,
			failed,
			plain,
			map[string]any{"changes": out.Changes, weakerKey: out.Weaker},
		)
	}

	say.Printf(deps.stdout, "%s", diff.Report(files[0]+" to "+files[1], changes))

	return diffGate(deps, gateBy, "", "", "", changes)
}

func readClaimsFile(path string) (diff.Claims, error) {
	var claims diff.Claims

	file, err := os.Open(filepath.Clean(path))
	if err != nil {
		return claims, fmt.Errorf("cannot read the claims file: %w", err)
	}

	defer file.Close() //nolint:errcheck // only read

	data, err := io.ReadAll(io.LimitReader(file, fetch.MaxClaims+1))
	if err != nil {
		return claims, fmt.Errorf("cannot read the claims file: %w", err)
	}

	if len(data) > fetch.MaxClaims {
		return claims, fmt.Errorf("%s is over %d MiB, %w", path, claimsMiB, errClaimsTooLarge)
	}

	var keys map[string]json.RawMessage

	err = json.Unmarshal(data, &keys)
	if err == nil {
		err = json.Unmarshal(data, &claims)
	}

	if _, listed := keys["properties"]; err != nil || !listed {
		return claims, fmt.Errorf("%s is %w", path, errNotClaims)
	}

	return claims, nil
}
