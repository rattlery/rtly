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
	"time"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/constraint"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
)

const maxNearNames = 3

// nameWait is how long a command that did nothing looks for the names to offer.
const nameWait = 2 * time.Second

const addressWait = 30 * time.Second

var partialVersion = regexp.MustCompile(`^\d+(\.\d+)?$`)

var (
	leadingV    = regexp.MustCompile(`(^|[\s,=<>^~|])v(\d)`)
	bareVersion = regexp.MustCompile(`^v(\d+\.\d+\.\d+([-+].*)?)$`)
)

// plainVersions drops the v of a typed v1.2.3, which the site shows and rtly does not keep.
func plainVersions(args []string) []string {
	read := slices.Clone(args)
	if len(args) == 0 {
		return read
	}

	// The files of diff --claims keep their names.
	if args[0] == cmdDiff && slices.Contains(args, flagClaims) {
		return read
	}

	// Only where a package or a version is meant: a folder or file may be called lib@v2.
	for index, arg := range ownArgs(args) {
		base, version, found := strings.Cut(arg, "@")
		switch {
		case found && packageAt(args, index) && isPackage(base):
			read[index] = base + "@" + leadingV.ReplaceAllString(version, "${1}${2}")
		case bareVersionAt(args, index):
			read[index] = bareVersion.ReplaceAllString(arg, "${1}")
		default:
		}
	}

	return read
}

// packageAt says if the argument at index names a package. diff takes the second name too.
func packageAt(args []string, index int) bool {
	return slices.Contains(nameArgs(args), index) || args[0] == cmdDiff && index > 0
}

func bareVersionAt(args []string, index int) bool {
	if index > 0 && args[index-1] == flagVersion {
		return true
	}

	return index > 1 && (args[0] == cmdDiff ||
		args[0] == cmdToolchain && (args[1] == wordPin || args[1] == cmdRemove))
}

func isPackage(text string) bool {
	name := lock.Moved(fetch.FromAddress(fromPage(text)))
	owner, _, err := manifest.ParseName(name)

	return lock.NameRE.MatchString(text) || err == nil && manifest.HasHost(owner) ||
		fetch.IsAddress(fetch.FromAddress(fromPage(text)))
}

func runNamed(ctx context.Context, cmd command, deps env, args []string) error {
	err := bareNames(ctx, deps, args)
	if err != nil {
		return err
	}

	return runKept(ctx, cmd, deps, args)
}

// heldHint drops a suggested spelling when the hub says it has no package of that name.
func heldHint(ctx context.Context, base string, args []string, err error) error {
	// why uses no network.
	if err == nil || args[0] == cmdWhy {
		return err
	}

	for _, idx := range nameArgs(args) {
		near := fetch.NearSpec(args[idx])
		if near == "" || !strings.Contains(err.Error(), near) {
			continue
		}

		full, _, _ := strings.Cut(near, "@")
		if !hubLacks(ctx, base, full) {
			continue
		}

		_, name := lock.SplitName(full)

		return usageError(
			fmt.Sprintf("Rattlery has no package for %q. Try: rtly search %s", args[idx], name),
		)
	}

	return err
}

func hubLacks(ctx context.Context, base, full string) bool {
	client, err := fetch.New(base)
	if err != nil {
		return false
	}

	asked, cancel := context.WithTimeout(ctx, nameWait)
	defer cancel()

	_, err = client.Package(asked, full)

	return fetch.NoSuchPackage(err)
}

// bareNames answers a name without its owner the same way for every command that takes one.
func bareNames(ctx context.Context, deps env, args []string) error {
	command := args[0]

	err := byAddress(ctx, deps, args)
	if err != nil {
		return err
	}

	switch command {
	// These answer from the project or the installed programs, and ask no server for a name.
	case cmdUninstall, cmdRemove, cmdUpdate, cmdWhy, cmdOutdated, cmdAudit, cmdInstall, cmdRun:
		return nil
	default:
	}

	for _, idx := range nameArgs(args) {
		base, _, _ := strings.Cut(args[idx], "@")
		if !lock.NameRE.MatchString(base) {
			continue
		}

		if command != cmdAdd {
			err := projectName(base)
			if err != nil {
				return usageError(err.Error())
			}
		}

		return bareName(ctx, deps, args, idx)
	}

	return nil
}

// projectName answers from rtly.lock when it holds that name or one close to it.
func projectName(base string) error {
	file, err := lock.Read(".")
	if err != nil {
		return nil //nolint:nilerr // without a lock the hub answers
	}

	short := make([]string, 0, len(file.Packages))
	for _, row := range file.Packages {
		_, name := lock.SplitName(row.Name)
		short = append(short, name)
	}

	if !slices.Contains(short, base) && len(closest(base, short)) == 0 {
		return nil
	}

	return lockedName(file, base)
}

// bareName names the packages a name without its owner could mean, and picks none of them.
func bareName(ctx context.Context, deps env, args []string, idx int) error {
	command := args[0]
	base, _, _ := strings.Cut(args[idx], "@")
	lead := fmt.Sprintf("%q is not a full name, so rtly %s did nothing.", base, command)
	next := "Run rtly " + command + " with its full name"

	if command == cmdAdd {
		lead = fmt.Sprintf("%q is not a full name, so nothing was added.", base)
		next = "Add one with rtly add and its full name"
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	asked, cancel := context.WithTimeout(ctx, nameWait)
	defer cancel()

	found, err := searchHits(asked, client, base, allPackages)

	var names []string

	for i := range found.Packages {
		if pkg := &found.Packages[i]; pkg.Name == base && isFullName(pkg.Owner+"/"+pkg.Name) {
			names = append(names, pkg.Owner+"/"+pkg.Name)
		}
	}

	switch {
	case len(names) == 1:
		lead += fmt.Sprintf(
			" %s is called %s. Run: rtly %s",
			names[0],
			base,
			withName(args, idx, names[0]),
		)
	case len(names) > 1:
		lead += fmt.Sprintf(" Packages called %s: %s. %s", base, strings.Join(names, ", "), next)
	case err != nil:
		lead += " Names look like github.com/owner/name: try rtly search " + base
	default:
		lead += fmt.Sprintf(" No package is called %s: try rtly search %s", base, base)
	}

	return usageError(lead)
}

// withName is the command as typed, with the name at idx in full, ready to paste.
func withName(args []string, idx int, full string) string {
	words := slices.Clone(args)

	_, version, found := strings.Cut(words[idx], "@")
	words[idx] = full

	if found {
		words[idx] += "@" + version
	}

	for place, word := range words {
		switch {
		case word != "" && !strings.ContainsAny(word, " \t\"'`$&|;<>()*?#!{}[]^~"):
		case strings.ContainsAny(word, "\"`$"):
			words[place] = "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
		default:
			words[place] = `"` + word + `"`
		}
	}

	return strings.Join(words, " ")
}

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

		near := closeNames(ctx, base, spec)

		if len(near) > 0 {
			return fmt.Errorf("%w. Close names: %s", err, strings.Join(near, ", "))
		}

		_, short := lock.SplitName(spec.Full())

		return fmt.Errorf("%w. To look for it, run: rtly search %s", err, short)
	}

	return err
}

func closeNames(ctx context.Context, base string, spec fetch.Spec) []string {
	asked, cancel := context.WithTimeout(ctx, nameWait)
	defer cancel()

	if near := nearNames(asked, base, spec); len(near) > 0 {
		return near
	}

	return nearPackages(asked, base, spec.Full())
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
			if strings.EqualFold(source, "https://"+repository) &&
				isFullName(row.Owner+"/"+row.Name) {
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

// isFullName tells whether a name from the hub is one to print in a command.
func isFullName(text string) bool {
	spec, err := fetch.ParseSpec(text)

	return err == nil && spec.Version == ""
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
