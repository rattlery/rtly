package main

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/constraint"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
)

type request struct {
	name  string
	exact string
	rng   string
}

func parseRequest(text string) (request, error) {
	base, version, _ := strings.Cut(text, "@")
	if constraint.Is(version) {
		spec, err := fetch.ParseSpec(base)
		if err == nil {
			err = constraint.Check(version)
		}

		if err != nil {
			return request{name: "", exact: "", rng: ""}, usageError(err.Error())
		}

		return request{name: spec.Full(), exact: "", rng: constraint.Canonical(version)}, nil
	}

	spec, err := fetch.ParseSpec(text)
	if err != nil {
		return request{name: "", exact: "", rng: ""}, err //nolint:wrapcheck // worded by fetch
	}

	return request{name: spec.Full(), exact: spec.Version, rng: ""}, nil
}

func projectRanges() (map[string]string, error) {
	cfg, err := config.Load(".")
	if err != nil {
		return nil, usageError(err.Error())
	}

	return cfg.Ranges, nil
}

func recordAdded(ctx context.Context, out io.Writer, res *fetch.Result, rng string) error {
	err := recordAdd(ctx, out, res)
	if err != nil {
		return err
	}

	err = config.SetRange(".", res.Name, rng)
	if err != nil {
		return fetch.Fail(fetch.ErrRefused, err.Error()) //nolint:wrapcheck // worded by fetch
	}

	return nil
}

func recordWant(name, rng string) error {
	got, err := graph.Load(".")
	if err == nil {
		// One write, so that a stopped run never lists the name without its range.
		err = config.SetRange(".", name, rng, got.Roots...)
	}

	if err != nil {
		return fetch.Fail(fetch.ErrRefused, err.Error()) //nolint:wrapcheck // worded by fetch
	}

	return nil
}

// sayHeld names the newer version when a range already in rtly.toml keeps rtly add from it.
func sayHeld(
	ctx context.Context, deps env, client *fetch.Client, asked, version, rng string,
) error {
	typed, err := parseRequest(asked)
	if err != nil {
		return err
	}

	if typed.exact != "" || typed.rng != "" || rng == "" {
		return nil
	}

	owner, name := lock.SplitName(typed.name)
	spec := fetch.Spec{Owner: owner, Name: name, Version: ""}

	latest, err := client.Resolve(ctx, spec)
	if errors.Is(err, fetch.ErrRefused) {
		return nil
	}

	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	_, err = holdBack(ctx, deps, client, spec, rng, version, latest)

	return err
}

// askedNewest names the packages typed with @latest.
func askedNewest(specs []string) []string {
	var out []string

	for _, text := range specs {
		base, found := strings.CutSuffix(text, "@latest")
		if !found {
			continue
		}

		want, err := parseRequest(base)
		if err == nil {
			out = append(out, want.name)
		}
	}

	return out
}

type newestKey struct{}

func withNewest(ctx context.Context, specs []string) context.Context {
	return context.WithValue(ctx, newestKey{}, askedNewest(specs))
}

func planFor(ctx context.Context, client *fetch.Client, asked string) (string, request, error) {
	names, given := ctx.Value(newestKey{}).([]string)

	typed, err := parseRequest(asked)
	if given && err == nil && slices.Contains(names, typed.name) {
		return planNewest(ctx, client, asked)
	}

	return planAdd(ctx, client, asked)
}

// planNewest takes the newest version, and moves a range in rtly.toml that does not allow it.
func planNewest(ctx context.Context, client *fetch.Client, text string) (string, request, error) {
	want, err := parseRequest(text)
	if err != nil {
		return "", want, err
	}

	ranges, err := projectRanges()
	if err != nil {
		return "", want, err
	}

	rng := ranges[want.name]
	if rng == "" || want.exact != "" || want.rng != "" {
		return planAdd(ctx, client, text)
	}

	owner, name := lock.SplitName(want.name)

	latest, err := client.Resolve(ctx, fetch.Spec{Owner: owner, Name: name, Version: ""})
	if err != nil {
		return "", want, err //nolint:wrapcheck // worded by fetch
	}

	want.rng = rng

	if !constraint.Match(rng, latest) {
		want.rng = pinOf(rng, latest)
		if want.rng == "" {
			want.rng = "^" + latest
		}
	}

	return want.name + "@" + latest, want, nil
}

// planAdd turns a request into the spec to install and the range rtly.toml keeps.
func planAdd(ctx context.Context, client *fetch.Client, text string) (string, request, error) {
	want, err := parseRequest(text)
	if err != nil {
		return "", want, err
	}

	ranges, err := projectRanges()
	if err != nil {
		return "", want, err
	}

	if want.exact != "" {
		if pin := "=" + want.exact; constraint.Check(pin) == nil {
			want.rng = pin
		}

		return text, want, nil
	}

	if want.rng == "" {
		want.rng = ranges[want.name]
	}

	if want.rng == "" {
		return text, want, nil
	}

	if held, pinned := constraint.Pinned(want.rng); pinned {
		return want.name + "@" + held, want, nil
	}

	owner, name := lock.SplitName(want.name)

	version, err := client.ResolveRange(
		ctx,
		fetch.Spec{Owner: owner, Name: name, Version: ""},
		want.rng,
	)
	if err != nil {
		return "", want, err //nolint:wrapcheck // worded by fetch
	}

	return want.name + "@" + version, want, nil
}
