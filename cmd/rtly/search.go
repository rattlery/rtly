package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
	"golang.org/x/sync/errgroup"
)

const searchReads = 4

type searchHit struct {
	standing

	check *rowRecheck

	Owner       string `json:"owner"`
	Name        string `json:"name"`
	Package     string `json:"package"`
	Description string `json:"description"`
	Latest      string `json:"latest"`
	Contracts   string `json:"contracts,omitempty"`

	Deprecated *hubDeprecation `json:"deprecated,omitempty"`

	Tier      string `json:"tier"`
	counts    string
	via       string
	disputed  string
	unchecked int
}

type searchReply struct {
	DidYouMean string      `json:"did_you_mean,omitempty"` //nolint:tagliatelle // two words
	Packages   []searchHit `json:"packages"`
	Total      int         `json:"total"`
	AnyWord    bool        `json:"any_word"` //nolint:tagliatelle // the hub names this field
}

// hubRows holds only the hub fields rtly uses, so a new one cannot clash with rtly's own words.
type hubRows struct {
	DidYouMean string   `json:"did_you_mean"` //nolint:tagliatelle // the hub names this field
	Packages   []hubRow `json:"packages"`
	Total      int      `json:"total"`
	AnyWord    bool     `json:"any_word"` //nolint:tagliatelle // the hub names this field
}

type hubRow struct {
	Owner       string `json:"owner"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Latest      string `json:"latest"`
	Tier        string `json:"tier"`
	Contracts   string `json:"contracts"`

	Deprecated *hubDeprecation `json:"deprecated"`
	Recheck    *rowRecheck     `json:"latest_recheck"` //nolint:tagliatelle // the hub names this field

	Repository string        `json:"repository"`
	Via        string        `json:"via"`
	Disputed   string        `json:"disputed"`
	Properties hubProperties `json:"properties"`
}

type rowRecheck struct { //nolint:govet // the embedded type must be listed first
	hubRecheck

	// Nil from a hub that does not say it.
	Signed *bool `json:"signed"`
}

type hubProperties struct {
	Proved   int `json:"proved"`
	Stated   int `json:"stated_only"` //nolint:tagliatelle // the hub names this field
	Unproved int `json:"unproved"`
}

func (p hubProperties) unchecked() int {
	if p.Proved+p.Unproved > 0 {
		return 0
	}

	return p.Stated
}

// The hub leaves github.com/ out for a build whose version it does not read as new.
func (r *hubRows) UnmarshalJSON(data []byte) error {
	type plain hubRows

	err := json.Unmarshal(data, (*plain)(r))

	for i := range r.Packages {
		row := &r.Packages[i]
		row.Owner, _ = lock.SplitName(lock.Moved(row.Owner + "/" + row.Name))
	}

	return err //nolint:wrapcheck // worded by the caller
}

const (
	flagLimit      = "--limit"
	flagFunctions  = "--functions"
	searchFlagArgs = 4
	searchPages    = 100
	searchUsage    = "Usage: rtly search <words> [--functions] [--limit N] [--json] [--offline]"
)

type searchRequest struct {
	query     string
	limit     int
	asJSON    bool
	functions bool
}

func searchQuery(args []string) (searchRequest, error) {
	var none searchRequest

	// What follows -- is searched for, however it looks.
	var words []string
	if end := slices.Index(args, dashes); end >= 0 {
		args, words = args[:end], args[end+1:]
	}

	args, asJSON := takeJSON(args)
	functions := slices.Contains(args, flagFunctions)
	args = slices.DeleteFunc(
		slices.Clone(args),
		func(arg string) bool { return arg == flagFunctions },
	)

	args, text, err := takeFlag(args, flagLimit)
	if err != nil {
		return none, usageError(flagLimit + " needs a number. " + searchUsage)
	}

	limit := 0
	if text != "" {
		limit, err = strconv.Atoi(text)
		if err != nil || limit < 1 {
			return none, usageError(flagLimit + " needs a number above 0. " + searchUsage)
		}
	}

	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			return none, usageError("unknown flag " + arg + ". " + searchUsage)
		}
	}

	query := strings.Join(append(args, words...), " ")
	if query == "" {
		return none, usageError("search needs a word to search for. " + searchUsage)
	}

	return searchRequest{query: query, limit: limit, asJSON: asJSON, functions: functions}, nil
}

func searchHits(
	ctx context.Context, client *fetch.Client, query string, limit int,
) (searchReply, error) {
	all := searchReply{Packages: []searchHit{}, Total: 0, DidYouMean: "", AnyWord: false}

	for page := 1; page <= searchPages; page++ {
		body, err := client.Search(ctx, query, page)
		if err != nil {
			return all, err //nolint:wrapcheck // worded by fetch
		}

		var reply hubRows

		err = json.Unmarshal(body, &reply)
		if err != nil {
			return all, fmt.Errorf(
				"%w: the hub sent a search reply rtly cannot read", fetch.ErrNetwork,
			)
		}

		all.Total, all.AnyWord = reply.Total, reply.AnyWord

		all.DidYouMean = lock.Moved(reply.DidYouMean)
		for i := range reply.Packages {
			row := &reply.Packages[i]
			all.Packages = append(all.Packages, searchHit{
				standing: standing{}, //nolint:exhaustruct_v5 // vouch fills it
				Owner:    row.Owner, Name: row.Name, Package: row.Owner + "/" + row.Name,
				Description: row.Description,
				Latest:      row.Latest, Contracts: row.Contracts, Tier: row.Tier,
				Deprecated: row.Deprecated, counts: "", unchecked: row.Properties.unchecked(),
				via: row.Via, disputed: row.Disputed, check: row.Recheck,
			})
		}

		if len(reply.Packages) == 0 || len(all.Packages) >= min(limit, all.Total) {
			break
		}
	}

	if limit > 0 && len(all.Packages) > limit {
		all.Packages = all.Packages[:limit]
	}

	return all, nil
}

func suggest(ctx context.Context, client *fetch.Client, query string, reply *searchReply) {
	if len(reply.Packages) > 0 || reply.DidYouMean != "" {
		return
	}

	if near := nearAmong(ctx, client, query); len(near) > 0 {
		reply.DidYouMean = near[0]
	}
}

func printHits(out io.Writer, reply *searchReply) {
	for i := range reply.Packages {
		pkg := &reply.Packages[i]

		proof, contracts := pkg.Proof, pkg.Contracts
		if total, none := noneProved(contracts); none && pkg.unchecked == 0 &&
			strings.HasPrefix(proof, "Proved") {
			proof, contracts = "none of "+total+" functions has a proved contract", ""
		}

		got := pkg.standing
		got.Recheck += pkg.counts

		beside := ""
		if proof != got.Proof && allProved(got.Recheck) {
			beside = ", " + proof
		} else {
			got.Proof = proof
		}

		status, _ := statusOf(got, pkg.Trust)

		more := ""
		if pkg.unchecked > 0 {
			more = ", " + diff.Unchecked(pkg.unchecked)
		} else if contracts != "" {
			more = ", proved contracts: " + contracts
		}

		say.Printf(out, "%s/%s %s  %s%s%s\n", pkg.Owner, pkg.Name, pkg.Latest, status, beside, more)

		if text := shownDescription(pkg.Description); text != "" {
			say.Printf(out, "    %s\n", text)
		}

		printDeprecation(out, "    ", pkg.Deprecated)
	}
}

func noneProved(contracts string) (string, bool) {
	rest, none := strings.CutPrefix(contracts, "0 of ")
	total, _, _ := strings.Cut(rest, " ")

	return total, none && total != "0"
}

func needsSearchNetwork(err error) error {
	if !errors.Is(err, fetch.ErrNotSaved) {
		return err
	}

	return fetch.Fail( //nolint:wrapcheck // worded here
		fetch.ErrNetwork,
		"search needs the network. Offline it can only repeat a search made here before, "+
			"and none is saved for these words",
	)
}

func searchCmd(ctx context.Context, deps env, args []string) error {
	request, err := searchQuery(args)
	if err != nil {
		return err
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	release := warnAfter(client)
	defer release()

	if request.functions {
		return needsSearchNetwork(searchFunctions(ctx, deps, client, &request))
	}

	reply, err := searchHits(ctx, client, request.query, request.limit)
	if err != nil {
		offerSavedSearch(ctx, deps, client, request.query, err)

		return needsSearchNetwork(err)
	}

	vouch(ctx, client, reply.Packages)

	suggest(ctx, client, request.query, &reply)

	if request.asJSON {
		return printJSON(deps.stdout, reply)
	}

	if len(reply.Packages) == 0 {
		say.Printf(
			deps.stdout,
			"No packages match %q. Try fewer or shorter words.\n",
			request.query,
		)

		if reply.DidYouMean != "" {
			say.Printf(deps.stdout, "Did you mean %s?\n", reply.DidYouMean)
		}

		return nil
	}

	if reply.AnyWord {
		say.Printf(deps.stdout, "No package has every word, so these have some of them.\n")
	}

	printHits(deps.stdout, &reply)

	if reply.Total > len(reply.Packages) {
		say.Printf(
			deps.stdout, "%d of %d matches. All: --limit %d\n",
			len(reply.Packages), reply.Total, reply.Total,
		)
	}

	return nil
}

func offerSavedSearch(
	ctx context.Context, deps env, client *fetch.Client, query string, failed error,
) {
	if client.Offline || !errors.Is(failed, fetch.ErrNetwork) {
		return
	}

	client.Offline, client.Notes, client.Warnings = true, nil, nil
	defer func() { client.Offline = false }()

	_, err := client.Search(ctx, query, 1)
	if err != nil {
		return
	}

	say.Printf(deps.errlog.Writer(),
		"This search is saved here: rtly search %s --offline repeats it.\n", query)
}

func vouch(ctx context.Context, client *fetch.Client, hits []searchHit) {
	var group errgroup.Group

	group.SetLimit(searchReads)

	for i := range hits {
		group.Go(func() error {
			hit := &hits[i]
			ver, err := latestOf(ctx, client, hit)

			tier, via, check := hit.Tier, "", (*hubRecheck)(nil)
			if err == nil && ver.Tier != "" {
				tier, via = ver.Tier, ver.Via
				check = counted(tier, via, ver.Disputed, ver.Recheck)
			}

			hit.standing = standingOf(tier, via, check)
			noteUnsigned(ctx, client, hit)
			hit.Trust = shownTrust(hit.Trust, hit.standing)
			hit.counts = provedCount(hit.standing, check)

			if errors.Is(err, fetch.ErrNetwork) {
				hit.Proof, hit.Recheck = wordNotAsked, wordNotAsked
			}

			if via == viaImport {
				hit.Tier = fetch.TierImported
			}

			return nil
		})
	}

	_ = group.Wait() //nolint:errcheck // a failed read falls back to the search row
}

// latestOf is the latest version as the row says it, or else as the package answer does.
func latestOf(ctx context.Context, client *fetch.Client, hit *searchHit) (hubVersion, error) {
	if hit.check != nil && hit.via != "" && hit.Tier != "" {
		//nolint:exhaustruct_v5 // all that a row of search is judged by
		return hubVersion{
			Tier: hit.Tier, Via: hit.via, Disputed: hit.disputed, Recheck: &hit.check.hubRecheck,
		}, nil
	}

	doc, err := readPackage(ctx, client, hit.Owner+"/"+hit.Name)

	return doc.version(hit.Latest), err
}

func noteUnsigned(ctx context.Context, client *fetch.Client, hit *searchHit) {
	if hit.check == nil || hit.check.Signed == nil {
		enforce(ctx, client, hit.Owner+"/"+hit.Name, hit.Latest, &hit.standing)
	} else if !*hit.check.Signed && allProved(hit.Recheck) {
		hit.Note = fetch.UnsignedNote
	}
}
