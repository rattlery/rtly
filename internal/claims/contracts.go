package claims

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	maxName      = 200
	maxStatement = 2000
	rootModule   = "lib"
	mainModule   = "main"
	kindRequires = "requires"
	kindEnsures  = "ensures"
	ellipsis     = "..."
)

var (
	funcName   = regexp.MustCompile(`\bfn\s+([A-Za-z_][A-Za-z0-9_]*)`)
	crateMark  = regexp.MustCompile(`#!\[(total|never_panics)\]`)
	fnMark     = regexp.MustCompile(`#\[(total|never_panics)\]`)
	lemmaStart = regexp.MustCompile(`^pub\s+(?:abbrev\s+)?([^\s:{]+)\s*(?:\{[^}]*\}\s*)?:\s*(.*)$`)
	clauseHead = regexp.MustCompile(
		`\b(requires|ensures|total_if|panics_only_if|canceled|always|spec|ghost)\b((?:\s+\w+)*)\s*:?\s*$`,
	)
	skipText = regexp.MustCompile(`//[^\n]*|(?s:/\*.*?\*/)|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])'`)
)

type clause struct {
	kind string
	name string
	body string
}

type function struct {
	name    string
	marks   []string
	clauses []clause
}

type origin struct {
	module string
	status string
	scope  string
}

func SourceProperties(dir, crate string, assumed, unproved []string) []Property {
	props := make([]Property, 0, maxName)
	scope := ""

	if len(assumed) > 0 {
		scope = "assumes " + strings.Join(assumed, ", ")
	}

	for _, rel := range listFiles(filepath.Join(dir, "src"), ".rt", ".rs") {
		raw, err := os.ReadFile( //nolint:gosec // the package folder
			filepath.Join(dir, "src", filepath.FromSlash(rel)),
		)
		if err != nil {
			continue
		}

		from := origin{module: modulePath(crate, rel), status: statusProved, scope: scope}
		if slices.Contains(unproved, strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel))) {
			from.status = statusAssumed
		}

		props = append(props, fileProperties(string(raw), from)...)
	}

	for _, rel := range listFiles(filepath.Join(dir, "lemmas"), ".antt") {
		raw, err := os.ReadFile( //nolint:gosec // the package folder
			filepath.Join(dir, "lemmas", filepath.FromSlash(rel)),
		)
		if err != nil {
			continue
		}

		module := modulePath(crate, "lemmas/"+rel)

		for _, lemma := range lemmas(string(raw)) {
			lemma.Covers = clip(module+"::"+lemma.Name, maxName)
			lemma.Status = statusProved
			lemma.Scope = scope
			props = append(props, lemma)
		}
	}

	return props
}

func fileProperties(raw string, from origin) []Property {
	text := clean(raw)
	marks := crateMark.FindAllStringSubmatch(text, -1)
	props := make([]Property, 0, len(marks))

	for _, mark := range marks {
		props = append(props, markProperty("crate", mark[1], from))
	}

	for _, found := range functions(text, raw) {
		props = append(props, functionProperties(found, from)...)
	}

	return props
}

func markProperty(name, mark string, from origin) Property {
	says := "Never panics"
	if mark == "total" {
		says = "Never panics and always ends"
	}

	return Property{
		Name:      clip(name+" "+mark, maxName),
		Status:    from.status,
		Says:      says,
		Scope:     from.scope,
		Covers:    clip(from.module, maxName),
		Statement: "#[" + mark + "]",
	}
}

func functionProperties(item function, from origin) []Property {
	covers := clip(from.module+"::"+item.name, maxName)
	props := make([]Property, 0, len(item.marks)+len(item.clauses))

	for _, mark := range item.marks {
		prop := markProperty(item.name, mark, from)
		prop.Covers = covers
		props = append(props, prop)
	}

	var requires []string

	var ensures []clause

	for _, one := range item.clauses {
		if one.kind == kindRequires {
			requires = append(requires, kindRequires+" { "+one.body+" }")
		} else {
			ensures = append(ensures, one)
		}
	}

	for idx, one := range ensures {
		name := item.name

		if one.name != "" {
			name += "." + one.name
		} else if len(ensures) > 1 {
			name += "." + strconv.Itoa(idx+1)
		}

		statement := strings.Join(
			append(slices.Clone(requires), kindEnsures+" { "+one.body+" }"),
			"\n",
		)
		props = append(props, Property{
			Name:      clip(name, maxName),
			Status:    from.status,
			Says:      "Whenever " + item.name + " returns, this holds of its result",
			Scope:     from.scope,
			Covers:    covers,
			Statement: clip(statement, maxStatement),
		})
	}

	return props
}

func clip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}

	cut := limit - len(ellipsis)
	for cut > 0 && text[cut]&0xC0 == 0x80 {
		cut--
	}

	return text[:cut] + ellipsis
}

func modulePath(crate, rel string) string {
	rel = strings.TrimSuffix(filepath.ToSlash(rel), filepath.Ext(rel))
	if rel == rootModule || rel == mainModule {
		return crate
	}

	rel = strings.TrimSuffix(strings.TrimSuffix(rel, "/mod"), "/"+rootModule)

	return crate + "::" + strings.ReplaceAll(rel, "/", "::")
}

func listFiles(root string, exts ...string) []string {
	files := []string{}

	walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !slices.Contains(exts, filepath.Ext(path)) {
			return nil //nolint:nilerr // a missing folder has no files
		}

		rel, relErr := filepath.Rel(root, path)
		if relErr == nil {
			files = append(files, filepath.ToSlash(rel))
		}

		return nil
	})
	if walkErr != nil {
		return files
	}

	slices.Sort(files)

	return files
}

func functions(text, raw string) []function {
	found := []function{}

	for _, loc := range funcName.FindAllStringSubmatchIndex(text, -1) {
		item := function{
			name:    text[loc[2]:loc[3]],
			marks:   marksBefore(text[:loc[0]]),
			clauses: scanClauses(text, raw, loc[1]),
		}

		if len(item.marks) > 0 || len(item.clauses) > 0 {
			found = append(found, item)
		}
	}

	return found
}

func marksBefore(head string) []string {
	if cut := strings.LastIndexAny(head, "};"); cut >= 0 {
		head = head[cut+1:]
	}

	found := fnMark.FindAllStringSubmatch(head, -1)
	marks := make([]string, 0, len(found))

	for _, mark := range found {
		marks = append(marks, mark[1])
	}

	return marks
}

func scanClauses(text, raw string, from int) []clause {
	clauses := []clause{}

	for pos := from; pos < len(text); {
		next := strings.IndexAny(text[pos:], "{;")
		if next < 0 || text[pos+next] == ';' {
			return clauses
		}

		head := clauseHead.FindStringSubmatch(text[pos : pos+next])
		if head == nil {
			return clauses
		}

		end := closingBrace(text, pos+next+1)
		if end < 0 {
			return clauses
		}

		if head[1] == kindRequires || head[1] == kindEnsures {
			clauses = append(clauses, clause{
				kind: head[1],
				name: strings.Join(strings.Fields(head[2]), " "),
				body: dedent(raw[pos+next+1 : end]),
			})
		}

		pos = end + 1
	}

	return clauses
}

func closingBrace(text string, start int) int {
	depth := 1

	for idx := start; idx < len(text); idx++ {
		switch text[idx] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return idx
			}
		default:
		}
	}

	return -1
}

func dedent(body string) string {
	lines := strings.Split(strings.Trim(body, "\r\n"), "\n")
	indent := -1

	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}

		width := len(line) - len(strings.TrimLeft(line, " \t"))
		if indent < 0 || width < indent {
			indent = width
		}
	}

	indent = max(indent, 0)

	for idx, line := range lines {
		if len(line) >= indent {
			line = line[indent:]
		}

		lines[idx] = strings.TrimRight(line, " \t\r")
	}

	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func lemmas(text string) []Property {
	props := []Property{}

	open := false

	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\r\n")
		match := lemmaStart.FindStringSubmatch(line)

		switch {
		case match != nil:
			props = append(props, Property{
				Name:      clip(match[1], maxName),
				Status:    "",
				Says:      "A lemma the build proved",
				Scope:     "",
				Covers:    "",
				Statement: strings.TrimSpace(match[2]),
			})
			open = true
		case open && strings.TrimSpace(line) != "" && (line[0] == ' ' || line[0] == '\t'):
			last := &props[len(props)-1]
			last.Statement += " " + strings.TrimSpace(line)
		default:
			open = false
		}
	}

	for idx := range props {
		props[idx].Statement = clip(props[idx].Statement, maxStatement)
	}

	return props
}

func clean(text string) string {
	return skipText.ReplaceAllStringFunc(text, func(match string) string {
		blank := []byte(match)

		for idx, char := range blank {
			if char != '\n' {
				blank[idx] = ' '
			}
		}

		return string(blank)
	})
}
