package lsp

import (
	"cmp"
	"context"
	"encoding/json"
	"strings"
)

const (
	commandWhy      = "rattlery.server.why"
	commandOutdated = "rattlery.server.outdated"
	titleWhy        = "Why is this package here"
	titleOutdated   = "What is outdated"
)

type whyReply struct {
	Error   json.RawMessage `json:"error"`
	Package string          `json:"package"`
	Paths   [][]string      `json:"paths"`
	Unread  []string        `json:"unread"`
	Direct  bool            `json:"direct"`
}

type outdatedPackage struct {
	Name    string `json:"name"`
	Current string `json:"current"`
	Wanted  string `json:"wanted"`
	Latest  string `json:"latest"`
	Kind    string `json:"kind"`
	Note    string `json:"note"`
	State   string `json:"state"`
}

type outdatedReply struct {
	Error    json.RawMessage   `json:"error"`
	Packages []outdatedPackage `json:"packages"`
	Unread   []string          `json:"unread"`
}

// why answers with a page of the chains that pull one package in, or with rtly's own failure.
func (s *Server) why(ctx context.Context, raw json.RawMessage) (any, error) {
	params, dir, err := s.asked(raw)
	if err != nil {
		return nil, err
	}

	names := params.Arguments[0].Packages
	if len(names) != 1 || strings.HasPrefix(names[0], "-") {
		return nil, &Error{Code: codeInvalidParams, Message: "name one package"}
	}

	reply, err := s.Child.Run(ctx, dir, "why", names[0])
	if err != nil {
		return nil, err
	}

	var got whyReply

	err = json.Unmarshal(reply, &got)
	if err != nil || got.Error != nil {
		return reply, nil //nolint:nilerr // a failure of rtly is its reply
	}

	return whyPage(&got), nil
}

func whyPage(got *whyReply) Page {
	var nodes []Node

	if got.Direct {
		nodes = append(nodes, row("direct", plain(got.Package), "a direct dependency"))
	}

	for _, path := range got.Paths {
		if len(path) > 1 {
			chain := plain(strings.Join(path, " -> "))
			nodes = append(nodes, row(chain, chain, ""))
		}
	}

	return pageOf(titleWhy, unsaid(
		"A chain may be missing: what these packages need could not be read: ", got.Unread,
	), nodes...)
}

// outdated answers with a page of the packages that have something newer or a warning.
func (s *Server) outdated(ctx context.Context, raw json.RawMessage) (any, error) {
	_, dir, err := s.asked(raw)
	if err != nil {
		return nil, err
	}

	reply, err := s.Child.Run(ctx, dir, "outdated")
	if err != nil {
		return nil, err
	}

	var got outdatedReply

	err = json.Unmarshal(reply, &got)
	if err != nil || got.Error != nil {
		return reply, nil //nolint:nilerr // a failure of rtly is its reply
	}

	return outdatedPage(got.Packages, got.Unread), nil
}

// unsaid names the packages that rtly could not ask about, or is "" for none.
func unsaid(what string, names []string) string {
	if len(names) == 0 {
		return ""
	}

	quoted := make([]string, 0, len(names))
	for _, name := range names {
		quoted = append(quoted, code(name))
	}

	return what + strings.Join(quoted, ", ") + "."
}

func outdatedPage(packages []outdatedPackage, unread []string) Page {
	missed := unsaid(
		"It is unknown whether these are deprecated, as their package page could not be read: ",
		unread,
	)

	if len(packages) == 0 {
		return pageOf(titleOutdated, cmp.Or(missed, "Up to date: nothing newer to install."))
	}

	nodes := make([]Node, 0, len(packages))

	for index := range packages {
		one := &packages[index]
		said := []string{one.Current}

		if one.Latest != one.Current {
			said = []string{one.Current, "wanted " + one.Wanted, "latest " + one.Latest}
		}

		for _, more := range []string{one.Kind, one.Note, one.State} {
			if more != "" {
				said = append(said, more)
			}
		}

		nodes = append(
			nodes,
			row(plain(one.Name), plain(one.Name), plain(strings.Join(said, ", "))),
		)
	}

	return pageOf(titleOutdated, missed, nodes...)
}
