package lsp

import (
	"strings"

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

// functionWords are the rules of a function as a list, in the order the file writes them.
func functionWords(item *ide.Item) string {
	var out []string

	for index := range item.Clauses {
		if said := ruleWords(item.Name, &item.Clauses[index]); said != "" {
			out = append(out, "- "+said)
		}
	}

	if len(out) == 0 {
		return ""
	}

	return "The rules as written:\n\n" + strings.Join(out, "\n")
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
