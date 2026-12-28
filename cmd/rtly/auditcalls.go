package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strconv"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/calls"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

const (
	auditArgs = 3
	flagCalls = "--calls"
)

// auditAll adds the calls to what rtly audit says and keeps the exit code of the audit.
func auditAll(ctx context.Context, deps env, args []string) error {
	rest := slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == flagCalls })

	err := auditCmd(ctx, deps, rest)
	if err != nil && !errors.As(err, new(problemsError)) {
		return err
	}

	if len(rest) != len(args) {
		callsErr := auditCalls(ctx, deps)
		if callsErr != nil {
			say.Printf(deps.stdout, "Warning: could not list the calls: %s\n", callsErr)
		}
	}

	_, broken := config.Load(".")
	if broken != nil {
		return fetch.Fail(fetch.ErrUsage, broken.Error()) //nolint:wrapcheck // worded by config
	}

	return err
}

func auditCalls(ctx context.Context, deps env) error {
	file, client, err := lockedWith(deps.client.Base)
	if err != nil {
		return err
	}

	if deps.progress != nil {
		say.Printf(deps.progress, "Reading your sources and the locked packages for calls ...\n")
	}

	found, err := scanCalls(deps, file.Packages)
	if err != nil {
		return err
	}

	for idx := range found.Used {
		judgeCalls(ctx, deps, client, &found.Used[idx], file)
	}

	if found.Used == nil {
		found.Used = []calls.Used{}
	}

	open := found.Open
	if open == nil {
		open = []calls.Open{}
	}

	deps.put("calls", map[string]any{
		packagesKey: found.Used, "unresolved": found.Lost, "unresolved_uses": open,
		"methods": found.Methods, "methods_named_as_in_packages": found.Similar,
	})

	if !deps.replying() {
		printCalls(deps, &found)
	}

	return nil
}

func scanCalls(deps env, locked []lock.Package) (calls.Found, error) {
	var none calls.Found

	project, err := os.OpenRoot(".")
	if err != nil {
		return none, fmt.Errorf("open the project: %w", err)
	}
	defer project.Close() //nolint:errcheck // only read

	pkgs := make([]calls.Package, 0, len(locked))
	roots := make([]*os.Root, 0, len(locked))

	defer func() {
		for _, root := range roots {
			root.Close() //nolint:errcheck,gosec,revive // only read
		}
	}()

	for idx := range locked {
		row := &locked[idx]

		root, openErr := os.OpenRoot(path.Join(".rtly", "pkgs", row.Name, row.Version))
		if openErr != nil {
			say.Printf(
				deps.stdout,
				"Warning: %s@%s is not installed, so calls to it are not listed. Run rtly fetch.\n",
				row.Name,
				row.Version,
			)

			continue
		}

		roots = append(roots, root)
		pkgs = append(pkgs, calls.Package{Files: root.FS(), Name: row.Name, Version: row.Version})
	}

	return calls.Scan(project.FS(), pkgs) //nolint:wrapcheck // names the package
}

func judgeCalls(
	ctx context.Context, deps env, client *fetch.Client, used *calls.Used, file lock.File,
) {
	row, _ := file.Find(used.Name)

	spec, err := fetch.ParseSpec(used.Name + "@" + used.Version)
	if err == nil {
		res := &fetch.Result{Package: row, Tier: "", TrustTier: "", Imported: false}

		got, claimErr := client.VerifiedClaims(ctx, ".", spec, res)
		if claimErr == nil {
			used.Judge(got.Properties)

			if judgeRechecked(ctx, deps, client, used, spec, res, got.Properties) {
				return
			}

			proved := func(one claims.Property) bool { return one.Status == diff.StatusProved }
			used.Unlisted = !slices.ContainsFunc(got.Properties, proved) &&
				unlisted(claimsAt(ctx, client, used.Name, used.Version))

			return
		}

		err = claimErr
	}

	say.Printf(
		deps.stdout,
		"Warning: could not read the claims of %s@%s: %s\n",
		used.Name,
		used.Version,
		err,
	)
}

// judgeRechecked judges again with what the checker's signed verdict proves, and says whether there is one.
func judgeRechecked(
	ctx context.Context, deps env, client *fetch.Client, used *calls.Used,
	spec fetch.Spec, res *fetch.Result, claimed []claims.Property,
) bool {
	open := func(one claims.Property) bool { return one.Status != diff.StatusProved }
	if !slices.ContainsFunc(claimed, open) {
		return false
	}

	proved, err := client.ProvedByRecheck(ctx, ".", spec, res)
	if err != nil {
		say.Printf(
			deps.stdout, "Warning: could not read the re-check of %s@%s: %s\n",
			used.Name, used.Version, err,
		)
	}

	if len(proved) == 0 {
		return false
	}

	countRechecked(used, claimed, proved)

	return true
}

// countRechecked marks the functions that are proved only once the verdict's properties count.
func countRechecked(used *calls.Used, claimed []claims.Property, proved map[string]bool) {
	published := map[string]bool{}
	for _, item := range used.Functions {
		published[item.Name] = item.Contract == calls.Proved
	}

	merged := slices.Clone(claimed)
	for idx := range merged {
		if proved[merged[idx].Name] {
			merged[idx].Status = diff.StatusProved
		}
	}

	used.Judge(merged)

	for idx := range used.Functions {
		item := &used.Functions[idx]
		item.Rechecked = item.Contract == calls.Proved && !published[item.Name]
	}
}

func printCalls(deps env, found *calls.Found) {
	if len(found.Used) == 0 && found.Lost == 0 {
		say.Printf(deps.stdout, "\nFound no calls to functions of the locked packages.\n")
	}

	for idx := range found.Used {
		used := &found.Used[idx]
		sayCallTotal(deps, used)

		table := make([][]string, 0, len(used.Functions)+1)
		table = append(table, []string{"  Function", "Contract", "Calls", "First use"})

		for _, item := range used.Functions {
			table = append(table, []string{
				"  " + item.Name, contractWord(used, &item), strconv.Itoa(item.Calls), item.First,
			})
		}

		say.Printf(deps.stdout, "%s", columns(table))
	}

	if found.Lost > 0 {
		table := make([][]string, 0, len(found.Open)+1)

		table = append(table, []string{"  Name", "Uses", "First use"})
		for _, item := range found.Open {
			table = append(table, []string{"  " + item.Name, strconv.Itoa(item.Uses), item.First})
		}

		say.Printf(deps.stdout, "\nNot resolved, so not judged:\n%s", columns(table))
	}

	if found.Methods > 0 {
		say.Printf(
			deps.stdout,
			"\nMethod calls are not listed: %d in your code, %d with the name of a method in a locked package.\n",
			found.Methods,
			found.Similar,
		)
	}
}

func contractWord(used *calls.Used, item *calls.Function) string {
	switch {
	case item.Rechecked:
		return wordByRecheck
	case used.Unlisted && item.Contract == calls.Written:
		return wordNotYet
	}

	return item.Contract
}

func sayCallTotal(deps env, used *calls.Used) {
	proved, others := used.Count()

	if used.Unlisted {
		say.Printf(
			deps.stdout, "\n%s@%s: %s, contracts not checked yet\n",
			used.Name, used.Version, callCount(proved+others),
		)

		return
	}

	say.Printf(
		deps.stdout, "\n%s@%s: %s with a proved contract, %d without\n",
		used.Name, used.Version, callCount(proved), others,
	)
}

func callCount(n int) string {
	if n == 1 {
		return "1 call"
	}

	return strconv.Itoa(n) + " calls"
}
