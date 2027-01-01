package lsp

import (
	"strings"
	"unicode/utf8"

	"github.com/rattlery/rtly/internal/ide"
)

// ruleWords says what one rule of a function states, or "" for a clause that is no rule of a
// call. It repeats the contract and says nothing about whether it is proved.
func ruleWords(function string, clause *ide.Clause) string {
	rule := code(ide.Uncommented(clause.Text))
	name := code(function)

	switch strings.TrimSuffix(clause.Kind, "*") {
	case kindRequires:
		return "Before a call of " + name + ", the caller must make this true: " + rule
	case kindEnsures:
		return name + " states that this holds when it returns: " + rule
	case "total_if":
		return name + " states that it ends whenever this holds: " + rule
	case "panics_only_if":
		return name + " states that it panics only when this holds: " + rule
	default:
		return ""
	}
}

// The most characters that the rules of one kind take together on one line.
const joinedWidth = 80

// functionWords are the rules of a function as a list: what a call needs, what it states to hold
// after it, then the others.
func functionWords(item *ide.Item) string {
	var needs, gives, others []*ide.Clause

	for index := range item.Clauses {
		clause := &item.Clauses[index]

		switch strings.TrimSuffix(clause.Kind, "*") {
		case kindRequires:
			needs = append(needs, clause)
		case kindEnsures:
			gives = append(gives, clause)
		default:
			others = append(others, clause)
		}
	}

	out := together(item.Name, "Before the call, this must be true: ", needs)
	out = append(out, together(item.Name, "After it, "+code(item.Name)+" states: ", gives)...)

	for _, clause := range others {
		if said := ruleWords(item.Name, clause); said != "" {
			out = append(out, "- "+said)
		}
	}

	if len(out) == 0 {
		return ""
	}

	return "The rules as written:\n\n" + strings.Join(out, "\n")
}

// together says rules of one kind in one line, or each on its own where they are long.
func together(function, lead string, clauses []*ide.Clause) []string {
	if len(clauses) == 0 {
		return nil
	}

	rules := make([]string, len(clauses))
	width := 0

	for index, clause := range clauses {
		rules[index] = code(ide.Uncommented(clause.Text))
		width += utf8.RuneCountInString(rules[index])
	}

	if width > joinedWidth {
		each := make([]string, len(clauses))
		for index, clause := range clauses {
			each[index] = "- " + ruleWords(function, clause)
		}

		return each
	}

	last := len(rules) - 1
	said := rules[last]

	if last > 0 {
		said = strings.Join(rules[:last], ", ") + " and " + said
	}

	return []string{"- " + lead + said}
}

// ruleAt is the words for the rule whose keyword stands at the offset.
func ruleAt(file *ide.File, offset int) string {
	item := file.Enclosing(offset)
	if item == nil || item.Kind != ide.Func {
		return ""
	}

	for index := range item.Clauses {
		if item.Clauses[index].At.Start == offset {
			return ruleWords(item.Name, &item.Clauses[index])
		}
	}

	return ""
}
