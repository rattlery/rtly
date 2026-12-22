package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

const unknownLicense = "unknown"

func licensesCmd(_ context.Context, deps env, args []string) error {
	if len(args) > 0 {
		entry, _ := docFor(cmdLicenses)

		return usageError(extraMessage(entry))
	}

	got, err := loadGraph()
	if err != nil {
		return err
	}

	groups := map[string][]string{}

	for _, row := range listRows(&got) {
		license := row.License
		if license == "" {
			license = unknownLicense
		}

		groups[license] = append(groups[license], row.Name+" "+row.Version)
	}

	deps.put("licenses", groups)

	if deps.reply != nil {
		return nil
	}

	if len(groups) == 0 {
		say.Printf(deps.stdout, "No packages in rtly.lock: %s.\n", noLockHint)

		return nil
	}

	names := make([]string, 0, len(groups))
	for name := range groups {
		names = append(names, name)
	}

	slices.Sort(names)

	for _, name := range names {
		say.Printf(deps.stdout, "%s\n  %s\n", name, strings.Join(groups[name], "\n  "))
	}

	if len(groups[unknownLicense]) > 0 {
		say.Printf(
			deps.stdout,
			"Run rtly fetch first: the licence of a package that is not installed is unknown.\n",
		)
	}

	return nil
}

type sbomHash struct {
	Alg     string `json:"alg"`
	Content string `json:"content"`
}

type sbomLicense struct {
	Expression string `json:"expression"`
}

type sbomComponent struct {
	Type     string        `json:"type"`
	Ref      string        `json:"bom-ref"` //nolint:tagliatelle // the CycloneDX name
	Name     string        `json:"name"`
	Version  string        `json:"version,omitempty"`
	Purl     string        `json:"purl,omitempty"`
	Hashes   []sbomHash    `json:"hashes,omitempty"`
	Licenses []sbomLicense `json:"licenses,omitempty"`
}

type sbomDependency struct {
	Ref       string   `json:"ref"`
	DependsOn []string `json:"dependsOn"`
}

type sbomMetadata struct {
	Component sbomComponent `json:"component"`
}

type sbom struct {
	Format       string           `json:"bomFormat"`
	Spec         string           `json:"specVersion"`
	Version      int              `json:"version"`
	Metadata     sbomMetadata     `json:"metadata"`
	Components   []sbomComponent  `json:"components"`
	Dependencies []sbomDependency `json:"dependencies"`
}

func purl(name, version string) string { return "pkg:generic/" + name + "@" + version }

func buildSBOM(project string, file lock.File, got *graph.Graph) sbom {
	root := sbomComponent{
		Type: "application", Ref: project, Name: project,
		Version: "", Purl: "", Hashes: nil, Licenses: nil,
	}
	out := sbom{
		Format: "CycloneDX", Spec: "1.6", Version: 1,
		Metadata:     sbomMetadata{Component: root},
		Components:   []sbomComponent{},
		Dependencies: []sbomDependency{},
	}
	ref := func(name string) string { return purl(name, got.Nodes[name].Version) }
	refs := func(names []string) []string {
		list := []string{}

		for _, name := range names {
			if _, found := got.Nodes[name]; found {
				list = append(list, ref(name))
			}
		}

		return list
	}

	out.Dependencies = append(
		out.Dependencies,
		sbomDependency{Ref: project, DependsOn: refs(got.Roots)},
	)

	for _, row := range listRows(got) {
		pkg, _ := file.Find(row.Name)
		part := sbomComponent{
			Type: "library", Ref: ref(row.Name), Name: row.Name, Version: row.Version,
			Purl: ref(row.Name),
			Hashes: []sbomHash{
				{Alg: "SHA-256", Content: strings.TrimPrefix(pkg.SHA256, "sha256:")},
			},
			Licenses: nil,
		}

		if row.License != "" {
			part.Licenses = []sbomLicense{{Expression: row.License}}
		}

		out.Components = append(out.Components, part)
		out.Dependencies = append(out.Dependencies, sbomDependency{
			Ref: part.Ref, DependsOn: refs(got.Nodes[row.Name].Deps),
		})
	}

	return out
}

func sbomCmd(_ context.Context, deps env, args []string) error {
	if len(args) > 0 {
		entry, _ := docFor(cmdSBOM)

		return usageError(extraMessage(entry))
	}

	err := needLock()
	if err != nil {
		return err
	}

	file, err := lock.Read(".")
	if err != nil {
		return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	got, err := loadGraph()
	if err != nil {
		return err
	}

	for name, node := range got.Nodes {
		if !node.Installed {
			deps.errlog.Printf(
				"warning: %s is not installed, so its licence and needs are left out",
				name,
			)
		}
	}

	dir, err := os.Getwd()
	if err != nil {
		dir = "project"
	}

	return printJSON(deps.stdout, buildSBOM(filepath.Base(dir), file, &got))
}
