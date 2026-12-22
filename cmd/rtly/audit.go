package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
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
	lines, err := client.Notices(ctx, name, version)
	for _, line := range lines {
		say.Printf(deps.stdout, "Warning: %s %s is %s\n", name, version, line)
	}

	if err != nil {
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
	if err != nil || spec.Version != "" {
		return usageError("deprecate takes a package without a version, such as acme/widgets")
	}

	return deprecation(ctx, deps, spec.Full(), "Deprecated",
		func(ctx context.Context, pass string) (hub.Published, error) {
			return deps.client.Deprecate(ctx, pass, spec.Full(), rest[1], successor)
		})
}

func undeprecateCmd(ctx context.Context, deps env, args []string) error {
	spec, err := fetch.ParseSpec(args[0])
	if err != nil || spec.Version != "" {
		return usageError("undeprecate takes a package without a version, such as acme/widgets")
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
		return err
	}

	say.Printf(deps.stdout, "%s %s\nlog entry %d\n", verb, name, res.Index)

	return nil
}

func auditCmd(ctx context.Context, deps env, _ []string) error {
	file, err := lock.Read(".")
	if err != nil {
		return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	client, err := fetch.New(deps.client.Base)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	found, err := client.Audit(ctx, file)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	if len(found) == 0 {
		say.Printf(deps.stdout, "No problems found in %d locked packages.\n", len(file.Packages))

		return nil
	}

	bad := 0

	for _, item := range found {
		for _, problem := range item.Problems {
			say.Printf(deps.stdout, "%s@%s: %s\n", item.Name, item.Version, problem)
		}

		for _, warning := range item.Warnings {
			say.Printf(deps.stdout, "Warning: %s@%s is %s\n", item.Name, item.Version, warning)
		}

		if len(item.Problems) > 0 {
			bad++
		}
	}

	if bad == 0 {
		return nil
	}

	return fetch.Fail( //nolint:wrapcheck // Fail words the refusal for the user
		fetch.ErrRefused,
		fmt.Sprintf(
			"%d of %d locked packages have problems: update or replace them",
			bad,
			len(file.Packages),
		),
	)
}
