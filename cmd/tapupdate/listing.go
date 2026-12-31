package main

import (
	_ "embed"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	notesWidth = 100
	notesMost  = 500
)

//go:embed listing.yaml
var listing string

type field struct{ key, text string }

func fields(manifest string) []field {
	start := regexp.MustCompile(`^([A-Za-z0-9]+):( |$)`)
	found := []field{{key: "", text: ""}}

	for line := range strings.Lines(manifest) {
		if match := start.FindStringSubmatch(strings.TrimRight(line, "\r\n")); match != nil {
			found = append(found, field{key: match[1], text: ""})
		}

		found[len(found)-1].text += line
	}

	return found
}

func replaced(manifest, key, block string, insert bool) (string, bool) {
	held := fields(manifest)
	at := slices.IndexFunc(held, func(f field) bool { return f.key == key })

	switch {
	case at >= 0:
		held[at].text = block
	case insert:
		end := slices.IndexFunc(held, func(f field) bool { return f.key == "ManifestType" })
		if end < 0 {
			return manifest, false
		}

		held = slices.Insert(held, end, field{key: key, text: block})
	default:
		return manifest, false
	}

	texts := make([]string, 0, len(held))
	for _, f := range held {
		texts = append(texts, f.text)
	}

	return strings.Join(texts, ""), true
}

func listed(manifest, notes string) string {
	for _, f := range append(fields(listing), field{key: "ReleaseNotes", text: releaseNotes(notes)}) {
		if f.key != "" {
			manifest, _ = replaced(manifest, f.key, flush(f), f.text != "")
		}
	}

	return manifest
}

// yamllint wants a list indented and winget-pkgs writes it flush with its key.
func flush(f field) string {
	if !strings.HasPrefix(f.text, f.key+":\n  - ") {
		return f.text
	}

	return strings.ReplaceAll(f.text, "\n  ", "\n")
}

// A field whose only news is the version, the release date or an installer's link and hash is not named.
func differing(old, text string, next *offer) []string {
	routine := regexp.MustCompile(`(?m)^ +Installer(Url|Sha256): .*\n`)
	before := map[string]string{}

	for _, f := range fields(bumped(old, next)) {
		before[f.key] = routine.ReplaceAllString(f.text, "")
	}

	changed := []string{}

	after := map[string]bool{}

	for _, f := range fields(text) {
		after[f.key] = true
		if f.key != "" && routine.ReplaceAllString(f.text, "") != before[f.key] {
			changed = append(changed, f.key)
		}
	}

	for _, f := range fields(old) {
		if !after[f.key] {
			changed = append(changed, f.key)
		}
	}

	return changed
}

// The text before the first heading or list, in whole sentences. ReleaseNotesUrl has the rest.
func lead(notes string) string {
	text := strings.ReplaceAll(strings.ReplaceAll(notes, "\r", ""), "\t", " ")

	heading := regexp.MustCompile(`(?m)^(#|\*\*.*\*\*$|[-*] |Update with )`)
	if at := heading.FindStringIndex(text); at != nil {
		text = text[:at[0]]
	}

	text = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`).ReplaceAllString(text, "$1")
	text = strings.NewReplacer("**", "", "`", "").Replace(text)
	text = regexp.MustCompile(`rtly is the package manager[^.]*\.`).ReplaceAllString(text, "")

	paragraphs := []string{}

	for _, paragraph := range regexp.MustCompile(`\n{2,}`).Split(text, -1) {
		if joined := strings.Join(strings.Fields(paragraph), " "); joined != "" {
			paragraphs = append(paragraphs, joined)
		}
	}

	text = strings.Join(paragraphs, "\n\n")
	if held := []rune(text); len(held) > notesMost {
		text = strings.TrimSpace(
			regexp.MustCompile(`(?s)^.*[.!?]\s`).FindString(string(held[:notesMost+1])),
		)
	}

	return text
}

func wrapped(line string) []string {
	lines, current := []string{}, ""

	for word := range strings.FieldsSeq(line) {
		switch {
		case current == "":
			current = word
		case utf8.RuneCountInString(current+" "+word) < notesWidth:
			current += " " + word
		default:
			lines = append(lines, current)
			current = word
		}
	}

	return append(lines, current)
}

func releaseNotes(notes string) string {
	text := lead(notes)
	if text == "" {
		return ""
	}

	block := []string{"ReleaseNotes: |-"}

	for line := range strings.SplitSeq(text, "\n") {
		for _, part := range wrapped(line) {
			if part != "" {
				part = "  " + part
			}

			block = append(block, part)
		}
	}

	return strings.Join(block, "\n") + "\n"
}
