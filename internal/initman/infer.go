package initman

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/rattlery/rtly/internal/claims"
)

const maxDescription = 200

var ErrMissing = errors.New("cannot work out the project details")

var (
	moduleCall    = regexp.MustCompile(`(?s)(?:^|\n)\s*module\(([^)]*)\)`)
	moduleVersion = regexp.MustCompile(`\bversion\s*=\s*"([^"]*)"`)
	moduleName    = regexp.MustCompile(`\bname\s*=\s*"([^"]*)"`)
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

func Infer(ctx context.Context, dir string, opts *Options) error {
	found := remoteOf(ctx, dir)
	opts.Host = found.host

	fill(&opts.Name, strings.ToLower(found.name))
	fill(&opts.Version, moduleField(dir, moduleVersion))
	fill(&opts.License, licenceOf(dir))
	fill(&opts.Description, descriptionOf(dir))

	if opts.Keywords == nil {
		opts.Keywords = keywordsOf(dir)
	}

	if opts.Toolchain == "" {
		opts.Toolchain, _ = claims.Toolchain(dir) //nolint:errcheck // reported as missing below
	}

	var missing []string

	for _, field := range []struct{ flag, value string }{
		{"--name", opts.Name},
		{"--version", opts.Version},
		{"--description", opts.Description},
		{"--license", opts.License},
		{"--toolchain", opts.Toolchain},
	} {
		if field.value == "" {
			missing = append(missing, field.flag)
		}
	}

	switch {
	case len(missing) == 0:
		return nil
	case opts.Name == "":
		return fmt.Errorf("%w: run %s", ErrMissing, initCommand(dir, missing))
	default:
		return fmt.Errorf("%w: pass %s", ErrMissing, strings.Join(missing, ", "))
	}
}

func initCommand(dir string, missing []string) string {
	words := make([]string, 1, 1+2*len(missing))
	words[0] = "rtly init"

	for _, flag := range missing {
		value := "<value>"
		if flag == "--name" {
			value = "<your GitHub name>/" + packageName(dir)
		}

		words = append(words, flag, value)
	}

	return strings.Join(words, " ")
}

func packageName(dir string) string {
	name := moduleField(dir, moduleName)
	if name == "" {
		return "<package>"
	}

	return name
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

func keywordsOf(dir string) []string {
	path := filepath.Join(dir, "rattlery.json")

	raw, err := os.ReadFile(path) //nolint:gosec // the project folder
	if err != nil {
		return nil
	}

	var known struct {
		Keywords []string `json:"keywords"`
	}

	err = json.Unmarshal(raw, &known)
	if err != nil {
		return nil
	}

	return known.Keywords
}

func moduleField(dir string, field *regexp.Regexp) string {
	raw, err := os.ReadFile(filepath.Join(dir, "MODULE.bazel")) //nolint:gosec // the project folder
	if err != nil {
		return ""
	}

	call := moduleCall.FindStringSubmatch(string(raw))
	if call == nil {
		return ""
	}

	match := field.FindStringSubmatch(call[1])
	if match == nil {
		return ""
	}

	return match[1]
}

func licenceOf(dir string) string {
	for _, name := range licenceFiles {
		raw, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // the project folder
		if err != nil {
			continue
		}

		text := strings.ToLower(string(raw))

		for _, entry := range licenceTexts {
			if hasAll(text, entry.all) {
				return entry.id
			}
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

func descriptionOf(dir string) string {
	raw, err := os.ReadFile(filepath.Join(dir, "README.md")) //nolint:gosec // the project folder
	if err != nil {
		return ""
	}

	for line := range strings.Lines(string(raw)) {
		line = strings.TrimSpace(line)
		if line == "" || strings.ContainsAny(line[:1], "#<[!>`|-*") {
			continue
		}

		if len(line) > maxDescription {
			return ""
		}

		return line
	}

	return ""
}
