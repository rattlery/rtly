package claims

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	core "github.com/rattlery/core/claims"
)

const (
	maxWeakLines = 5
	// core cuts a longer statement and ends it with an ellipsis, a rune or so under this.
	clippedFrom = 1996
	ensuresOpen = "ensures {"
	aboutInputs = " is proved, but no ensures mentions the result or a changed argument: " +
		"fine when it only says for which inputs the function returns"
)

var (
	comments   = regexp.MustCompile(`(?s)//[^\n]*|/\*.*?\*/`)
	oldCall    = regexp.MustCompile(`\bold\s*\(`)
	newState   = regexp.MustCompile(`\.new\b`)
	nextFn     = regexp.MustCompile(`\bfn\b`)
	clauseWord = regexp.MustCompile(
		`\b(requires|ensures|total_if|panics_only_if|canceled|always|spec|ghost|where)\b`,
	)
	namedResult = regexp.MustCompile(`^\(\s*([A-Za-z_]\w*)\s*:[^:]`)
	mutable     = regexp.MustCompile(`&\s*(?:'\w+\s+)?mut\b|\*\s*mut\b`)
	paramName   = regexp.MustCompile(`([A-Za-z_]\w*)\s*(?::|$)`)
	declaredFn  = regexp.MustCompile(`\bfn\s+([A-Za-z_]\w*)`)
	excludes    = regexp.MustCompile(`[¬≠!]`)
	exactType   = regexp.MustCompile(`^(?:[ui](?:8|16|32|64|128|size)|bool|Nat|Int)$`)
	connective  = regexp.MustCompile(
		`→|->|↔|&&|\|\||×|∧|∨|⊎|¬|!|=|≡|≠|<|>|≤|≥|,|λ|∀|∃|\bforall\b|\bexists\b`,
	)
)

// WeakClaims is Weak for claims already made.
func WeakClaims(dir string, raw []byte) []string {
	got, err := decoded(raw)
	if err != nil || isToolchain(dir) {
		return nil
	}

	return Weak(dir, got.Properties)
}

// Weak names the proved functions whose ensures say nothing about what they do.
func Weak(dir string, props []core.Property) []string {
	var order []string

	bodies := map[string][]string{}

	for _, prop := range props {
		body, found := ensuresBody(prop.Statement)
		if prop.Status != statusProved || !found {
			continue
		}

		if _, seen := bodies[prop.Covers]; !seen {
			order = append(order, prop.Covers)
		}

		bodies[prop.Covers] = append(bodies[prop.Covers], body)
	}

	var (
		out      []string
		declared map[string][]declaration
	)

	unsure := clipped(props)

	for _, covers := range order {
		if unsure[covers] {
			continue
		}

		if declared == nil {
			declared = declarations(dir)
		}

		name := covers[strings.LastIndex(covers, ":")+1:]
		found := signaturesOf(declared[name], bodies[covers][0])

		if line := weakLine(found, bodies[covers]); line != "" {
			out = append(out, covers+line)
		}
	}

	if extra := len(out) - maxWeakLines; extra > 0 {
		out = append(out[:maxWeakLines], "and "+strconv.Itoa(extra)+
			" more proved functions like these")
	}

	return out
}

// clipped names the functions with a proved clause that cannot be read whole.
func clipped(props []core.Property) map[string]bool {
	out := map[string]bool{}

	for _, prop := range props {
		if prop.Status == statusProved && len(prop.Statement) >= clippedFrom &&
			strings.HasSuffix(prop.Statement, "...") {
			out[prop.Covers] = true
		}
	}

	return out
}

func weakLine(found []signature, bodies []string) string {
	if slices.ContainsFunc(found, func(sig signature) bool { return sig.promises }) {
		return ""
	}

	empty := func(body string) bool { return alwaysTrue(body, found) }

	switch {
	case !slices.ContainsFunc(bodies, func(body string) bool { return !empty(body) }):
		return " has a weak proof: an ensures is always true (" + oneLine(bodies[0]) + ")"
	case silent(found, bodies):
		return aboutInputs
	default:
		return ""
	}
}

func ensuresBody(statement string) (string, bool) {
	_, after, found := strings.CutLast(statement, ensuresOpen)
	if !found || !strings.HasSuffix(after, "}") {
		return "", false
	}

	body := strings.TrimSuffix(after, "}")

	return strings.TrimSpace(comments.ReplaceAllString(body, "")), true
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

func bare(body string) string {
	text := oneLine(body)
	for strings.HasPrefix(text, "(") && closing(text, 0) == len(text)-1 {
		text = strings.TrimSpace(text[1 : len(text)-1])
	}

	return text
}

// reflexive gives the side and the operator of a clause that compares a thing with itself.
//
//nolint:gocritic,revive // nonamedreturns forbids the names they ask for
func reflexive(body string) (string, string) {
	text := bare(body)

	for _, operator := range []string{"≡", "==", "↔", "≤", "≥", "<=", ">="} {
		left, right, found := strings.Cut(text, operator)
		left = strings.TrimSpace(left)

		if found && left != "" && left == strings.TrimSpace(right) &&
			!connective.MatchString(left) {
			return left, operator
		}
	}

	return "", ""
}

// alwaysTrue trusts a comparison other than ≡ and ↔ only for types without a value like NaN.
func alwaysTrue(body string, found []signature) bool {
	if text := bare(body); text == "true" || text == "⊤" {
		return true
	}

	side, operator := reflexive(body)

	switch operator {
	case "":
		return false
	case "≡", "↔":
		return true
	default:
		return len(found) > 0 &&
			!slices.ContainsFunc(found, func(sig signature) bool { return !sig.exact[side] })
	}
}

// Trivial judges the ensures bodies of one function that is read, not proved. rest is its source
// from behind the name to its body. It gives the bodies that are always true, and whether the
// others still say nothing about the result or a changed argument.
func Trivial(rest string, bodies []string) ([]int, bool) {
	rest = comments.ReplaceAllString(rest, "")

	sig, returns := readSignature(rest)
	if !returns || sig.promises || len(bodies) == 0 {
		return nil, false
	}

	var always []int

	stripped := make([]string, len(bodies))
	for index, body := range bodies {
		stripped[index] = strings.TrimSpace(comments.ReplaceAllString(body, ""))
		if alwaysTrue(stripped[index], []signature{sig}) {
			always = append(always, index)
		}
	}

	quiet := len(always) == 0 && !strings.Contains(rest, "ensures*") &&
		silent([]signature{sig}, stripped)

	return always, quiet
}

// closing gives the place of the bracket that closes the one at open, or -1.
func closing(text string, open int) int {
	depth := 0

	for index := open; index < len(text); index++ {
		switch text[index] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 {
				return index
			}
		default:
		}
	}

	return -1
}

func rattleSources(dir string) []string {
	var out []string

	//nolint:errcheck // an unreadable folder holds no source
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return filepath.SkipDir
		case entry.IsDir() && path != dir && skipped(entry.Name()):
			return filepath.SkipDir
		case !entry.IsDir() && (strings.HasSuffix(path, ".rt") || strings.HasSuffix(path, ".rs")):
			raw, readErr := os.ReadFile(path) //nolint:gosec // the package folder
			if readErr == nil {
				out = append(out, comments.ReplaceAllString(string(raw), ""))
			}
		default:
		}

		return nil
	})

	return out
}

type declaration struct {
	rest     string
	squashed string
}

// declarations reads the sources once and files each function under its name.
func declarations(dir string) map[string][]declaration {
	out := map[string][]declaration{}

	for _, source := range rattleSources(dir) {
		for _, match := range declaredFn.FindAllStringSubmatchIndex(source, -1) {
			rest := source[match[1]:]
			if end := nextFn.FindStringIndex(rest); end != nil {
				rest = rest[:end[0]]
			}

			name := source[match[2]:match[3]]
			out[name] = append(out[name], declaration{rest: rest, squashed: squash(rest)})
		}
	}

	return out
}

type signature struct {
	exact    map[string]bool
	result   string
	mutated  []string
	shared   []string
	params   []string
	promises bool
}

// silent holds only when every function that could be this one has something to say and does not.
func silent(found []signature, bodies []string) bool {
	for idx := range found {
		sig := &found[idx]
		if sig.result == "" && len(sig.mutated) == 0 {
			return false
		}

		for _, body := range bodies {
			if body == "⊥" || body == "false" || sig.spokenOf(body) {
				return false
			}
		}
	}

	return len(found) > 0
}

// spokenOf is true when in doubt: a shared reference may hide state, and a clause that excludes
// an input or relates two of them says when the function returns.
func (s *signature) spokenOf(body string) bool {
	if _, operator := reflexive(body); operator != "" && !alwaysTrue(body, []signature{*s}) {
		return true
	}

	named := func(name string) bool { return word(name).MatchString(body) }
	inputs := 0

	for _, name := range s.params {
		if named(name) {
			inputs++
		}
	}

	return s.mentionedIn(body) || slices.ContainsFunc(s.shared, named) ||
		inputs > 1 || inputs == 1 && excludes.MatchString(body)
}

func (s *signature) mentionedIn(body string) bool {
	body = withoutOld(body)
	if newState.MatchString(body) || s.result != "" && word(s.result).MatchString(body) {
		return true
	}

	return slices.ContainsFunc(s.mutated, func(name string) bool {
		return slices.ContainsFunc(word(name).FindAllStringIndex(body, -1), func(at []int) bool {
			return !strings.HasPrefix(body[at[1]:], ".old")
		})
	})
}

func word(name string) *regexp.Regexp {
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`)
}

func withoutOld(body string) string {
	for {
		found := oldCall.FindStringIndex(body)
		if found == nil {
			return body
		}

		end := closing(body, found[1]-1)
		if end < 0 {
			return body
		}

		body = body[:found[0]] + " " + body[end+1:]
	}
}

func squash(text string) string { return strings.Join(strings.Fields(text), "") }

func signaturesOf(declared []declaration, body string) []signature {
	want := "{" + squash(body) + "}"

	var out []signature

	for _, one := range declared {
		// A spatial clause may speak of the result where the plain ones do not.
		if !strings.Contains(one.squashed, want) || strings.Contains(one.rest, "ensures*") {
			continue
		}

		if sig, ok := readSignature(one.rest); ok {
			out = append(out, sig)
		}
	}

	return out
}

// readSignature reads what follows the name. It fails for a function that never returns.
func readSignature(rest string) (signature, bool) {
	var none signature

	open := paramsStart(rest)
	if open < 0 {
		return none, false
	}

	end := closing(rest, open)
	if end < 0 {
		return none, false
	}

	result, kind, returns := resultName(rest[end+1:])
	sig := signature{
		result: result, mutated: nil, shared: nil, params: nil,
		exact:    map[string]bool{result: exactType.MatchString(kind)},
		promises: strings.Contains(rest, "panics_only_if") || strings.Contains(rest, "total_if"),
	}
	sig.readParams(rest[open+1 : end])

	return sig, returns
}

func paramsStart(rest string) int {
	angles := 0

	for index, char := range rest {
		switch {
		case char == '<':
			angles++
		case char == '>' && !strings.HasSuffix(rest[:index], "-"):
			angles--
		case char == '(' && angles <= 0:
			return index
		default:
		}
	}

	return -1
}

func (s *signature) readParams(params string) {
	for _, param := range splitParams(params) {
		name, kind := "self", ""

		if !strings.HasSuffix(strings.TrimSpace(param), "self") {
			found := paramName.FindStringSubmatch(param)
			if found == nil {
				continue
			}

			name = found[1]
			_, kind, _ = strings.Cut(param, ":")
		}

		s.params = append(s.params, name)
		s.exact[name] = exactType.MatchString(strings.TrimSpace(kind))

		switch {
		case mutable.MatchString(param):
			s.mutated = append(s.mutated, name)
		case strings.Contains(param, "&"):
			s.shared = append(s.shared, name)
		default:
		}
	}
}

// resultName gives the result's name and type. The name is empty for a function without a result,
// and the last value is false for one that never returns.
//
//nolint:gocritic,revive // nonamedreturns forbids the names they ask for
func resultName(rest string) (string, string, bool) {
	tail, returns := strings.CutPrefix(strings.TrimSpace(rest), "->")
	if !returns {
		return "", "", true
	}

	if stop := strings.IndexAny(tail, "{;"); stop >= 0 {
		tail = tail[:stop]
	}

	if stop := clauseWord.FindStringIndex(tail); stop != nil {
		tail = tail[:stop[0]]
	}

	switch tail = strings.TrimSpace(tail); {
	case tail == "!":
		return "", "", false
	case tail == "()":
		return "", "", true
	case namedResult.MatchString(tail):
		_, kind, _ := strings.Cut(strings.TrimSuffix(tail, ")"), ":")

		return namedResult.FindStringSubmatch(tail)[1], strings.TrimSpace(kind), true
	default:
		return "result", tail, true
	}
}

func splitParams(text string) []string {
	var out []string

	depth, from := 0, 0

	for index := range len(text) {
		switch text[index] {
		case '(', '[', '{', '<':
			depth++
		case ')', ']', '}':
			depth--
		case '>':
			if index == 0 || text[index-1] != '-' {
				depth--
			}
		case ',':
			if depth == 0 {
				out, from = append(out, text[from:index]), index+1
			}
		default:
		}
	}

	return append(out, text[from:])
}
