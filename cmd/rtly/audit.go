package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/verify"
	"golang.org/x/sync/errgroup"
)

const (
	flagReason    = "--reason"
	flagSuccessor = "--successor"
	deprecateArgs = 4
	messageArgs   = 2
)

//nolint:gocritic // three results of different types are clear
func takeFlag(args []string, flag string) ([]string, string, error) {
	var rest []string

	value := ""

	for idx := 0; idx < len(args); idx++ {
		switch {
		case args[idx] == flag && idx+1 < len(args):
			value = args[idx+1]
			idx++
		case args[idx] == flag:
			return nil, "", usageError(flag + " needs a text")
		case strings.HasPrefix(args[idx], flag+"="):
			value = strings.TrimPrefix(args[idx], flag+"=")
		default:
			rest = append(rest, args[idx])
		}
	}

	return rest, value, nil
}

func printNotices(ctx context.Context, deps env, client *fetch.Client, name, version string) {
	lines, with, err := client.Notices(ctx, name, version)
	seeCompiler(ctx, name, version, with)

	for _, line := range lines {
		say.Printf(deps.stdout, "Warning: %s %s is %s\n", name, version, line)
	}

	if err != nil && !client.Offline {
		say.Printf(
			deps.stdout,
			"Warning: could not check %s %s for yanks and advisories. Run rtly audit to check again.\n",
			name,
			version,
		)
	}
}

func deprecateCmd(ctx context.Context, deps env, args []string) error {
	rest, successor, err := takeFlag(args, flagSuccessor)
	if err != nil {
		return err
	}

	if len(rest) != messageArgs {
		entry, _ := docFor(cmdDeprecate)

		return usageError(missingMessage(entry))
	}

	spec, err := fetch.ParseSpec(rest[0])
	if err == nil && spec.Version != "" {
		return usageError(fmt.Sprintf(
			"deprecate marks the whole package. To warn about one version: rtly yank %s@%s --reason <why>",
			spec.Full(),
			spec.Version,
		))
	}

	if err != nil {
		return usageError(
			"deprecate takes a package without a version, such as github.com/acme/widgets",
		)
	}

	return deprecation(ctx, deps, spec.Full(), "Deprecated",
		func(ctx context.Context, pass string) (hub.Published, error) {
			return deps.client.Deprecate(ctx, pass, spec.Full(), rest[1], successor)
		})
}

func undeprecateCmd(ctx context.Context, deps env, args []string) error {
	spec, err := fetch.ParseSpec(args[0])
	if err != nil || spec.Version != "" {
		return usageError(
			"undeprecate takes a package without a version, such as github.com/acme/widgets",
		)
	}

	return deprecation(ctx, deps, spec.Full(), "Undeprecated",
		func(ctx context.Context, pass string) (hub.Published, error) {
			return deps.client.Undeprecate(ctx, pass, spec.Full())
		})
}

func deprecation(
	ctx context.Context, deps env, name, verb string,
	act func(ctx context.Context, pass string) (hub.Published, error),
) error {
	pass, err := signIn(ctx, newLogin(deps.client, deps.stdout))
	if err != nil {
		return err
	}

	res, err := act(ctx, pass)
	if err != nil {
		checkFirst(err, name, "you run it again")

		return err
	}

	say.Printf(deps.stdout, "%s %s\nlog entry %d\n", verb, name, res.Index)

	return nil
}

func auditCmd(ctx context.Context, deps env, args []string) error {
	asked, err := auditArguments(args)
	if err != nil {
		return err
	}

	file, client, err := lockedWith(deps.client.Base)
	if err != nil {
		return err
	}

	if asked.name != "" {
		file, err = onlyPackage(file, asked.name)
		if err != nil {
			return err
		}
	}

	found, err := auditBeside(ctx, client, file)
	if err != nil {
		return err
	}

	warnOfProject(deps, file)
	deps.put("checked", len(file.Packages))

	rows := findingsJSON(found)
	deps.put("findings", rows)

	if len(found) == 0 {
		sayClean(deps, len(file.Packages), noteEmpty(ctx, deps, client, file))

		return nil
	}

	defer noteEmpty(ctx, deps, client, file)

	bad := printFindings(deps.stdout, found)
	if bad == 0 {
		return nil
	}

	client.Progress = deps.progress

	bad, total, err := fixAndCount(ctx, deps, client, found, rows, asked, bad, len(file.Packages))
	if err != nil {
		return err
	}

	if bad == 0 {
		return nil
	}

	return problemsError{fetch.Fail(
		fetch.ErrRefused,
		fmt.Sprintf(
			"%d of %s in rtly.lock with problems: update or replace",
			bad,
			packageCount(total),
		),
	)}
}

// auditBeside audits while it reads the claims that noteEmpty judges afterwards.
func auditBeside(
	ctx context.Context, client *fetch.Client, file lock.File,
) ([]fetch.Finding, error) {
	var specs []fetch.Spec

	for _, pkg := range file.Packages {
		_, err := os.Stat(graph.Folder(".", pkg.Name, pkg.Version))
		if err == nil {
			owner, name := lock.SplitName(pkg.Name)
			specs = append(specs, fetch.Spec{Owner: owner, Name: name, Version: pkg.Version})
		}
	}

	claimed, cancel := context.WithCancel(ctx)
	defer cancel()

	var group errgroup.Group

	group.Go(func() error {
		client.WarmClaims(claimed, specs)

		return nil
	})

	found, err := client.Audit(ctx, file)
	if err != nil {
		cancel()
	}

	_ = group.Wait() //nolint:errcheck // nothing fails

	return found, err //nolint:wrapcheck // worded by fetch
}

func warnOfProject(deps env, file lock.File) {
	verify.WarnSkipped(deps.stdout, ".", file)

	if warning := fetch.UnknownMinTier("."); warning != "" {
		say.Printf(deps.stdout, "Warning: %s\n", warning)
	}
}

type auditRequest struct {
	name  string
	apply bool
}

// sayClean says nothing over a broken rtly.toml, which auditAll then fails.
func sayClean(deps env, checked, warnings int) {
	_, broken := config.Load(".")
	if broken != nil {
		return
	}

	rest := ""
	if warnings > 0 {
		rest = ", apart from the warnings above"
	}

	say.Printf(deps.stdout, "No problems found in %s%s.\n", packageCount(checked), rest)
}

func auditArguments(args []string) (auditRequest, error) {
	apply := slices.Contains(args, flagFix)
	named := slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == flagFix })

	switch {
	case len(named) == 0:
		return auditRequest{name: "", apply: apply}, nil
	case len(named) == 1 && !strings.HasPrefix(named[0], "-"):
		return auditRequest{name: named[0], apply: apply}, nil
	}

	entry, _ := docFor(cmdAudit)

	return auditRequest{name: "", apply: false}, usageError(extraMessage(entry))
}

func lockNames(file lock.File) []string {
	names := make([]string, 0, len(file.Packages))
	for _, pkg := range file.Packages {
		names = append(names, pkg.Name)
	}

	return names
}

func onlyPackage(file lock.File, text string) (lock.File, error) {
	name, err := onlyName(file, text)
	if err != nil {
		return file, err
	}

	file.Packages = slices.DeleteFunc(slices.Clone(file.Packages), func(pkg lock.Package) bool {
		return pkg.Name != name
	})

	return file, nil
}

type problemsError struct{ error }

func (e problemsError) Unwrap() error { return e.error }

//nolint:gocritic,revive // nonamedreturns forbids the names it asks for
func fixAndCount(
	ctx context.Context, deps env, client *fetch.Client, found []fetch.Finding,
	rows []map[string]any, asked auditRequest, bad, total int,
) (int, int, error) {
	done, err := fixAll(ctx, deps, client, found, rows, asked.apply)
	if err != nil || done.moved == 0 {
		return bad, total, err
	}

	left, count, err := auditAgain(ctx, deps, client, asked.name, rows, done.unfinished)
	if err != nil {
		say.Printf(
			deps.stdout,
			"Warning: could not check again after the fix: %s. Run rtly audit.\n",
			strings.TrimSuffix(err.Error(), "."),
		)

		return bad - done.cleared, total, nil
	}

	return left, count, nil
}

//nolint:gocritic,revive // nonamedreturns forbids the names it asks for
func auditAgain(
	ctx context.Context, deps env, client *fetch.Client, name string, rows []map[string]any,
	unfinished []string,
) (int, int, error) {
	file, err := lock.Read(".")
	if err != nil {
		return 0, 0, fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	if name != "" {
		file, err = onlyPackage(file, name)
		if err != nil {
			return 0, 0, err
		}
	}

	found, err := client.Audit(ctx, file)
	if err != nil {
		return 0, 0, err //nolint:wrapcheck // worded by fetch
	}

	bad := len(unfinished)

	for _, item := range found {
		if len(item.Problems) > 0 {
			if !slices.Contains(unfinished, item.Name) {
				bad++
			}

			rows = stillListed(rows, &item)
		}
	}

	deps.put("findings", rows)

	return bad, len(file.Packages), nil
}

func stillListed(rows []map[string]any, item *fetch.Finding) []map[string]any {
	if slices.ContainsFunc(rows, func(row map[string]any) bool {
		return row[keyName] == item.Name && row[cmdVersion] == item.Version
	}) {
		return rows
	}

	return append(rows, findingsJSON([]fetch.Finding{*item})...)
}

// noteEmpty notes the locked packages whose contracts promise nothing, as --fix has left them,
// and counts its warnings.
func noteEmpty(ctx context.Context, deps env, client *fetch.Client, file lock.File) int {
	now, err := lock.Read(".")
	if err == nil {
		file.Packages = slices.DeleteFunc(now.Packages, func(pkg lock.Package) bool {
			return !slices.Contains(lockNames(file), pkg.Name)
		})
	}

	found := make([][]string, len(file.Packages))

	var group errgroup.Group

	group.SetLimit(searchReads)

	for index, pkg := range file.Packages {
		group.Go(func() error {
			found[index] = emptyContracts(ctx, client, &pkg)

			return nil
		})
	}

	_ = group.Wait() //nolint:errcheck // no read returns an error

	notes := []string{}
	warned := 0

	for index, lines := range found {
		for _, line := range lines {
			label := "Note"
			if line == claimsUnread {
				label = "Warning"
				warned++
			}

			note := file.Packages[index].Name + "@" + file.Packages[index].Version + ": " + line
			notes = append(notes, note)
			say.Printf(deps.stdout, "%s: %s\n", label, note)
		}
	}

	deps.put("notes", notes)

	return warned + noteLicences(deps, file)
}

const claimsUnread = "its contracts were not checked, since its claims could not be read: run rtly audit again"

func emptyContracts(ctx context.Context, client *fetch.Client, pkg *lock.Package) []string {
	owner, name := lock.SplitName(pkg.Name)
	dir := graph.Folder(".", pkg.Name, pkg.Version)

	_, err := os.Stat(dir)
	if err != nil {
		return []string{"not installed, so its contracts were not checked: run rtly fetch"}
	}

	got, err := client.Claims(ctx, fetch.Spec{Owner: owner, Name: name, Version: pkg.Version})

	var raw []byte
	if err == nil {
		raw, err = json.Marshal(got)
	}

	if err != nil {
		return []string{claimsUnread}
	}

	return claims.WeakClaims(dir, raw)
}

func lockedWith(base string) (lock.File, *fetch.Client, error) {
	var file lock.File

	err := needLock()
	if err != nil {
		return file, nil, err
	}

	file, err = lock.Read(".")
	if err != nil {
		return file, nil, fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	client, err := fetch.New(base)
	if err != nil {
		return file, nil, err //nolint:wrapcheck // worded by fetch
	}

	client.Reuse = true // both callers only read

	return file, client, nil
}

func printFindings(out io.Writer, found []fetch.Finding) int {
	bad := 0

	for _, item := range found {
		for _, problem := range item.Problems {
			say.Printf(out, "%s@%s: %s\n", item.Name, item.Version, problem)
		}

		for _, warning := range item.Warnings {
			say.Printf(out, "Warning: %s@%s is %s\n", item.Name, item.Version, warning)
		}

		if len(item.Problems) > 0 {
			bad++
		}
	}

	return bad
}

func findingsJSON(found []fetch.Finding) []map[string]any {
	out := make([]map[string]any, 0, len(found))

	for _, item := range found {
		out = append(out, map[string]any{
			keyName: item.Name, cmdVersion: item.Version, "problems": item.Problems,
		})
	}

	return out
}
