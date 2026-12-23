package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/constraint"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/say"
)

const maxNearNames = 3

var partialVersion = regexp.MustCompile(`^\d+(\.\d+)?$`)

func readShorthand(out io.Writer, specs []string) []string {
	read := slices.Clone(specs)

	for index, spec := range read {
		base, version, _ := strings.Cut(spec, "@")

		switch {
		case version == "latest":
			read[index] = base
			say.Printf(out, "Reading %s as %s, which takes the newest version.\n", spec, base)
		case partialVersion.MatchString(version) && constraint.Is("^"+version):
			read[index] = base + "@^" + version
			say.Printf(out, "Reading @%s as ^%s.\n", version, version)
		default:
		}
	}

	return read
}

func flagHint(name string, args []string) (string, bool) {
	entry, known := docFor(name)
	if !known {
		return "", false
	}

	listed := flagWord.FindAllString(entry.args, -1)
	hidden := []string{"--help", flagJSON, flagNow, flagCooldown, "--frozen", flagPublish}

	for _, arg := range args {
		flag, _, _ := strings.Cut(arg, "=")
		if !strings.HasPrefix(flag, "--") || slices.Contains(listed, flag) ||
			slices.Contains(hidden, flag) {
			continue
		}

		near := closest(flag, listed)
		if len(near) == 0 {
			return fmt.Sprintf("unknown flag %s. Usage: %s", flag, entry.usageLine()), true
		}

		return fmt.Sprintf(
			"unknown flag %s, did you mean %s? Usage: %s", flag, near[0], entry.usageLine(),
		), true
	}

	return "", false
}

func closest(word string, candidates []string) []string {
	near := slices.DeleteFunc(slices.Clone(candidates), func(candidate string) bool {
		return distance(word, candidate) > maxDistance
	})
	slices.SortStableFunc(near, func(left, right string) int {
		return distance(word, left) - distance(word, right)
	})

	return near
}

func hinted(args []string, message string) string {
	if hint, found := flagHint(args[0], args[1:]); found {
		return hint
	}

	return message
}

func betterError(ctx context.Context, base string, args []string, err error) error {
	if err == nil {
		return nil
	}

	if errors.Is(err, errUsage) {
		if hint, found := flagHint(args[0], args[1:]); found {
			return usageError(hint)
		}
	}

	for _, arg := range args[1:] {
		spec, specErr := fetch.ParseSpec(arg)
		if specErr != nil ||
			!strings.Contains(err.Error(), spec.Full()+" does not exist on the hub") {
			continue
		}

		if near := nearNames(ctx, base, spec); len(near) > 0 {
			return fmt.Errorf("%w. Close names: %s", err, strings.Join(near, ", "))
		}
	}

	return err
}

// A failed lookup leaves the first error to speak for itself.
func nearNames(ctx context.Context, base string, spec fetch.Spec) []string {
	client, err := fetch.New(base)
	if err != nil {
		return nil
	}

	body, err := client.Publisher(ctx, spec.Owner)
	if err != nil {
		return nil
	}

	var reply hubRows

	err = json.Unmarshal(body, &reply)
	if err != nil {
		return nil
	}

	names := make([]string, 0, len(reply.Packages))
	for i := range reply.Packages {
		names = append(names, reply.Packages[i].Name)
	}

	near := closest(spec.Name, names)
	near = near[:min(len(near), maxNearNames)]

	for i := range near {
		near[i] = spec.Owner + "/" + near[i]
	}

	return near
}
