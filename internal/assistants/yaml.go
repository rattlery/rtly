package assistants

import (
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

const (
	yamlIndent = 2
	// yamlPair is the nodes of one key and its value.
	yamlPair = 2
)

func (f format) rewriteYAML(text []byte, what change, program string) ([]byte, error) {
	lines := linesOf(text)

	var doc yaml.Node

	err := yaml.Unmarshal(text, &doc)
	if err != nil {
		return nil, wrap("it does not parse", err)
	}

	renumber(&doc, fileLines(text))

	key, value := topKey(&doc, f.at[0])

	if what == changeAdd {
		return f.addYAML(lines, key, value, program)
	}

	block, ok := f.yamlBlock(lines, value)
	if !ok {
		return nil, errShape
	}

	if what == changeRepoint {
		return repoint(lines, block, program)
	}

	lines = slices.Delete(lines, block.from, block.to)

	alone := len(value.Content) == 1
	if !f.list {
		alone = len(value.Content) == yamlPair
	}

	if alone {
		empty := "{}"
		if f.list {
			empty = "[]"
		}

		head, rest, _ := strings.Cut(lines[key.Line-1], ":")
		lines[key.Line-1] = strings.TrimRight(head+": "+empty+" "+strings.TrimSpace(rest), " ")
	}

	return joined(lines), nil
}

//nolint:revive,gocritic // key then value, as in the file, named results are refused by nonamedreturns
func topKey(
	doc *yaml.Node,
	name string,
) (*yaml.Node, *yaml.Node) {
	if len(doc.Content) == 0 {
		return nil, nil
	}

	pairs := doc.Content[0].Content
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i].Value == name {
			return pairs[i], pairs[i+1]
		}
	}

	return nil, nil
}

func (f format) yamlEntry(program string, indent int) []string {
	pad := strings.Repeat(" ", indent)
	lines := []string{}
	lead := pad + strings.Repeat(" ", yamlIndent)

	if !f.list {
		lines = append(lines, pad+f.key()+":")
	}

	for i, one := range f.entry(program) {
		start := lead
		if f.list && i == 0 {
			start = pad + "- "
		}

		lines = append(
			lines,
			start+one.key+": "+strings.ReplaceAll(scalar(one.value), `","`, `", "`),
		)
	}

	return lines
}

func (f format) addYAML(lines []string, key, value *yaml.Node, program string) ([]byte, error) {
	if key == nil {
		block := append([]string{f.at[0] + ":"}, f.yamlEntry(program, yamlIndent)...)

		return joined(append(lines, block...)), nil
	}

	line := key.Line - 1
	indent := yamlIndent

	switch {
	case len(value.Content) == 0:
		head, rest, _ := strings.Cut(lines[line], ":")
		rest = strings.TrimSpace(rest)

		for _, empty := range []string{"{}", "[]", "null", "~"} {
			rest = strings.TrimSpace(strings.TrimPrefix(rest, empty))
		}

		if rest != "" && !strings.HasPrefix(rest, "#") {
			return nil, errShape
		}

		lines[line] = strings.TrimSpace(head + ": " + rest)
		if rest == "" {
			lines[line] = head + ":"
		}
	case value.Style&yaml.FlowStyle != 0:
		return nil, errShape
	case f.list:
		indent = value.Content[0].Column - 1 - yamlIndent
	default:
		indent = value.Content[0].Column - 1
	}

	return joined(slices.Insert(lines, line+1, f.yamlEntry(program, max(indent, 0))...)), nil
}

// fileLines gives, for each line the YAML parser counts, its line when split at \n only:
// the parser also ends a line at these other breaks.
func fileLines(text []byte) []int {
	line := 1
	lines := []int{line}

	for _, char := range string(text) {
		switch char {
		case '\n':
			line++
			lines = append(lines, line)
		default:
			if strings.ContainsRune(otherBreaks, char) {
				lines = append(lines, line)
			}
		}
	}

	return lines
}

func renumber(node *yaml.Node, lines []int) {
	if node.Line > 0 && node.Line <= len(lines) {
		node.Line = lines[node.Line-1]
	}

	for _, child := range node.Content {
		renumber(child, lines)
	}
}

// yamlBlock is the lines of the rtly entry: its first and those indented further.
//
//nolint:cyclop // one case per branch, read in one place
func (f format) yamlBlock(
	lines []string,
	value *yaml.Node,
) (span, bool) {
	if value == nil || value.Style&yaml.FlowStyle != 0 {
		return span{from: 0, to: 0}, false
	}

	from := -1

	if f.list {
		for _, item := range value.Content {
			for i := 0; i+1 < len(item.Content); i += 2 {
				if item.Content[i].Value == keyName && item.Content[i+1].Value == f.key() {
					from = item.Line - 1
				}
			}
		}
	} else {
		for i := 0; i+1 < len(value.Content); i += 2 {
			if value.Content[i].Value == f.key() {
				from = value.Content[i].Line - 1
			}
		}
	}

	if from < 0 {
		return span{from: 0, to: 0}, false
	}

	depth := indented(lines[from])
	end := from + 1

	for end < len(lines) && (strings.TrimSpace(lines[end]) == "" || indented(lines[end]) > depth) {
		end++
	}

	for end > from+1 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}

	return span{from: from, to: end}, true
}

func indented(line string) int { return len(line) - len(strings.TrimLeft(line, " ")) }
