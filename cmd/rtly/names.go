package main

import (
	"io"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

const keyNameAt = 2

type nameReader struct {
	stderr io.Writer
	told   bool
}

// readNames rewrites the package names in args to full names, so every command reads the same ones.
func readNames(args []string, stderr io.Writer) []string {
	place := namesIn(args)
	if place.first == 0 {
		return args
	}

	reader := nameReader{stderr: stderr, told: false}
	out := slices.Clone(args)
	done := false

	for idx := place.first; idx < len(out); idx++ {
		switch {
		case slices.Contains([]string{flagCooldown, flagReason, flagTo, flagBin}, out[idx]):
			idx++
		case out[idx] == flagSuccessor && idx+1 < len(out):
			idx++
			out[idx] = reader.read(out[idx])
		case strings.HasPrefix(out[idx], "-") || done:
		default:
			out[idx] = reader.readFor(args[0], out[idx])
			done = !place.many
		}
	}

	return reader.splitDiff(out)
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
		cmdUninstall,
		cmdWhy,
		cmdOutdated,
		cmdAudit,
		cmdInfo,
		cmdRecheck,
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

func (r *nameReader) readFor(command, text string) string {
	name := r.read(text)

	switch command {
	case cmdRemove, cmdUpdate, cmdWhy, cmdOutdated, cmdAudit:
		return dropLockedVersion(name)
	default:
		return name
	}
}

func (r *nameReader) read(text string) string {
	base, version, hasAt := strings.Cut(text, "@")
	base = fromPage(base)

	switch {
	case strings.Contains(base, "/"):
		full := fetch.FullName(base)
		_, err := fetch.ParseSpec(full)

		if err == nil && full == lock.ShortHost+base && !r.told {
			say.Printf(
				r.stderr, "Note: %s is read as %s: rtly 0.15 needs the full name.\n", base, full,
			)

			r.told = true
		}

		base = full
	default:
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
func (r *nameReader) splitDiff(args []string) []string {
	rest, asJSON := takeJSON(args[1:])
	if args[0] != cmdDiff || len(rest) != diffArgs-1 {
		return args
	}

	name, before, found := strings.Cut(rest[0], "@")
	if !found {
		return args
	}

	after := rest[1]
	if other, version, again := strings.Cut(after, "@"); again {
		if r.read(other) != name {
			return args
		}

		after = version
	}

	out := []string{args[0], name, before, after}
	if asJSON {
		out = append(out, flagJSON)
	}

	return out
}

// installedName gives the one package in rtly.lock whose last part is text, or else text.
func installedName(text string) string {
	file, err := lock.Read(".")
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
