package main

import (
	"cmp"
	"log"
	"os"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
)

const keyNameAt = 2

// readNames rewrites the package names in args to full names, so every command reads the same ones.
func readNames(args []string) ([]string, error) {
	place := namesIn(args)
	if place.first == 0 {
		return args, nil
	}

	out := slices.Clone(args)

	var err error

	for _, idx := range nameArgs(out) {
		if args[0] == cmdRun && folderArg(out[idx]) {
			continue
		}

		if out[idx-1] == flagSuccessor {
			out[idx] = readName(out[idx])
		} else {
			out[idx] = readFor(args[0], out[idx])
		}

		err = cmp.Or(err, fetch.Unknown(out[idx]))
	}

	return splitDiff(out), err
}

// nameArgs gives where args holds package names.
func nameArgs(args []string) []int {
	place := namesIn(args)
	if place.first == 0 {
		return nil
	}

	var found []int

	done := false
	// What follows -- is the program's.
	args = ownArgs(args)

	for idx := place.first; idx < len(args); idx++ {
		switch {
		case slices.Contains([]string{flagCooldown, flagReason, flagTo, flagBin}, args[idx]):
			idx++
		case args[idx] == flagSuccessor && idx+1 < len(args):
			idx++
			found = append(found, idx)
		case strings.HasPrefix(args[idx], "-") || done:
		default:
			found = append(found, idx)
			done = !place.many
		}
	}

	return found
}

// namePlace says where the package names of a command start, 0 for none, and if it takes several.
type namePlace struct {
	first int
	many  bool
}

func namesIn(args []string) namePlace {
	switch args[0] {
	case cmdAdd, cmdRemove, cmdUpdate:
		return namePlace{first: 1, many: true}
	case cmdDiff:
		if slices.Contains(args, flagClaims) {
			break
		}

		return namePlace{first: 1, many: false}
	case cmdInstall,
		cmdRun,
		cmdUninstall,
		cmdWhy,
		cmdOutdated,
		cmdAudit,
		cmdInfo,
		cmdDocs,
		cmdRecheck,
		cmdOverride,
		cmdYank,
		cmdUnyank,
		cmdDeprecate,
		cmdUndeprecate:
		return namePlace{first: 1, many: false}
	case cmdKey:
		if len(args) > 1 && args[1] == subRequire {
			return namePlace{first: keyNameAt, many: false}
		}
	default:
	}

	return namePlace{first: 0, many: false}
}

func readFor(command, text string) string {
	name := readName(text)

	switch command {
	case cmdRemove, cmdUpdate, cmdWhy, cmdOutdated, cmdAudit:
		return dropLockedVersion(name)
	default:
		return name
	}
}

func readName(text string) string {
	base, version, hasAt := strings.Cut(text, "@")
	base = fetch.FromAddress(fromPage(base))

	if !strings.Contains(base, "/") {
		base = installedName(base)
	}

	if hasAt {
		return base + "@" + version
	}

	return base
}

// fromPage takes the package name out of a pasted address of its page on the hub.
func fromPage(text string) string {
	name, found := strings.CutPrefix(strings.TrimPrefix(text, "https://"), "rattlery.dev/packages/")
	if !found {
		return text
	}

	return strings.TrimSuffix(name, "/")
}

// splitDiff reads diff name@old new and diff name@old name@new as diff name old new.
func splitDiff(args []string) []string {
	rest, asJSON := takeJSON(args[1:])
	rest, gated := takeGateFlag(rest)

	if args[0] != cmdDiff || len(rest) != diffArgs-1 {
		return args
	}

	name, before, found := strings.Cut(rest[0], "@")
	if !found {
		return args
	}

	after := rest[1]
	if other, version, again := strings.Cut(after, "@"); again {
		if readName(other) != name {
			return args
		}

		after = version
	}

	out := []string{args[0], name, before, after}
	if asJSON {
		out = append(out, flagJSON)
	}

	if gated != "" {
		out = append(out, string(gated))
	}

	return out
}

// hintName is the short name a command in this project takes for full, or else full.
func hintName(full string) string {
	_, short := lock.SplitName(full)
	if installedName(short) != full {
		return full
	}

	return short
}

// sayShortNames tells which package in rtly.lock a short name was taken for.
func sayShortNames(errlog *log.Logger, args []string) {
	switch args[0] {
	case cmdRemove, cmdUpdate, cmdWhy, cmdOutdated, cmdAudit, cmdInstall, cmdRun, cmdUninstall:
		return
	default:
	}

	for _, idx := range nameArgs(args) {
		base, _, _ := strings.Cut(args[idx], "@")
		if !lock.NameRE.MatchString(base) {
			continue
		}

		if full := installedName(base); full != base {
			errlog.Printf("rtly: taking %s as %s, from rtly.lock", base, full)
		}
	}
}

// installedName gives the one package in the project's rtly.lock whose last part is text, or else
// text.
func installedName(text string) string {
	here, err := os.Getwd()
	if err != nil {
		return text
	}

	file, err := lock.Read(bazel.ProjectDir(here))
	if err != nil {
		return text
	}

	var found []string

	for _, row := range file.Packages {
		if _, name := lock.SplitName(row.Name); name == text {
			found = append(found, row.Name)
		}
	}

	if len(found) != 1 {
		return text
	}

	return found[0]
}

func dropLockedVersion(text string) string {
	name, version, hasAt := strings.Cut(text, "@")

	file, err := lock.Read(".")
	if !hasAt || err != nil {
		return text
	}

	if row, found := file.Find(name); found && row.Version == version {
		return name
	}

	return text
}
