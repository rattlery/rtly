package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"golang.org/x/mod/semver"
)

const (
	earlierWait = 3 * time.Second
	namedWeaker = 3
)

type earlierClaims struct {
	version string
	err     error
	claims  diff.Claims
}

// weakerThanEarlier starts reading the newest earlier version at once, so that the read runs beside
// the publish. The function it returns says what the new claims take away without saying so.
func weakerThanEarlier(
	ctx context.Context, deps env, name, version string,
) func(claimed []byte, refused []string) []string {
	found := make(chan earlierClaims, 1)

	go func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, earlierWait)
		defer cancel()

		found <- readEarlier(ctx, deps, name, version)
	}(ctx)

	return func(claimed []byte, refused []string) []string {
		was := <-found

		var now diff.Claims

		if was.err != nil || json.Unmarshal(claimed, &now) != nil ||
			semver.MajorMinor("v"+was.version) != semver.MajorMinor("v"+version) {
			return nil
		}

		was.claims.Properties = slices.DeleteFunc(
			was.claims.Properties,
			func(prop diff.Property) bool {
				library, _, _ := strings.Cut(prop.Covers, "::")

				return slices.Contains(refused, library)
			},
		)

		return weakerWarning(version, was.version, diff.Compare(&was.claims, &now))
	}
}

func readEarlier(ctx context.Context, deps env, name, version string) earlierClaims {
	var out earlierClaims

	if deps.client == nil {
		return earlierClaims{version: "", claims: out.claims, err: fetch.ErrNetwork}
	}

	spec, err := fetch.ParseSpec(lock.Moved(name))
	if err != nil {
		return earlierClaims{version: "", claims: out.claims, err: err}
	}

	client, err := newFetch(deps)
	if err != nil {
		return earlierClaims{version: "", claims: out.claims, err: err}
	}

	// A read that fails here only means no warning.
	client.Warnings, client.Notes, client.Progress = nil, nil, nil

	out.version, out.err = client.Earlier(ctx, spec, version)
	if out.err == nil {
		spec.Version = out.version
		out.claims, out.err = client.Claims(ctx, spec)
	}

	return out
}

func weakerWarning(version, earlier string, changes []diff.Change) []string {
	var names []string

	for _, change := range changes {
		if change.Weaker && !slices.Contains(names, change.Name) {
			names = append(names, change.Name)
		}
	}

	minor, err := strconv.Atoi(strings.TrimPrefix(
		semver.MajorMinor("v"+earlier), semver.Major("v"+earlier)+".",
	))
	if len(names) == 0 || err != nil {
		return nil
	}

	listed := strings.Join(names[:min(len(names), namedWeaker)], ", ")
	if more := len(names) - namedWeaker; more > 0 {
		listed += fmt.Sprintf(" and %d more", more)
	}

	return []string{fmt.Sprintf(
		"%s drops or changes contracts of %s (%s): %s.%d.0 would fit as its version",
		version, earlier, listed, strings.TrimPrefix(semver.Major("v"+earlier), "v"), minor+1,
	)}
}
