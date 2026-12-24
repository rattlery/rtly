package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/constraint"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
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
	hidden := []string{"--help", flagNow, flagCooldown, "--frozen", flagPublish}

	// What follows -- is the program's own.
	for _, arg := range ownArgs(args) {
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

		if text := elsewhere(ctx, base, args[0], spec.Full()); text != "" {
			return repositoryError{err: err, text: text}
		}

		near := nearNames(ctx, base, spec)
		if len(near) == 0 {
			near = nearPackages(ctx, base, spec.Full())
		}

		if len(near) > 0 {
			return fmt.Errorf("%w. Close names: %s", err, strings.Join(near, ", "))
		}
	}

	return err
}

type repositoryError struct {
	err  error
	text string
}

func (e repositoryError) Error() string { return e.text }

func (e repositoryError) Unwrap() error { return e.err }

func repositoryText(command, repository string, from []string) string {
	if command != cmdInfo && command != cmdDocs {
		command = cmdAdd
	}

	count := "These packages come"
	if len(from) == 1 {
		count = "This package comes"
	}

	return fmt.Sprintf(
		"%s is a repository, not a package. %s from it (%d): %s. Run: rtly %s %s",
		repository, count, len(from), strings.Join(from, ", "), command, from[0],
	)
}

// repositoryPackages names the packages the hub knows to come from repository.
// elsewhere says where a package that the hub does not have is found, or gives nothing.
func elsewhere(ctx context.Context, base, command, pkg string) string {
	if command == cmdAdd {
		if folder := besideFolder(ctx, pkg); folder != "" {
			return pkg + " is not on the hub yet. It is in " + folder +
				" in this repository: run rtly override " + pkg + " " + folder
		}
	}

	if from := repositoryPackages(ctx, base, pkg); len(from) > 0 {
		return repositoryText(command, pkg, from)
	}

	return ""
}

// besideFolder is the folder of this repository whose rattlery.json names pkg, or empty.
func besideFolder(ctx context.Context, pkg string) string {
	top, err := pack.Git(ctx, ".", "rev-parse", "--show-cdup")
	if err != nil {
		return ""
	}

	folders, err := sourceFolders(ctx, cmp.Or(strings.TrimSpace(string(top)), "."))
	if err != nil {
		return ""
	}

	for _, folder := range folders {
		if strings.EqualFold(folderName(folder), pkg) {
			out := filepath.ToSlash(folder)
			if strings.Contains(out, " ") {
				out = `"` + out + `"`
			}

			return out
		}
	}

	return ""
}

func repositoryPackages(ctx context.Context, base, repository string) []string {
	client, err := fetch.New(base)
	if err != nil {
		return nil
	}

	var from []string

	seen := 0

	for page := 1; page <= searchPages; page++ {
		body, err := client.Search(ctx, repository, page)
		if err != nil {
			return nil
		}

		var reply hubRows

		err = json.Unmarshal(body, &reply)
		if err != nil {
			return nil
		}

		for i := range reply.Packages {
			row := &reply.Packages[i]

			source := strings.TrimSuffix(strings.TrimSuffix(row.Repository, "/"), ".git")
			if strings.EqualFold(source, "https://"+repository) {
				from = append(from, row.Owner+"/"+row.Name)
			}
		}

		seen += len(reply.Packages)
		if len(reply.Packages) == 0 || seen >= reply.Total {
			break
		}
	}

	slices.Sort(from)

	return from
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

const (
	minSuggestLen = 3
	allPackages   = 1 << 20
)

// nearPackages is for a mistyped owner, or a search word: it reads every package name, as the
// site's "Did you mean" does.
func nearPackages(ctx context.Context, base, word string) []string {
	client, err := fetch.New(base)
	if err != nil {
		return nil
	}

	return nearAmong(ctx, client, word)
}

func nearAmong(ctx context.Context, client *fetch.Client, word string) []string {
	word = lock.Moved(strings.ToLower(word))
	if len(word) < minSuggestLen || strings.ContainsAny(word, " \t") {
		return nil
	}

	all, err := searchHits(ctx, client, "", allPackages)
	if err != nil {
		return nil
	}

	// Two edits of a short word make another word, such as toml and coil.
	allowed := 1
	if len(word) >= minTypoWord {
		allowed = maxDistance
	}

	far := map[string]int{}

	var names []string

	for i := range all.Packages {
		pkg := &all.Packages[i]
		full := pkg.Owner + "/" + pkg.Name
		far[full] = distance(word, full)

		if !strings.Contains(word, "/") {
			far[full] = min(far[full], distance(word, pkg.Name))
		}

		if far[full] > 0 && far[full] <= allowed {
			names = append(names, full)
		}
	}

	slices.SortStableFunc(names, func(left, right string) int { return far[left] - far[right] })

	return names[:min(len(names), maxNearNames)]
}
