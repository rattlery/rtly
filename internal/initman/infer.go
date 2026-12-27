package initman

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/starlark"
)

const (
	firstVersion = "0.1.0"
	versionDots  = 2
	blankLine    = "blank"
)

var ErrMissing = errors.New("cannot work out the project details")

var (
	//nolint:gochecknoglobals // fixed table
	punctuation = strings.NewReplacer(
		"\U00002014",
		"-",
		"\U00002013",
		"-",
		"\U00002018",
		"'",
		"\U00002019",
		"'",
		"\U0000201C",
		"'",
		"\U0000201D",
		"'",
		"\U00002026",
		"...",
		"\U00002192",
		"->",
		"\U000000A0",
		" ",
		`"`,
		"'",
		`\`,
		"/",
	)

	shortVersion = regexp.MustCompile(`^\d+(\.\d+)?$`)
	splitLicence = regexp.MustCompile(
		`^(?i:licen[cs]e)[-_.](?i:(apache|mit|bsd|mpl|isc))(?i:[-_.0-9a-z]*)$`,
	)
	underline = regexp.MustCompile(`^(=+|-+)$`)
	notProse  = regexp.MustCompile(`^([-+*]\s|[-*_]{3}|\d+[.)]\s)`)
	image     = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	link      = regexp.MustCompile(`\[([^\]]*)\](?:\([^)]*\)|\[[^\]]*\])`)
	tag       = regexp.MustCompile(`</?[A-Za-z][^>]*>`)
	//nolint:gochecknoglobals // fixed table
	licenceFiles = []string{"LICENSE", "LICENSE.md", "LICENSE.txt", "COPYING"}
	//nolint:gochecknoglobals // fixed table
	licenceTexts = []struct{ id, all string }{
		{"Apache-2.0", "apache license|version 2.0"},
		{"AGPL-3.0-only", "gnu affero general public license|version 3"},
		{"GPL-3.0-only", "gnu general public license|version 3"},
		{"MPL-2.0", "mozilla public license|2.0"},
		{"Unlicense", "this is free and unencumbered software"},
		{"BSD-3-Clause", "redistribution and use in source and binary forms|neither the name"},
		{
			"BSD-2-Clause",
			"redistribution and use in source and binary forms|this software is provided",
		},
		{"ISC", "permission to use, copy, modify, and/or distribute this software"},
		{"MIT", "permission is hereby granted, free of charge"},
	}
)

// Infer fills what opts lacks from the project, and notes what it chose or changed.
func Infer(ctx context.Context, dir string, opts *Options) error {
	found := remoteOf(ctx, dir)
	opts.Host = found.host

	old := existing(dir)

	fill(&opts.Name, lock.Moved(old.Name))

	found.name = folderName(dir, found.name, opts)

	noteVersionWinner(dir, opts.Version, old.Version, opts)

	fill(&opts.Name, strings.ToLower(found.name))
	fill(&opts.Version, moduleField(dir, "version"))
	fill(&opts.Version, old.Version)
	fill(&opts.License, old.License)
	fill(&opts.License, licenceOf(dir))

	if !hasLicenceFile(dir) {
		fill(&opts.License, licenceOf(placeOf(dir).root))
	}

	fill(&opts.Description, old.Description)
	fillDescription(dir, opts)

	if opts.Keywords == nil {
		opts.Keywords = old.Keywords
	}

	// rtly new writes an all-zero hash until a toolchain is installed.
	if strings.Trim(old.Toolchain, "sha256:0") != "" {
		fill(&opts.Toolchain, old.Toolchain)
	}

	var toolchainErr error

	if opts.Toolchain == "" {
		opts.Toolchain, toolchainErr = claims.Toolchain(dir)
	}

	absent := errors.Is(toolchainErr, claims.ErrNoToolchain) ||
		errors.Is(toolchainErr, claims.ErrNoAntt)
	if absent && opts.Newest != nil {
		if hash := opts.Newest(); hash != "" {
			opts.Toolchain, toolchainErr = hash, nil
		}
	}

	tidy(opts, found, newestTag(ctx, dir))

	return missing(dir, opts, toolchainErr)
}

func fillDescription(dir string, opts *Options) {
	if opts.Description != "" {
		return
	}

	text, cut := descriptionOf(dir)
	opts.Description = text

	if cut {
		opts.Notes = append(opts.Notes, "the README's first paragraph is long, so the description "+
			"was cut short: change it with --description")
	}
}

func missing(dir string, opts *Options, toolchainErr error) error {
	absent := errors.Is(toolchainErr, claims.ErrNoToolchain) ||
		errors.Is(toolchainErr, claims.ErrNoModule)
	if absent && opts.Name != "" && opts.Description != "" && opts.License != "" {
		return toolchainErr
	}

	out, flags := lacking(opts, toolchainErr)

	switch {
	case len(out) == 0:
		return nil
	case opts.Name == "":
		command := "rtly init"
		if opts.CI {
			command += " --ci"
		}

		return fmt.Errorf("%w: run %s", ErrMissing, initCommand(command, dir, flags))
	default:
		return fmt.Errorf("%w: pass %s", ErrMissing, strings.Join(out, ", "))
	}
}

//nolint:gocritic,revive // nonamedreturns forbids the names it asks for
func lacking(opts *Options, toolchainErr error) ([]string, []string) {
	why := whyNoToolchain(toolchainErr)

	// The fix is to install one, not to pass a hash.
	skipped := ""
	if errors.Is(toolchainErr, claims.ErrNoToolchain) ||
		errors.Is(toolchainErr, claims.ErrNoModule) {
		skipped = "--toolchain"
	}

	var out, flags []string

	for _, field := range []struct{ flag, value, why string }{
		{"--name", opts.Name, "no github.com or gitlab.com origin remote"},
		{"--description", opts.Description, "README.md has no paragraph of plain ASCII text"},
		{"--license", opts.License, "no licence file that rtly knows: add a LICENSE file, or give its SPDX id, such as MIT"},
		{"--toolchain", opts.Toolchain, why},
	} {
		if field.value == "" && field.flag != skipped {
			out = append(out, field.flag+" ("+field.why+")")
			flags = append(flags, field.flag)
		}
	}

	return out, flags
}

func folderName(dir, remote string, opts *Options) string {
	where := placeOf(dir)
	if opts.Name != "" || remote == "" || where.slug == "" {
		return remote
	}

	owner, _ := lock.SplitName(remote)
	name := owner + "/" + where.slug

	opts.Notes = append(opts.Notes, fmt.Sprintf(
		"%s is below the repository root, so the name comes from the folder: %s",
		where.sub, strings.ToLower(name),
	))

	return name
}

func initCommand(command, dir string, missing []string) string {
	words := make([]string, 1, 1+2*len(missing))
	words[0] = command

	for _, flag := range missing {
		value := "<value>"

		switch flag {
		case "--name":
			value = "github.com/<your GitHub name>/" + packageName(dir)
		case "--license":
			value = "<SPDX id, such as MIT>"
		default:
		}

		words = append(words, flag, value)
	}

	return strings.Join(words, " ")
}

func packageName(dir string) string {
	name := moduleField(dir, "name")
	if name == "" {
		return "<package>"
	}

	return name
}

func whyNoToolchain(err error) string {
	if err != nil {
		return err.Error()
	}

	return "no compiler was found"
}

func fill(target *string, value string) {
	if *target == "" {
		*target = value
	}
}

func ParseKeywords(text string) []string {
	if text == "" {
		return nil
	}

	words := strings.Split(text, ",")
	for i, word := range words {
		words[i] = strings.TrimSpace(word)
	}

	return words
}

func moduleField(dir, field string) string {
	raw, err := os.ReadFile(filepath.Join(dir, "MODULE.bazel")) //nolint:gosec // the project folder
	if err != nil {
		return ""
	}

	found, err := starlark.ModuleArg(string(raw), field)
	if err != nil {
		return ""
	}

	return found.Text
}

func licenceOf(dir string) string {
	for _, name := range licenceFiles {
		if id := licenceIn(filepath.Join(dir, name)); id != "" {
			return id
		}
	}

	return dualLicence(dir)
}

func hasLicenceFile(dir string) bool { return len(licenceNames(dir)) > 0 }

func licenceNames(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var names []string

	for _, entry := range entries {
		if entry.Type().IsRegular() &&
			(slices.Contains(licenceFiles, entry.Name()) || splitLicence.MatchString(entry.Name())) {
			names = append(names, entry.Name())
		}
	}

	return names
}

// dualLicence reads files such as LICENSE-APACHE and LICENSE-MIT as a choice between them.
func dualLicence(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}

	var ids []string

	for _, entry := range entries {
		match := splitLicence.FindStringSubmatch(entry.Name())
		if match == nil {
			continue
		}

		id := licenceIn(filepath.Join(dir, entry.Name()))
		if strings.HasPrefix(strings.ToLower(id), strings.ToLower(match[1])) &&
			!slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}

	slices.Sort(ids)

	return strings.Join(ids, " OR ")
}

func licenceIn(path string) string {
	raw, err := os.ReadFile(path) //nolint:gosec // the project folder
	if err != nil {
		return ""
	}

	text := strings.ToLower(string(raw))

	for _, entry := range licenceTexts {
		if hasAll(text, entry.all) {
			return entry.id
		}
	}

	return ""
}

func hasAll(text, phrases string) bool {
	for phrase := range strings.SplitSeq(phrases, "|") {
		if !strings.Contains(text, phrase) {
			return false
		}
	}

	return true
}

func descriptionOf(dir string) (string, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, "README.md")) //nolint:gosec // the project folder
	if err != nil {
		return "", false
	}

	return sentences(plainText(firstParagraph(string(raw))))
}

func firstParagraph(text string) string {
	words := make([]string, 0, 1)
	until := ""

	for raw := range strings.Lines(text) {
		line := strings.TrimSpace(raw)

		switch {
		case until != "":
			if closes(line, until) {
				until = ""
			}
		case len(words) == 0:
			var skip bool

			until, skip = opens(raw, line)
			if !skip {
				words = append(words, line)
			}
		case underline.MatchString(line):
			words = words[:0]
		case endsParagraph(line):
			return strings.Join(words, " ")
		default:
			words = append(words, line)
		}
	}

	return strings.Join(words, " ")
}

// closes tells whether the line ends a skipped block. An HTML block ends at a blank line.
func closes(line, until string) bool {
	if until == blankLine {
		return line == ""
	}

	return strings.Contains(line, until)
}

// opens tells whether a line cannot start the paragraph, and what ends the block it starts.
func opens(raw, line string) (string, bool) {
	switch {
	case strings.HasPrefix(line, "```"), strings.HasPrefix(line, "~~~"):
		return line[:3], true
	case strings.HasPrefix(line, "<!--"):
		if strings.Contains(line, "-->") {
			return "", true
		}

		return "-->", true
	case strings.HasPrefix(line, "<"):
		return blankLine, true
	}

	return "", line == "" || strings.HasPrefix(raw, "    ") || strings.HasPrefix(raw, "\t") ||
		strings.ContainsAny(line[:1], "#[!>`|") || notProse.MatchString(line)
}

func endsParagraph(line string) bool {
	if line == "" || strings.ContainsAny(line[:1], "#<>|") {
		return true
	}

	return strings.HasPrefix(line, "```") || strings.HasPrefix(line, "- ") ||
		strings.HasPrefix(line, "* ")
}

func plainText(text string) string {
	text = image.ReplaceAllString(text, "")
	text = link.ReplaceAllString(text, "$1")
	text = tag.ReplaceAllString(text, "")
	text = strings.NewReplacer("**", "", "__", "", "`", "").Replace(text)

	return strings.Join(strings.Fields(ascii(text)), " ")
}

// ascii keeps to what a description may hold, and gives up on text that is mostly something else.
func ascii(text string) string {
	lost, kept := 0, 0

	out := strings.Map(func(char rune) rune {
		switch {
		case char <= '~':
			if unicode.IsLetter(char) {
				kept++
			}

			return char
		case unicode.IsLetter(char):
			lost++
		default:
		}

		return -1
	}, punctuation.Replace(text))

	if lost > kept {
		return ""
	}

	return out
}

// whole drops the start of a sentence that a list or a code block goes on with.
func whole(text string) string {
	open := strings.TrimRight(text, ",:;")
	if open == text {
		return text
	}

	for end := len(open) - 1; end > 0; end-- {
		if open[end] == ' ' && strings.ContainsRune(".!?", rune(open[end-1])) {
			return open[:end]
		}
	}

	return open
}

// sentences cuts at the last full sentence that fits, or else at a word.
func sentences(text string) (string, bool) {
	if len(text) <= pack.MaxDescription {
		return whole(text), false
	}

	return pack.Fit(text)
}
