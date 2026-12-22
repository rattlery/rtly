package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/rattlery/rtly/internal/doctor"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

const (
	flagJSON       = "--json"
	siteURL        = "https://rattlery.dev/packages/"
	maxDepsArchive = 32 << 20
)

type infoVersion struct {
	Version   string `json:"version"`
	Published string `json:"published"`
	Yanked    bool   `json:"yanked"`
}

type infoDep struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type infoReply struct {
	standing

	Name         string        `json:"name"`
	Version      string        `json:"version"`
	Tier         string        `json:"tier"`
	Publisher    string        `json:"publisher"`
	Description  string        `json:"description"`
	License      string        `json:"license"`
	Repository   string        `json:"repository"`
	Page         string        `json:"page"`
	Note         string        `json:"note"`
	CheckedAt    string        `json:"checked_at"`   //nolint:tagliatelle // as the hub names it
	CheckReason  string        `json:"check_reason"` //nolint:tagliatelle // two words
	Libraries    []hubLibrary  `json:"libraries"`
	Unproved     []string      `json:"unproved_modules"` //nolint:tagliatelle // as the hub names it
	Dependencies []infoDep     `json:"dependencies"`
	Versions     []infoVersion `json:"versions"`
	CheckProved  int           `json:"check_proved"` //nolint:tagliatelle // two words
	CheckTotal   int           `json:"check_total"`  //nolint:tagliatelle // two words
	Axioms       int           `json:"axioms"`
	Holes        int           `json:"holes"`
}

func printJSON(out io.Writer, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err //nolint:wrapcheck // a plain value always encodes
	}

	say.Printf(out, "%s\n", data)

	return nil
}

func infoCmd(ctx context.Context, deps env, args []string) error {
	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	args, asJSON := takeJSON(args)
	if len(args) != 1 {
		return usageError(
			"info takes one package. Usage: rtly info <owner/name[@version]> [--json]",
		)
	}

	res, err := client.Info(ctx, ".", args[0])
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	reply := describe(ctx, client, &res)

	if asJSON {
		return printJSON(deps.stdout, reply)
	}

	printInfo(deps.stdout, &reply)

	doubts, err := client.Doubts(ctx, res.Name, res.Version)
	if err != nil {
		say.Printf(
			deps.stdout,
			"Warning: could not check %s %s for a failed re-check.\n",
			res.Name,
			res.Version,
		)
	}

	for _, doubt := range doubts {
		say.Printf(deps.stdout, "Warning: %s %s is %s\n", res.Name, res.Version, doubt)
	}

	return nil
}

func describe(ctx context.Context, client *fetch.Client, res *fetch.Result) infoReply {
	reply := infoReply{ //nolint:exhaustruct_v5 // the rest comes from the hub's package page
		Name: res.Name, Version: res.Version, Tier: res.Tier, Publisher: res.Publisher,
		standing: standingOf(res.Tier, "", nil),
	}

	if client.HubURL == doctor.DefaultAPI {
		reply.Page = siteURL + res.Name
	}

	if res.Imported {
		reply.Trust = trustWord(viaImport)
	}

	doc, err := readPackage(ctx, client, res.Name)
	if err != nil {
		reply.Note = "the hub's package page could not be read: " + err.Error()

		return reply
	}

	ver := doc.version(res.Version)
	via := ver.Via

	if res.Imported {
		via = viaImport
	}

	reply.standing = standingOf(ver.Tier, via, ver.Recheck)
	reply.Description, reply.License, reply.Repository = doc.Description, doc.License, doc.Repository
	reply.Libraries, reply.Unproved = ver.Libraries, ver.Claims.Unproved
	reply.Axioms, reply.Holes = ver.Claims.Axioms, ver.Claims.Holes

	if check := ver.Recheck; check != nil {
		reply.CheckedAt, reply.CheckReason = check.CheckedAt, check.Reason
		reply.CheckProved, reply.CheckTotal = check.Proved, check.Total
	}

	for i := range doc.Versions {
		each := &doc.Versions[i]

		reply.Versions = append(reply.Versions, infoVersion{
			Version: each.Version, Published: each.Published, Yanked: each.Yanked,
		})
	}

	if ver.Size <= maxDepsArchive {
		reply.Dependencies = archiveDeps(ctx, client, res)
	}

	return reply
}

func archiveDeps(ctx context.Context, client *fetch.Client, res *fetch.Result) []infoDep {
	data, err := fetch.Download(ctx, client, strings.TrimPrefix(res.SHA256, "sha256:"))
	if err != nil {
		return nil
	}

	dir, err := os.MkdirTemp("", "rtly-info-*")
	if err != nil {
		return nil
	}

	defer func() { _ = os.RemoveAll(dir) }() //nolint:errcheck // a temporary folder

	owner, name, _ := strings.Cut(res.Name, "/")

	err = fetch.Extract(data, filepath.Join(dir, ".rtly", "pkgs", owner, name, res.Version))
	if err != nil {
		return nil
	}

	found, listed := graph.ManifestDeps(
		dir,
		&lock.Package{ //nolint:exhaustruct_v5 // only these locate it
			Name: res.Name, Version: res.Version,
		},
	)
	if !listed {
		return nil
	}

	out := make([]infoDep, 0, len(found))
	for _, dep := range found {
		out = append(out, infoDep(dep))
	}

	return out
}

func unprovedText(modules []string) string {
	names := make([]string, len(modules))
	for idx, module := range modules {
		names[idx] = module
		if library, whole := strings.CutSuffix(module, "::*"); whole {
			names[idx] = library + " (whole library)"
		}
	}

	return strings.Join(names, ", ")
}

func printInfo(out io.Writer, reply *infoReply) {
	say.Printf(out, "%s@%s\n", reply.Name, reply.Version)

	if reply.Description != "" {
		say.Printf(out, "%s\n", reply.Description)
	}

	line := func(label, value string) {
		if value != "" {
			say.Printf(out, "%s: %s\n", label, value)
		}
	}

	line("Proof", reply.Proof)

	for _, lib := range reply.Libraries {
		say.Printf(out, "  %s: %d of %d proved\n", lib.Name, lib.Proved, lib.Total)
	}

	if len(reply.Unproved) > 0 {
		line("  Unproved modules", unprovedText(reply.Unproved))
	}

	if reply.Axioms+reply.Holes > 0 {
		say.Printf(out, "  %d axioms, %d holes\n", reply.Axioms, reply.Holes)
	}

	line("Trust", reply.Trust)
	line("Re-check", recheckLine(reply))
	line("Publisher", reply.Publisher)
	line("Licence", reply.License)
	line("Dependencies", depsLine(reply.Dependencies))

	if len(reply.Versions) > 0 {
		say.Printf(out, "Versions:\n")
	}

	for _, ver := range reply.Versions {
		published, _, _ := strings.Cut(ver.Published, "T")
		mark := ""

		if ver.Yanked {
			mark = "  yanked"
		}

		say.Printf(out, "  %s  %s%s\n", ver.Version, published, mark)
	}

	line("Repository", reply.Repository)
	line("Page", reply.Page)
	line("Note", reply.Note)
}

func recheckLine(reply *infoReply) string {
	text := reply.Recheck

	if reply.CheckTotal > 0 {
		text += fmt.Sprintf(" (%d of %d properties)", reply.CheckProved, reply.CheckTotal)
	}

	if reply.CheckReason != "" {
		text += ": " + reply.CheckReason
	}

	return text
}

func depsLine(found []infoDep) string {
	switch {
	case found == nil:
		return "not read"
	case len(found) == 0:
		return "none"
	}

	names := make([]string, 0, len(found))
	for _, dep := range found {
		names = append(names, dep.Name+"@"+dep.Version)
	}

	return strings.Join(names, ", ")
}
