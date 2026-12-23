package main

import (
	"context"
	"io"
	"strings"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/constraint"
	"github.com/rattlery/rtly/internal/fetch"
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

func recordAdded(out io.Writer, res *fetch.Result, rng string) error {
	err := recordAdd(out, res)
	if err != nil {
		return err
	}

	err = config.SetRange(".", res.Name, rng)
	if err != nil {
		return fetch.Fail(fetch.ErrRefused, err.Error()) //nolint:wrapcheck // worded by fetch
	}

	return nil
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

	if want.rng == "" {
		kept := ranges[want.name]
		if want.exact == "" || constraint.Match(kept, want.exact) {
			want.rng = kept
		}
	}

	if want.rng == "" || want.exact != "" {
		return text, want, nil
	}

	owner, name, _ := strings.Cut(want.name, "/")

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
