package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

type functionHit struct {
	Package      string `json:"package"`
	Version      string `json:"version"`
	Library      string `json:"library,omitempty"`
	Function     string `json:"function"`
	Kind         string `json:"kind,omitempty"`
	Signature    string `json:"signature,omitempty"`
	Contract     string `json:"contract,omitempty"`
	Status       string `json:"status,omitempty"`
	URL          string `json:"url,omitempty"`
	FullContract string `json:"full_contract,omitempty"` //nolint:tagliatelle // the hub names this field
	Proved       bool   `json:"proved"`
	unlisted     bool
}

type functionsReply struct {
	Note      string        `json:"note,omitempty"`
	Functions []functionHit `json:"functions"`
	Total     int           `json:"total"`
	AnyWord   bool          `json:"any_word"` //nolint:tagliatelle // the hub names this field
}

func functionHits(
	ctx context.Context, client *fetch.Client, query string, limit int,
) (functionsReply, error) {
	all := functionsReply{Note: "", Functions: []functionHit{}, Total: 0, AnyWord: false}

	for page := 1; page <= searchPages; page++ {
		body, err := client.SearchFunctions(ctx, query, page)
		if err != nil {
			return all, err //nolint:wrapcheck // worded by fetch
		}

		var reply functionsReply

		err = json.Unmarshal(body, &reply)
		if err != nil {
			return all, fmt.Errorf(
				"%w: the hub sent a search reply rtly cannot read", fetch.ErrNetwork,
			)
		}

		all.Total, all.AnyWord, all.Note = reply.Total, reply.AnyWord, reply.Note
		all.Functions = append(all.Functions, reply.Functions...)

		if len(reply.Functions) == 0 || len(all.Functions) >= min(limit, all.Total) {
			break
		}
	}

	if limit > 0 && len(all.Functions) > limit {
		all.Functions = all.Functions[:limit]
	}

	return all, nil
}

func searchFunctions(
	ctx context.Context, deps env, client *fetch.Client, request *searchRequest,
) error {
	reply, err := functionHits(ctx, client, request.query, request.limit)
	if err != nil {
		return err
	}

	if request.asJSON {
		return printJSON(deps.stdout, reply)
	}

	if len(reply.Functions) == 0 {
		say.Printf(deps.stdout, "No functions match %q.\n", request.query)

		return nil
	}

	if reply.Note != "" {
		say.Printf(deps.stdout, "%s\n", reply.Note)
	}

	if reply.AnyWord {
		say.Printf(deps.stdout, "No function has every word, so these have some of them.\n")
	}

	markUnlisted(ctx, client, reply.Functions)

	for i := range reply.Functions {
		printFunction(deps, &reply.Functions[i])
	}

	if reply.Total > len(reply.Functions) {
		say.Printf(
			deps.stdout, "Showing %d of %d matches. Add --limit %d to see them all.\n",
			len(reply.Functions), reply.Total, reply.Total,
		)
	}

	return nil
}

// A hit without a property has no status, so its version's claims say whether a run listed them.
func markUnlisted(ctx context.Context, client *fetch.Client, hits []functionHit) {
	seen := map[string]bool{}

	for i := range hits {
		hit := &hits[i]
		if hit.Status != "" || hit.Proved {
			hit.unlisted = diff.Unlisted([]string{hit.Status})

			continue
		}

		key := hit.Package + "/" + hit.Version

		found, ok := seen[key]
		if !ok {
			found = unlisted(claimsAt(ctx, client, hit.Package, hit.Version))
			seen[key] = found
		}

		hit.unlisted = found
	}
}

func printFunction(deps env, hit *functionHit) {
	name := hit.Function
	if hit.Library != "" {
		name = hit.Library + "::" + name
	}

	say.Printf(deps.stdout, "%s  %s\n", hit.Package, hit.Version)

	for _, text := range []string{name, hit.Signature, hit.Contract} {
		if text != "" {
			say.Printf(deps.stdout, "    %s\n", strings.ReplaceAll(text, "\n", "\n    "))
		}
	}

	status := hit.Status
	switch {
	case hit.Proved:
		status = tierProved
	case hit.unlisted:
		status = wordNotYet
	case status == "":
		status = "not proved"
	default:
	}

	say.Printf(deps.stdout, "    Proof: %s.\n", status)

	if hit.FullContract != "" {
		say.Printf(deps.stdout, "    Full contract: %s\n", hit.FullContract)
	}
}

func (f *functionHit) UnmarshalJSON(data []byte) error {
	type plain functionHit

	err := json.Unmarshal(data, (*plain)(f))
	f.Package = lock.Moved(f.Package)

	return err //nolint:wrapcheck // worded by the caller
}
