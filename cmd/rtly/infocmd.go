package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/doctor"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
	"golang.org/x/sync/errgroup"
)

const (
	flagJSON       = "--json"
	siteURL        = "https://rattlery.dev/packages/"
	maxDepsArchive = 32 << 20
	shownNames     = 8
	shownLibraries = 10
	functionPage   = 100
	functionPages  = 20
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

type infoFunction struct {
	Name   string `json:"name"`
	Proved int    `json:"proved"`
	Total  int    `json:"total"`
}

type infoReply struct {
	standing

	Name         string          `json:"name"`
	Version      string          `json:"version"`
	Tier         string          `json:"tier"`
	TrustTier    string          `json:"trust_tier"` //nolint:tagliatelle // the word min_tier takes
	Publisher    string          `json:"publisher"`
	Description  string          `json:"description"`
	Disputed     string          `json:"disputed,omitempty"`
	License      string          `json:"license"`
	Repository   string          `json:"repository"`
	Compiler     string          `json:"compiler_hash"`       //nolint:tagliatelle // as the hub names it
	CheckWith    string          `json:"check_compiler_hash"` //nolint:tagliatelle // as compiler_hash
	Page         string          `json:"page"`
	Note         string          `json:"note"`
	Deprecated   *hubDeprecation `json:"deprecated,omitempty"`
	Environment  *envReport      `json:"environment,omitempty"`
	Origin       string          `json:"origin,omitempty"`
	CheckedAt    string          `json:"checked_at"`   //nolint:tagliatelle // as the hub names it
	CheckReason  string          `json:"check_reason"` //nolint:tagliatelle // two words
	unreached    error
	refusal      string
	Libraries    []hubLibrary   `json:"libraries"`
	Unproved     []string       `json:"unproved_modules"`       //nolint:tagliatelle // as the hub names it
	Foreign      []string       `json:"foreign_code,omitempty"` //nolint:tagliatelle // two words
	Dependencies []infoDep      `json:"dependencies"`
	BuildCode    *core.Code     `json:"build_code,omitempty"` //nolint:tagliatelle // two words
	Versions     []infoVersion  `json:"versions"`
	Functions    []infoFunction `json:"functions,omitempty"`
	NoContract   []string       `json:"no_contract,omitempty"`     //nolint:tagliatelle // two words
	Public       int            `json:"public_functions"`          //nolint:tagliatelle // as the hub names it
	Covered      int            `json:"proved_contract_functions"` //nolint:tagliatelle // as the hub names it
	CheckProved  int            `json:"check_proved"`              //nolint:tagliatelle // two words
	CheckTotal   int            `json:"check_total"`               //nolint:tagliatelle // two words
	listedAll    bool
	unlisted     bool
	unread       bool
	Yanked       bool `json:"yanked"`
	Axioms       int  `json:"axioms"`
	Holes        int  `json:"holes"`
}

// infoJSON leaves out what only the package page says, so that an unread page reports no zeros.
func infoJSON(reply *infoReply) any {
	if !reply.unread {
		return reply
	}

	var out map[string]any

	data, _ := json.Marshal(reply) //nolint:errcheck,errchkjson // a plain value always encodes
	_ = json.Unmarshal(data, &out) //nolint:errcheck // just encoded

	for _, key := range []string{
		"public_functions", "proved_contract_functions", "check_proved", "check_total",
		"yanked", "axioms", "holes",
	} {
		delete(out, key)
	}

	return out
}

func printJSON(out io.Writer, value any) error {
	data, err := plainJSON(value, "  ")
	if err != nil {
		return err
	}

	say.Printf(say.Raw(out), "%s\n", say.JSON(data))

	return nil
}

// plainJSON leaves <, > and & as they are, so that a signature stays readable.
func plainJSON(value any, indent string) ([]byte, error) {
	var out bytes.Buffer

	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", indent)

	err := enc.Encode(value)
	if err != nil {
		return nil, err //nolint:wrapcheck // a plain value always encodes
	}

	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}

func installCommand(name, add string) string {
	if name == toolchain.Package {
		if agent.LocalCompiler() {
			return "rtly uses your own compiler: " + claims.SetOwn
		}

		return installToolchain
	}

	return "rtly add " + add
}

func infoCmd(ctx context.Context, deps env, args []string) error {
	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	args, asJSON := takeJSON(args)
	listAll := slices.Contains(args, flagFunctions)
	args = slices.DeleteFunc(
		slices.Clone(args),
		func(arg string) bool { return arg == flagFunctions },
	)

	if len(args) == 1 && strings.HasPrefix(args[0], "-") {
		return usageError("unknown flag " + args[0] + ". " + usageOf(cmdInfo))
	}

	if len(args) != 1 {
		return usageError(
			"info takes one package. Usage: rtly info <github.com/owner/name[@version]> [--functions] [--json]",
		)
	}

	spec := strings.TrimSuffix(args[0], "@latest")

	client.Reuse = true

	client.WarmSpec(ctx, ".", spec)

	res, err := client.Info(ctx, ".", spec)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	reply := describe(ctx, client, &res)
	reply.judge(res.SHA256)
	reply.BuildCode = buildOf(ctx, client, &res)

	if asJSON {
		reply.printDoubts(ctx, deps.errlog.Writer(), client, &res)

		return printInfoJSON(deps, &reply)
	}

	printInfo(deps.stdout, &reply)

	if listAll {
		printFunctions(deps.stdout, &reply)
	} else if len(reply.Functions) > 0 {
		say.Printf(deps.stdout, "--functions lists the proofs of each function.\n")
	}

	reply.printDoubts(ctx, deps.stdout, client, &res)

	add := reply.Name
	if strings.Contains(spec, "@") {
		add += "@" + reply.Version
	}

	sayNextSteps(ctx, deps.stdout, reply.Name, add)

	return reply.unreached
}

// printInfoJSON puts a reply that came short into the one answer its failure is added to.
func printInfoJSON(deps env, reply *infoReply) error {
	if reply.unreached == nil {
		return printJSON(deps.stdout, infoJSON(reply))
	}

	data, err := json.Marshal(infoJSON(reply))
	if err != nil {
		return err //nolint:wrapcheck // a plain value always encodes
	}

	var fields map[string]any

	err = json.Unmarshal(data, &fields)
	if err != nil {
		return err //nolint:wrapcheck // just encoded
	}

	for key, value := range fields {
		deps.put(key, value)
	}

	return reply.unreached
}

func sayNextSteps(ctx context.Context, out io.Writer, name, add string) {
	_, err := fetch.ParseSpec(add)
	if err != nil || !isFullName(name) {
		return
	}

	say.Printf(out, "Add it: %s\n", installCommand(name, add))
	say.Printf(out, "Read its API: rtly docs %s\n", add)

	// The hub does not say which packages hold a program.
	if name != toolchain.Package && checkHost(ctx, cmdRun) == nil {
		say.Printf(out, "If it holds a program: rtly run %s runs it, "+
			"rtly install %s keeps it.\n", add, add)
	}
}

func (r *infoReply) judge(sha string) {
	r.Trust = shownTrust(r.TrustTier, r.standing)

	if r.Trust == fetch.TierRechecked || r.Recheck == wordNotAll {
		r.refusal = fetch.MinTierRefusal(".", r.Name, sha, r.CheckProved, r.CheckTotal)
	}

	if r.Recheck == wordPartial {
		r.refusal = fetch.MinTierWarns(".")
	}
}

// unseen is a page the hub did not answer for, which the client has already warned of.
func (r *infoReply) unseen() bool {
	return r.unread && r.Recheck == wordNotAsked
}

// textNote leaves out a note that only repeats that warning.
func (r *infoReply) textNote() string {
	if r.unseen() {
		return ""
	}

	return r.Note
}

func (r *infoReply) printDoubts(
	ctx context.Context, out io.Writer, client *fetch.Client, res *fetch.Result,
) {
	doubts, err := client.Doubts(ctx, res.Name, res.Version)
	if err != nil && !r.unseen() {
		say.Printf(
			out,
			"Warning: could not check %s %s for a failed re-check.\n",
			res.Name,
			res.Version,
		)
	}

	for _, doubt := range doubts {
		say.Printf(out, "Warning: %s %s is %s\n", res.Name, res.Version, doubt)
	}
}

func describe(ctx context.Context, client *fetch.Client, res *fetch.Result) infoReply {
	reply := infoReply{ //nolint:exhaustruct_v5 // the rest comes from the hub's package page
		Name: res.Name, Version: res.Version, Tier: res.Tier, Publisher: res.Publisher,
		TrustTier: res.TrustTier,
		standing:  standingOf(res.Tier, "", nil),
	}

	if client.HubURL == doctor.DefaultAPI {
		reply.Page = siteURL + res.Name
	}

	if res.Imported {
		reply.Trust = trustWord(viaImport)
		reply.Origin = importedFrom(res.Name, "")
	}

	listed := beside(ctx, client, res)

	doc, err := readPackage(ctx, client, res.Name)
	if err != nil {
		reply.Functions, reply.unlisted = listed()

		return pageUnread(&reply, err)
	}

	ver := doc.version(res.Version)
	via := ver.Via

	if res.Imported {
		via = viaImport
	}

	if via == viaImport {
		reply.Origin = importedFrom(res.Name, doc.Repository)
	}

	reply.Yanked, reply.Disputed, reply.Deprecated = ver.Yanked, ver.Disputed, doc.Deprecated
	ver.Recheck = counted(ver.Tier, via, ver.Disputed, ver.Recheck)
	reply.standing = standingOf(ver.Tier, via, ver.Recheck)
	enforce(ctx, client, res.Name, res.Version, &reply.standing)
	reply.TrustTier = shownTier(res.TrustTier, reply.standing)
	reply.Description, reply.License, reply.Repository = doc.Description, doc.License, doc.Repository
	reply.Libraries, reply.Unproved = ver.Libraries, ver.Claims.Unproved
	cover(ctx, client, res, &ver, &reply)

	reply.Functions, reply.unlisted = listed()
	reply.Foreign = assumingForeign(claimsAt(ctx, client, res.Name, res.Version))

	reply.Axioms, reply.Holes = ver.Claims.Axioms, ver.Claims.Holes
	reply.Compiler = ver.Claims.CompilerHash

	if check := ver.Recheck; check != nil {
		reply.CheckedAt, reply.CheckReason = check.CheckedAt, check.Reason
		reply.CheckProved, reply.CheckTotal = check.Proved, check.Total
		reply.CheckWith = check.Compiler
		reply.Environment = (*envReport)(check.Environment)
	}

	reply.Versions = listedVersions(&doc)
	reply.Dependencies = dependencies(ctx, client, res, ver.Size)

	return reply
}

func listedVersions(doc *hubPackage) []infoVersion {
	out := slices.Grow([]infoVersion(nil), len(doc.Versions))

	for i := range doc.Versions {
		each := &doc.Versions[i]

		out = append(out, infoVersion{
			Version: each.Version, Published: each.Published, Yanked: each.Yanked,
		})
	}

	return out
}

func pageUnread(reply *infoReply, err error) infoReply {
	reply.unread = true

	reply.Note = "the hub's package page could not be read: " + err.Error()
	if errors.Is(err, fetch.ErrNetwork) {
		reply.Recheck = wordNotAsked

		if !agent.Offline() {
			reply.unreached = fmt.Errorf(
				"not everything was read, since the hub did not answer: %w",
				err,
			)
		}
	}

	return *reply
}

// importedFrom names the repository, which for an import without one is the GitHub one of its name.
func importedFrom(name, repository string) string {
	if repository == "" {
		repository = name
	}

	return "imported from " + strings.TrimPrefix(repository, "https://")
}

func hasContract(statement string) bool {
	return strings.Contains(statement, "requires {") || strings.Contains(statement, "ensures {")
}

func cover(
	ctx context.Context, client *fetch.Client, res *fetch.Result, ver *hubVersion, reply *infoReply,
) {
	reply.Public, reply.Covered = ver.Public, ver.Covered

	switch {
	case ver.Public == 0:
	case ver.Covered >= ver.Public:
		reply.listedAll = true
	default:
		reply.NoContract, reply.listedAll = withoutContract(ctx, client, res)
	}
}

type listedFunction struct {
	Function string   `json:"function"`
	Library  string   `json:"library"`
	Requires []string `json:"requires"`
	Ensures  []string `json:"ensures"`
}

type functionList struct {
	Functions []listedFunction `json:"functions"`
	Total     int              `json:"total"`
}

// warmPages reads the later pages together, into the client's memory.
func warmPages(read func(int) ([]byte, error), last int) {
	var group errgroup.Group

	group.SetLimit(parallel)

	for page := 2; page <= last; page++ {
		group.Go(func() error {
			_, err := read(page)

			return err
		})
	}

	_ = group.Wait() //nolint:errcheck // the ordered loop meets the same errors
}

// withoutContract names the public functions that state neither a requirement nor a guarantee.
func withoutContract(
	ctx context.Context,
	client *fetch.Client,
	res *fetch.Result,
) ([]string, bool) {
	var out []string

	seen := 0
	read := func(page int) ([]byte, error) {
		return client.Package(ctx, fmt.Sprintf(
			"%s/%s/functions?per_page=%d&page=%d", res.Name, res.Version, functionPage, page,
		))
	}

	for page := 1; page <= functionPages; page++ {
		body, err := read(page)
		if err != nil {
			return nil, false
		}

		var reply functionList

		if json.Unmarshal(body, &reply) != nil {
			return nil, false
		}

		if page == 1 {
			warmPages(read, min(functionPages, (reply.Total+functionPage-1)/functionPage))
		}

		for _, one := range reply.Functions {
			if len(one.Requires)+len(one.Ensures) > 0 {
				continue
			}

			if one.Library != "" {
				one.Function = one.Library + "::" + one.Function
			}

			out = append(out, one.Function)
		}

		seen += len(reply.Functions)
		if len(reply.Functions) == 0 || seen >= reply.Total {
			return out, true
		}
	}

	return out, false
}

// beside starts reading the function claims and returns the wait for them.
func beside(
	ctx context.Context, client *fetch.Client, res *fetch.Result,
) func() ([]infoFunction, bool) {
	var (
		found    []infoFunction
		unlisted bool
		group    errgroup.Group
	)

	group.Go(func() error {
		found, unlisted = functions(ctx, client, res)

		return nil
	})

	return func() ([]infoFunction, bool) {
		_ = group.Wait() //nolint:errcheck // nothing fails

		return found, unlisted
	}
}

// functions counts the proofs of each function that has a contract, as far as the hub lists them.
func functions(
	ctx context.Context, client *fetch.Client, res *fetch.Result,
) ([]infoFunction, bool) {
	claimed := claimsAt(ctx, client, res.Name, res.Version)

	var order []string

	count, contract := map[string]infoFunction{}, map[string]bool{}

	for _, prop := range claimed {
		if prop.Covers == "" {
			continue
		}

		got, seen := count[prop.Covers]
		if !seen {
			order = append(order, prop.Covers)
		}

		got.Name = prop.Covers
		got.Total++

		if prop.Status == "proved" {
			got.Proved++
		}

		count[prop.Covers] = got
		contract[prop.Covers] = contract[prop.Covers] || hasContract(prop.Statement)
	}

	var out []infoFunction

	for _, name := range order {
		if contract[name] {
			out = append(out, count[name])
		}
	}

	return out, unlisted(claimed)
}

// claimsAt is the hub's list for one version, which says more than the signed file once a run is done.
func claimsAt(ctx context.Context, client *fetch.Client, name, version string) []core.Property {
	body, err := client.Package(ctx, name+"/"+version)
	if err != nil {
		return nil
	}

	var doc struct {
		Claims core.Claims `json:"claims"`
	}

	if json.Unmarshal(body, &doc) != nil {
		return nil
	}

	return doc.Claims.Properties
}

// assumingForeign names the claims whose scope holds core's note on foreign code.
func assumingForeign(claimed []core.Property) []string {
	var out []string

	for _, prop := range claimed {
		if core.WithoutForeign(prop.Scope) != prop.Scope {
			out = append(out, prop.Name)
		}
	}

	return out
}

func unlisted(claimed []core.Property) bool {
	statuses := make([]string, len(claimed))
	for idx := range claimed {
		statuses[idx] = claimed[idx].Status
	}

	return diff.Unlisted(statuses)
}

func printFunctions(out io.Writer, reply *infoReply) {
	if len(reply.Functions) == 0 {
		return
	}

	say.Printf(out, "Proofs by function:\n")

	for _, one := range reply.Functions {
		say.Printf(out, "  %s: %s\n", one.Name, reply.proofCount(one.Proved, one.Total))
	}
}

func (r *infoReply) proofCount(proved, total int) string {
	if r.unlisted {
		return diff.Unchecked(total)
	}

	return fmt.Sprintf("%d of %d proved", proved, total)
}

// buildOf takes the hub's reading, else reads the installed package, else an archive already
// here. It downloads no archive.
func buildOf(ctx context.Context, client *fetch.Client, res *fetch.Result) *core.Code {
	if code := hubCode(ctx, client, res.Name, res.Version); code != nil {
		return code
	}

	if code := installedCode(res.Name, res.Version); code != nil {
		return code
	}

	if !client.Holds(strings.TrimPrefix(res.SHA256, "sha256:")) {
		return nil
	}

	return codeOf(ctx, client, res.Name, res.Version, res.SHA256)
}

// dependencies asks the hub's Bazel registry, and reads the archive only when that has no answer.

func dependencies(
	ctx context.Context, client *fetch.Client, res *fetch.Result, size int64,
) []infoDep {
	found, listed := client.RegistryDeps(ctx, res.Name, res.Version)
	switch {
	case listed:
		return infoDeps(found)
	case size > maxDepsArchive:
		return nil
	default:
		return archiveDeps(ctx, client, res)
	}
}

func infoDeps(found []graph.Dep) []infoDep {
	out := make([]infoDep, 0, len(found))
	for _, dep := range found {
		out = append(out, infoDep(dep))
	}

	return out
}

func archiveDeps(ctx context.Context, client *fetch.Client, res *fetch.Result) []infoDep {
	dir, drop := unpackedArchive(ctx, client, res.Name, res.Version, res.SHA256)
	if dir == "" {
		return nil
	}

	defer drop()

	found, listed := graph.ManifestDeps(
		dir,
		&lock.Package{ //nolint:exhaustruct_v5 // only these locate it
			Name: res.Name, Version: res.Version,
		},
	)
	if !listed {
		return nil
	}

	return infoDeps(found)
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

// printNeeds says what a package brings with it.
func printNeeds(out io.Writer, reply *infoReply) {
	if deps := depsLine(reply.Dependencies); deps != "" {
		say.Printf(out, "Dependencies: %s\n", deps)
	}

	printBuild(out, reply.BuildCode)
}

func printForeign(out io.Writer, names []string) {
	for _, name := range names {
		say.Printf(out, "  %s: %s\n", safe(name), core.ForeignScope)
	}
}

func printHeld(out io.Writer, reply *infoReply) {
	if reply.Yanked {
		say.Printf(out, "Yanked: rtly installs it only when you name this version\n")
	}

	if reply.Disputed != "" {
		say.Printf(out, "%s is disputed: %s\n", reply.Version, safe(reply.Disputed))
	}

	printDeprecation(out, "", reply.Deprecated)
}

func (r *infoReply) undisputed(word string) string {
	if r.Disputed != "" {
		return ""
	}

	return word
}

func printInfo(out io.Writer, reply *infoReply) {
	say.Printf(out, "%s@%s\n", reply.Name, reply.Version)

	printHeld(out, reply)

	if reply.Description != "" {
		say.Printf(out, "%s\n", shownDescription(reply.Description))
	}

	line := func(label, value string) {
		if value != "" {
			say.Printf(out, "%s: %s\n", label, value)
		}
	}

	line("Trust", reply.undisputed(reply.Trust))

	if reply.refusal != "" {
		say.Printf(out, "%s\n", reply.refusal)
	}

	line("Proof", reply.undisputed(reply.Proof))
	printLibraries(out, reply)
	printForeign(out, reply.Foreign)

	if len(reply.Unproved) > 0 {
		line("  Unproved modules", unprovedText(reply.Unproved))
	}

	if reply.Axioms+reply.Holes > 0 {
		say.Printf(out, "  %d axioms, %d holes\n", reply.Axioms, reply.Holes)
	}

	printCoverage(out, reply)
	printRecheck(out, reply)
	line("Publisher", publisherOf(reply))
	line("Licence", reply.License)
	printNeeds(out, reply)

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
	line("Note", reply.textNote())
}

func printCoverage(out io.Writer, reply *infoReply) {
	if reply.Public == 0 {
		return
	}

	bare := reply.NoContract
	unproved := printContracts(out, reply, reply.Public-reply.Covered-len(bare))

	if len(bare) > 0 {
		names := strings.Join(bare[:min(len(bare), shownNames)], ", ")
		if len(bare) > shownNames {
			names += fmt.Sprintf(
				" and %d more: rtly info --json lists them all",
				len(bare)-shownNames,
			)
		}

		say.Printf(out, "Public functions without a contract: %d: %s\n", len(bare), names)
	}

	say.Printf(out, "%s", unproved)
}

// printContracts returns the line that goes after the functions without a contract.
func printContracts(out io.Writer, reply *infoReply, rest int) string {
	switch {
	case !reply.unlisted:
		verb := "functions have"
		if reply.Public == 1 {
			verb = "function has"
		}

		say.Printf(
			out, "%d of %d public %s a proved contract\n", reply.Covered, reply.Public, verb,
		)

		if reply.listedAll && rest > 0 {
			return fmt.Sprintf("Public functions with a contract that is not proved: %d\n", rest)
		}
	case reply.listedAll:
		verb := "functions state"
		if reply.Public == 1 {
			verb = "function states"
		}

		say.Printf(
			out,
			"%d of %d public %s a contract, not checked yet\n",
			rest,
			reply.Public,
			verb,
		)
	default:
		noun := "functions"
		if reply.Public == 1 {
			noun = "function"
		}

		say.Printf(out, "%d public %s, contracts not checked yet\n", reply.Public, noun)
	}

	return ""
}

func printDeprecation(out io.Writer, indent string, note *hubDeprecation) {
	if note == nil {
		return
	}

	say.Printf(out, "%sDeprecated: %s\n", indent, note.Message)

	if note.Successor != "" {
		say.Printf(out, "%sUse %s instead\n", indent, note.Successor)
	}
}

func printLibraries(out io.Writer, reply *infoReply) {
	found := reply.Libraries
	if more := len(found) - shownLibraries; more > 0 {
		found = found[:shownLibraries]

		defer say.Printf(out, "  and %d more: rtly info --json lists them all\n", more)
	}

	for _, lib := range found {
		label := ""
		if lib.Name != "" {
			label = lib.Name + ": "
		}

		say.Printf(out, "  %s%s\n", label, reply.proofCount(lib.Proved, lib.Total))
	}
}

// An import has no publisher of its own, only an account number.
func publisherOf(reply *infoReply) string {
	if reply.Origin != "" {
		return reply.Origin
	}

	return reply.Publisher
}

func recheckLine(reply *infoReply) string {
	text := reply.Recheck

	if reply.CheckTotal > 0 {
		text += fmt.Sprintf(" (%d of %d properties)", reply.CheckProved, reply.CheckTotal)
	}

	if reply.CheckReason != "" {
		text += ": " + reply.CheckReason
	}

	return recheckText(reply.standing, text)
}

func printRecheck(out io.Writer, reply *infoReply) {
	if text := recheckLine(reply); text != "" &&
		(reply.Disputed == "" || reply.Recheck == wordDisputed) {
		say.Printf(out, "Re-check: %s\n", text)
	}

	if reply.Environment != nil {
		say.Printf(out, "Environment: %s\n", reply.Environment.line())
	}

	if text := compilerLine(reply); text != "" {
		say.Printf(out, "Compiler: %s\n", text)
	}
}

func compilerLine(reply *infoReply) string {
	switch {
	case reply.CheckWith == "" || reply.CheckWith == reply.Compiler:
		return safe(reply.Compiler)
	case reply.Compiler == "":
		return safe(reply.CheckWith) + " (re-check)"
	}

	return safe(reply.Compiler) + " (publisher), " + safe(reply.CheckWith) + " (re-check)"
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
