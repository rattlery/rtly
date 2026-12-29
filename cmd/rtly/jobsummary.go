package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/say"
)

const (
	summaryPerm      = 0o600
	summaryPublished = "## Published %s %s\n\n"
	summaryUnchanged = "## %s %s is already published: nothing changed\n\n"
)

// writeJobSummary appends to the file GitHub Actions shows as the job summary.
func writeJobSummary(
	deps env, path, name, version string, queued queuedAt, raw []byte, warnings []string,
	heading string,
) {
	if path == "" {
		return
	}

	var text strings.Builder

	say.Printf(&text, heading, oneLine(name), oneLine(version))

	if queued.page != "" {
		say.Printf(&text, "%s\n\n", oneLine(queued.page))
	}

	say.Printf(&text, "%s\n", claimsLine(raw))

	if !queued.startsBy.IsZero() {
		say.Printf(&text, "\n%s\n", checkRunLine(queued.startsBy))
	}

	for _, warning := range warnings {
		say.Printf(&text, "\n- Warning: %s", oneLine(warning))
	}

	say.Printf(&text, "\n%s", badges(oneLine(name)))

	err := appendFile(path, text.String())
	if err != nil {
		deps.errlog.Printf("warning: no job summary: %v", err)
	}
}

func badges(name string) string {
	return "\nBadges for your README:\n\n```markdown\n" + badgeLine(name) + "\n```\n"
}

func badgeLine(name string) string {
	page, badge := siteURL+name, "https://rattlery.dev/badge/"+name

	return fmt.Sprintf(
		"[![Rattlery](%s/tier.svg)](%s) [![Re-checked](%s/rechecked.svg)](%s)",
		badge, page, badge, page,
	)
}

func sayBadges(ctx context.Context, deps env, rel *release, name string) {
	if rel.inCI || deps.replying() {
		return
	}

	client, err := newFetch(deps)
	if err != nil {
		return
	}

	client.Warnings, client.Notes, client.Progress = nil, nil, nil

	doc, err := readPackage(ctx, client, name)
	if err == nil && len(doc.Versions) == 1 && doc.Versions[0].Version == rel.version {
		say.Printf(deps.stdout, "Badges for your README:\n%s\n", badgeLine(oneLine(name)))
	}
}

func claimsLine(raw []byte) string {
	var got claims.Claims

	if json.Unmarshal(raw, &got) != nil || len(got.Properties) == 0 {
		return "No proofs listed."
	}

	proved := 0

	for _, property := range got.Properties {
		if property.Status == "proved" {
			proved++
		}
	}

	return fmt.Sprintf("Claims: %d of %d properties proved.", proved, len(got.Properties))
}

// The hub's text must not become markup of its own.
func oneLine(text string) string {
	return strings.Map(func(char rune) rune {
		if unicode.IsControl(char) {
			return ' '
		}

		if char == '<' {
			return '('
		}

		return char
	}, text)
}

func appendFile(path, text string) error {
	//nolint:gosec // the runner names the file
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, summaryPerm)
	if err != nil {
		return err //nolint:wrapcheck // the caller words it
	}

	_, writeErr := file.WriteString(text)

	return errors.Join(writeErr, file.Close())
}
