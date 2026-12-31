package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
)

type hubLibrary struct {
	Name   string `json:"name"`
	Proved int    `json:"proved"`
	Total  int    `json:"total"`
}

type hubClaims struct {
	CompilerHash string `json:"compiler_hash"` //nolint:tagliatelle // the hub names this field

	Unproved []string `json:"unproved_modules"` //nolint:tagliatelle // the hub names this field
	Axioms   int      `json:"axioms"`
	Holes    int      `json:"holes"`
}

type hubVersion struct {
	Recheck   *hubRecheck  `json:"recheck"`
	Version   string       `json:"version"`
	Tier      string       `json:"tier"`
	Via       string       `json:"via"`
	Disputed  string       `json:"disputed"`
	Publisher string       `json:"publisher"`
	Published string       `json:"published"`
	Libraries []hubLibrary `json:"libraries"`
	Claims    hubClaims    `json:"claims"`
	Size      int64        `json:"size"`
	Public    int          `json:"public_functions"`          //nolint:tagliatelle // the hub names this field
	Covered   int          `json:"proved_contract_functions"` //nolint:tagliatelle // the hub names this field
	Yanked    bool         `json:"yanked"`
}

type hubDeprecation struct {
	Message   string `json:"message"`
	Successor string `json:"successor"`
}

func (d *hubDeprecation) UnmarshalJSON(data []byte) error {
	type plain hubDeprecation

	err := json.Unmarshal(data, (*plain)(d))
	d.Successor = lock.Moved(d.Successor)

	return err //nolint:wrapcheck // worded by the caller
}

type hubPackage struct {
	Deprecated  *hubDeprecation `json:"deprecated"`
	Description string          `json:"description"`
	Repository  string          `json:"repository"`
	License     string          `json:"license"`
	Latest      string          `json:"latest"`
	Versions    []hubVersion    `json:"versions"`
}

func (p *hubPackage) version(want string) hubVersion {
	for i := range p.Versions {
		if p.Versions[i].Version == want {
			return p.Versions[i]
		}
	}

	return hubVersion{} //nolint:exhaustruct_v5 // nothing is known about it
}

func readPackage(ctx context.Context, client *fetch.Client, full string) (hubPackage, error) {
	var doc hubPackage

	body, err := client.Package(ctx, full)
	if err != nil {
		return doc, err //nolint:wrapcheck // worded by fetch
	}

	err = json.Unmarshal(body, &doc)
	if err != nil {
		return doc, fmt.Errorf(
			"%w: the hub sent a package reply rtly cannot read",
			fetch.ErrNetwork,
		)
	}

	return doc, nil
}
