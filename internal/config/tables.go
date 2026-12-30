package config

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/swap"
)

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

// Unknown names the keys of the tables that nothing reads.
func Unknown(dir string) []string {
	tables, err := Tables(dir)
	if err != nil {
		return nil
	}

	var out []string

	for _, table := range slices.Sorted(maps.Keys(tables)) {
		for _, key := range slices.Sorted(maps.Keys(tables[table])) {
			if !slices.Contains(tableKeys()[table], key) {
				out = append(out, fmt.Sprintf("%s: unknown key %q in [%s], so it is ignored",
					FileName, key, table))
			}
		}
	}

	return out
}
