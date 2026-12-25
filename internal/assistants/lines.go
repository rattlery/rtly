package assistants

import (
	"regexp"
	"slices"
	"strings"
)

var commandLine = regexp.MustCompile(
	`^(\s*(?:- )?(?:command|cmd)(?: =|:) )(?:"(?:[^"\\]|\\.)*"|'[^']*'|.*?)(\s+#.*)?$`)

// span is the lines of a config from one index up to another.
type span struct{ from, to int }

func linesOf(text []byte) []string {
	body := strings.TrimRight(string(text), "\n")
	if body == "" {
		return nil
	}

	return strings.Split(body, "\n")
}

func joined(lines []string) []byte {
	if len(lines) == 0 {
		return nil
	}

	return []byte(strings.Join(lines, "\n") + "\n")
}

func repoint(lines []string, block span, program string) ([]byte, error) {
	for at := block.from; at < block.to; at++ {
		if found := commandLine.FindStringSubmatch(lines[at]); found != nil {
			lines[at] = found[1] + scalar(program) + found[2]

			return joined(lines), nil
		}
	}

	return nil, errShape
}

func (f format) rewriteTOML(text []byte, what change, program string) ([]byte, error) {
	lines := linesOf(text)

	if what == changeAdd {
		name := strings.Join(f.at, ".")
		block := []string{"[" + name + "." + serverName + "]"}

		if f.list {
			block = []string{"[[" + name + "]]"}
		}

		for _, one := range f.entry(program) {
			block = append(
				block,
				one.key+" = "+strings.ReplaceAll(scalar(one.value), `","`, `", "`),
			)
		}

		if len(lines) > 0 {
			block = append([]string{""}, block...)
		}

		return joined(append(lines, block...)), nil
	}

	block, ok := f.tomlBlock(lines)
	if !ok {
		return nil, errShape
	}

	if what == changeRepoint {
		return repoint(lines, block, program)
	}

	if block.from > 0 && strings.TrimSpace(lines[block.from-1]) == "" {
		block.from--
	}

	return joined(slices.Delete(lines, block.from, block.to)), nil
}

// tomlBlock is the table of the rtly entry with its sub-tables.
func (f format) tomlBlock(lines []string) (span, bool) {
	name := strings.Join(f.at, ".")
	header := "[" + name + "." + serverName + "]"
	sub := "[" + name + "." + serverName + "."

	if f.list {
		header, sub = "[["+name+"]]", "["+name+"."
	}

	for from := range lines {
		if bare(lines[from]) != header {
			continue
		}

		to := from + 1
		for to < len(lines) && (!strings.HasPrefix(bare(lines[to]), "[") || strings.HasPrefix(bare(lines[to]), sub)) {
			to++
		}

		for to > from+1 && bare(lines[to-1]) == "" {
			to--
		}

		named := slices.ContainsFunc(lines[from:to], func(line string) bool {
			key, value, _ := strings.Cut(bare(line), "=")

			return strings.TrimSpace(key) == keyName && strings.Trim(value, ` "'`) == serverName
		})

		if !f.list || named {
			return span{from: from, to: to}, true
		}
	}

	return span{}, false
}

// bare is a line without its indent and a trailing comment.
func bare(line string) string {
	line, _, _ = strings.Cut(line, "#")

	return strings.TrimSpace(line)
}
