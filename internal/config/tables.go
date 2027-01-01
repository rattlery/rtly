package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/swap"
)

// The levels that a rule of [lint] takes.
const (
	LintOff     = "off"
	LintHint    = "hint"
	LintWarning = "warning"
)

// LintLevel is true of a level that a rule takes.
func LintLevel(value string) bool {
	return value == LintOff || value == LintHint || value == LintWarning
}

// tableKeys are the keys each table knows.
func tableKeys() map[string][]string {
	return map[string][]string{
		"lint": {
			"always_true", "no_result", "contradiction", "unsafe_code", "axiom", "open_proof",
		},
		"promises": nil,
	}
}

func header(line string) (string, bool) {
	name, opened := strings.CutPrefix(code(line), "[")
	name, closed := strings.CutSuffix(name, "]")
	_, known := tableKeys()[name]

	return name, opened && closed && known
}

// topLines counts the lines before the first table.
func topLines(lines []string) int {
	first := slices.IndexFunc(lines, func(line string) bool {
		_, table := header(line)

		return table
	})
	if first < 0 {
		return len(lines)
	}

	return first
}

// readTables reads the tables, which begin at lines[start].
func readTables(lines []string, start int) (map[string]map[string]string, error) {
	out := map[string]map[string]string{}
	table := ""

	for number := start; number < len(lines); number++ {
		if code(lines[number]) == "" {
			continue
		}

		if name, ok := header(lines[number]); ok {
			table = name
			if out[table] == nil {
				out[table] = map[string]string{}
			}

			continue
		}

		end := listEnd(lines, number)

		key, val, found := strings.Cut(joined(lines[number:end+1]), "=")
		if !found {
			return nil, fmt.Errorf("%w: line %d: expected key = value in [%s]",
				ErrFormat, number+1, table)
		}

		out[table][strings.TrimSpace(key)] = strings.TrimSpace(val)
		number = end
	}

	return out, nil
}

// Tables are the settings below [lint] and [promises], as written.
func Tables(dir string) (map[string]map[string]string, error) {
	data, err := swap.Read(filepath.Join(dir, FileName))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]map[string]string{}, nil
	}

	if err == nil {
		data, err = swap.Text(data)
	}

	if err != nil {
		return nil, fmt.Errorf("read %s: %w", FileName, err)
	}

	lines := strings.Split(string(data), "\n")

	return readTables(lines, topLines(lines))
}

// Ignored is a setting of a table that changes nothing, written from byte Start up to End.
type Ignored struct {
	Message    string
	Start, End int
}

// IgnoredSettings reads the tables of the text of a rtly.toml.
func IgnoredSettings(text string) []Ignored {
	rest := strings.TrimPrefix(text, "\xef\xbb\xbf")
	offset := len(text) - len(rest)
	lines := strings.Split(rest, "\n")
	starts := make([]int, len(lines))

	for number, line := range lines {
		starts[number] = offset
		offset += len(line) + 1
	}

	var out []Ignored

	table := ""

	for number := topLines(lines); number < len(lines); number++ {
		if name, ok := header(lines[number]); ok {
			table = name

			continue
		}

		end := listEnd(lines, number)

		key, val, found := strings.Cut(joined(lines[number:end+1]), "=")
		message := ignored(table, strings.TrimSpace(key), strings.TrimSpace(val))

		if found && message != "" {
			line := strings.TrimRight(code(lines[number]), " \t\r")
			start := starts[number] + strings.Index(lines[number], line)
			out = append(out, Ignored{Message: message, Start: start, End: start + len(line)})
		}

		number = end
	}

	return out
}

func ignored(table, key, val string) string {
	switch {
	case !slices.Contains(tableKeys()[table], key):
		return fmt.Sprintf("unknown key %q in [%s], so it is ignored", key, table)
	case table == "lint" && !LintLevel(strings.Trim(val, `"'`)):
		return fmt.Sprintf(
			"%s = %s in [lint] is ignored, so the rule stays a warning: use off, hint or warning",
			key,
			val,
		)
	default:
		return ""
	}
}

// Unknown names the settings of the tables that change nothing.
func Unknown(dir string) []string {
	data, err := swap.Read(filepath.Join(dir, FileName))
	if err == nil {
		data, err = swap.Text(data)
	}

	if err != nil {
		return nil
	}

	var out []string

	for _, found := range IgnoredSettings(string(data)) {
		out = append(out, FileName+": "+found.Message)
	}

	return out
}
