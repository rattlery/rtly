package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

// byAddress puts the package's name where a folder of its repository was typed.
func byAddress(ctx context.Context, deps env, args []string) error {
	for _, idx := range nameArgs(args) {
		base, version, hasAt := strings.Cut(args[idx], "@")
		address := strings.TrimSuffix(base, "/")

		if !fetch.IsAddress(address) || args[0] == cmdRun && folderArg(args[idx]) {
			continue
		}

		name, err := nameAt(ctx, deps, args[0], address)
		if err != nil {
			return err
		}

		if strings.EqualFold(name, address) {
			continue
		}

		sayAddress(ctx, deps, args, fmt.Sprintf("%s is the package %s.", address, name))

		if hasAt {
			name += "@" + version
		}

		args[idx] = readFor(args[0], name)
	}

	return nil
}

// nameAt gives the address back where today's reading of it as a name stands.
func nameAt(ctx context.Context, deps env, command, address string) (string, error) {
	github := fetch.OnGitHub(address)
	if !github && lock.Holds(".", address) {
		return address, nil
	}

	if command == cmdWhy || agent.Offline() {
		if github {
			return "", addressNotAsked(command, address)
		}

		return address, nil
	}

	// Elsewhere the text may well be a name already, so a slow hub is not waited for.
	wait := nameWait
	if github {
		wait = addressWait
	}

	asked, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	name, err := fetch.PackageAt(asked, agent.Client(hub.Transport()), deps.client.Base, address)

	return answered(address, name, err)
}

func answered(address, name string, err error) (string, error) {
	several, unsure := errors.AsType[*fetch.SeveralError](err)

	switch {
	case err == nil:
		return name, nil
	case unsure:
		return "", usageError(several.Error())
	case !fetch.OnGitHub(address):
		return address, nil
	case errors.Is(err, fetch.ErrNoAddress), errors.Is(err, fetch.ErrNoLookup):
		_, last := lock.SplitName(address)

		return "", usageError(err.Error() + ". Try: rtly search " + last)
	default:
		return "", err
	}
}

// addressNotAsked names the locked packages of the account, since the hub is not asked which one is meant.
func addressNotAsked(command, address string) error {
	why := "offline, rtly does not ask"
	if command == cmdWhy {
		why = "rtly why asks nothing over the network, so it cannot tell"
	}

	parts := strings.Split(strings.ToLower(address), "/")
	account := parts[0] + "/" + parts[1]

	var names []string

	file, err := lock.Read(".")
	if err == nil {
		for _, row := range file.Packages {
			if strings.HasPrefix(row.Name, account+"/") {
				names = append(names, row.Name)
			}
		}
	}

	held := "rtly.lock holds no package of " + account
	if len(names) > 0 {
		held = "Name one in rtly.lock: " + strings.Join(names, ", ")
	}

	return usageError(fmt.Sprintf("%s which package %s is. %s", why, address, held))
}

// sayAddress keeps off a standard output that belongs to a program or to JSON.
func sayAddress(ctx context.Context, deps env, args []string, line string) {
	switch {
	case args[0] != cmdRun && !slices.Contains(args, flagJSON):
		say.Printf(deps.stdout, "%s\n", line)
	case !isQuiet(ctx):
		deps.errlog.Println(line)
	default:
	}
}
