// Package lint warns of contracts that say less than they seem to, and of what is left unproved.
package lint

import (
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/ide"
)

const (
	AlwaysTrue    = "always_true"
	NoResult      = "no_result"
	Contradiction = "contradiction"
	Unsafe        = "unsafe_code"
	Axiom         = "axiom"
	OpenProof     = "open_proof"
)

// Rules are the names that [lint] of rtly.toml and an allow comment take.
func Rules() []string {
	return []string{AlwaysTrue, NoResult, Contradiction, Unsafe, Axiom, OpenProof}
}

type Finding struct {
	Rule, Message string
	At            ide.Span
}

var (
	allowed = regexp.MustCompile(`(?://|--)\s*rattlery:\s*allow\(([^)\n]*)\)`)
	unclear = regexp.MustCompile(`\|\||∨|→|->|↔|∀|∃|¬|!|λ|\bforall\b|\bexists\b`)
	below   = regexp.MustCompile(`^([^<>=]+)<([^<>=]+)$`)
	atLeast = regexp.MustCompile(`^([^<>=]+)(?:>=|≥)([^<>=]+)$`)
)

// Check reads one file. A finding that a comment on its line, or the line above, allows is left out.
func Check(file *ide.File) []Finding {
	var out []Finding

	for index := range file.Items {
		item := &file.Items[index]

		if item.Kind == ide.Func && file.Lang == ide.Rattle {
			out = append(out, function(file, item)...)
		}
	}

	for _, at := range file.Axioms() {
		out = append(out, Finding{
			Rule: Axiom, At: at,
			Message: file.Text[at.Start:at.End] + " is an axiom: it is assumed, not proved",
		})
	}

	for _, at := range file.OpenProofs() {
		out = append(out, Finding{Rule: OpenProof, At: at, Message: "this is left open"})
	}

	return slices.DeleteFunc(out, func(one Finding) bool { return isAllowed(file.Text, &one) })
}

func isAllowed(text string, found *Finding) bool {
	start := strings.LastIndexByte(text[:found.At.Start], '\n') + 1
	if start > 0 {
		start = strings.LastIndexByte(text[:start-1], '\n') + 1
	}

	end := len(text)
	if next := strings.IndexByte(text[found.At.Start:], '\n'); next >= 0 {
		end = found.At.Start + next
	}

	for _, match := range allowed.FindAllStringSubmatch(text[start:end], -1) {
		rules := strings.FieldsFunc(match[1], func(char rune) bool {
			return char == ',' || char == ' '
		})
		if slices.Contains(rules, found.Rule) {
			return true
		}
	}

	return false
}

func function(file *ide.File, item *ide.Item) []Finding {
	var (
		out              []Finding
		ensures          []ide.Clause
		bodies, requires []string
		required         ide.Span
	)

	for _, clause := range item.Clauses {
		switch clause.Kind {
		case "ensures":
			ensures, bodies = append(ensures, clause), append(bodies, clause.Text)
		case "requires":
			requires, required = append(requires, clause.Text), clause.At
		default:
		}
	}

	head := item.Body.Start
	if head == 0 {
		head = item.Whole.End
	}

	always, silent := claims.Trivial(file.Text[item.At.End:head], bodies)
	for _, index := range always {
		out = append(out, Finding{
			Rule: AlwaysTrue, At: ensures[index].At,
			Message: "this ensures is always true, so it promises nothing",
		})
	}

	if silent {
		out = append(out, Finding{
			Rule: NoResult, At: ensures[0].At,
			Message: "no ensures of " + item.Name + " says anything about its result",
		})
	}

	if both := contradiction(requires); both != "" {
		out = append(out, Finding{
			Rule: Contradiction, At: required,
			Message: "requires contradicts itself on " + both + ", so no caller can meet it",
		})
	}

	return append(out, uncontracted(file, item)...)
}

func uncontracted(file *ide.File, item *ide.Item) []Finding {
	where, unsafe := file.Unsafe(item)
	if !unsafe || item.Has("requires", "ensures") {
		return nil
	}

	return []Finding{{
		Rule: Unsafe, At: where,
		Message: item.Name + " uses unsafe code and states no contract",
	}}
}

// contradiction gives the words that one requires puts below a bound and another at or over it.
func contradiction(requires []string) string {
	under, over := map[string]bool{}, []string{}

	for _, clause := range requires {
		if unclear.MatchString(clause) {
			continue
		}

		for _, part := range conjuncts(clause) {
			if found := below.FindStringSubmatch(part); found != nil {
				under[squash(found[1])+" "+squash(found[2])] = true
			}

			if found := atLeast.FindStringSubmatch(part); found != nil {
				over = append(over, squash(found[1])+" "+squash(found[2]))
			}
		}
	}

	for _, pair := range over {
		if under[pair] {
			left, right, _ := strings.Cut(pair, " ")

			return left + " and " + right
		}
	}

	return ""
}

func squash(text string) string { return strings.Join(strings.Fields(text), "") }

// conjuncts splits at the && and ∧ that no bracket holds.
func conjuncts(text string) []string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "&&", "∧"))

	var out []string

	depth, from := 0, 0

	for index, char := range text {
		switch char {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case '∧':
			if depth == 0 {
				out, from = append(out, text[from:index]), index+len("∧")
			}
		default:
		}
	}

	return unbracketed(append(out, text[from:]))
}

// unbracketed trims each part, and takes its brackets off where there are several.
func unbracketed(out []string) []string {
	for index := range out {
		part := strings.TrimSpace(out[index])
		if len(out) > 1 && strings.HasPrefix(part, "(") && strings.HasSuffix(part, ")") {
			part = part[1 : len(part)-1]
		}

		out[index] = part
	}

	return out
}
