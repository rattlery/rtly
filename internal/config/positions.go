package config

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/rattlery/rtly/internal/lock"
)

// Entry is one value of a setting, or one item of its list, that is written whole. The key starts at
// byte KeyStart, and Start up to End holds the value as written, with its quotes.
type Entry struct {
	Key string
	// Value is the text without its quotes.
	Value string
	// Name and Range are the parts of a dependency.
	Name     string
	Range    string
	KeyStart int
	Start    int
	End      int
}

// Problem is what Load would say about the setting written from byte Start up to End.
type Problem struct {
	Err   error
	Start int
	End   int
}

var setting = regexp.MustCompile(`^\s*[A-Za-z0-9_-]+\s*=`)

// part is a piece of the text and the byte that it starts at.
type part struct {
	text string
	at   int
}

func (p part) trim() part {
	left := strings.TrimLeftFunc(p.text, unicode.IsSpace)

	return part{
		text: strings.TrimRightFunc(left, unicode.IsSpace),
		at:   p.at + len(p.text) - len(left),
	}
}

func (p part) end() int { return p.at + len(p.text) }

// Positions reads the text of a rtly.toml that may be half typed. It gives every entry that is
// whole, and every problem rather than the first.
func Positions(text string) ([]Entry, []Problem) {
	var (
		entries  []Entry
		problems []Problem
	)

	rest := strings.TrimPrefix(text, "\xef\xbb\xbf")
	offset := len(text) - len(rest)
	lines := strings.Split(rest, "\n")
	parts := make([]part, len(lines))

	for index, line := range lines {
		before, _, _ := strings.Cut(line, "#")
		parts[index] = part{text: before, at: offset}.trim()
		offset += len(line) + 1
	}

	// The tables below the settings are read by Tables.
	for number := 0; number < topLines(lines); number++ {
		first := parts[number]
		if lock.ConflictMarker(lines[number]) {
			problems = append(problems, Problem{
				Err:   fmt.Errorf("%w: line %d is a merge conflict marker", ErrFormat, number+1),
				Start: first.at, End: first.end(),
			})

			continue
		}

		if first.text == "" {
			continue
		}

		end := settingEnd(lines, number)
		found, err := read(number+1, lines[number:end+1], parts[number:end+1])
		entries = append(entries, found...)

		if err != nil {
			problems = append(problems, Problem{Err: err, Start: first.at, End: parts[end].end()})
		}

		number = end
	}

	return entries, problems
}

// settingEnd is listEnd, except that a list still open ends before the next setting.
func settingEnd(lines []string, start int) int {
	if !openList(code(lines[start])) {
		return start
	}

	end := start
	for next := start + 1; next < len(lines); next++ {
		if setting.MatchString(lines[next]) || lock.ConflictMarker(lines[next]) {
			break
		}

		if code(lines[next]) != "" {
			end = next
		}

		if strings.HasSuffix(code(lines[next]), "]") {
			break
		}
	}

	return end
}

// read gives the entries of the setting that starts on line number, and what Load says of it.
func read(number int, lines []string, parts []part) ([]Entry, error) {
	cfg := Config{
		Ranges: map[string]string{}, FilesMirror: nil, MinTier: "", Toolchain: "", WitnessKeys: nil,
		Dependencies: nil, WitnessQuorum: 0, RefuseDisputed: false, AllowedLicenses: nil,
		FailOnWeaker: false, DownloadCompiler: false, DownloadNamed: false,
	}
	err := cfg.set(number, joined(lines))

	key, val, found := strings.Cut(parts[0].text, "=")
	if !found {
		return nil, err
	}

	base := Entry{
		Key: strings.TrimSpace(key), Value: "", Name: "", Range: "",
		KeyStart: parts[0].at, Start: 0, End: 0,
	}
	value := part{text: val, at: parts[0].at + len(key) + 1}.trim()

	switch base.Key {
	case keyDependencies, keyWitnessKeys:
		return items(&base, value, parts[1:]), err
	default:
	}

	if err != nil {
		return nil, err
	}

	base.Value, base.Start, base.End = value.text, value.at, value.end()

	text, quoted := strconv.Unquote(value.text)
	if quoted == nil {
		base.Value = text
	}

	return []Entry{base}, nil
}

// items gives the quoted items of a list, from the rest of its first line and the lines after it.
func items(base *Entry, first part, after []part) []Entry {
	inner, listed := strings.CutPrefix(first.text, "[")
	if !listed {
		return nil
	}

	var out []Entry

	for _, line := range append([]part{{text: inner, at: first.at + 1}}, after...) {
		at := line.at

		for piece := range strings.SplitSeq(strings.TrimSuffix(line.text, "]"), ",") {
			item := part{text: piece, at: at}.trim()
			at += len(piece) + 1

			value, err := strconv.Unquote(item.text)
			if err != nil {
				continue
			}

			entry := *base
			entry.Value, entry.Start, entry.End = value, item.at, item.end()

			if base.Key == keyDependencies {
				name, rng, _ := strings.Cut(value, "@")
				entry.Name, entry.Range = lock.Moved(name), rng
			}

			out = append(out, entry)
		}
	}

	return out
}
