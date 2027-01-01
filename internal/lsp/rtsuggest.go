package lsp

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/record"
)

const (
	nodeSuggest    = "suggest"
	suggestTitle   = "Help for open goals"
	suggestedGoals = 10
	suggestedEach  = 5
	recentRuns     = 20

	noOpenGoal = "No open goal in the last check."
	noMatch    = "Nothing here shares a word with this goal."
)

// offered is a function or lemma that states something, with the words of what it states.
type offered struct {
	words  map[string]bool
	states string
	target ide.Target
}

// openGoals are those of the newest check. A test run says nothing about goals.
func openGoals(root string) []goals.Goal {
	runs, _, err := record.Of(root).History(0, recentRuns)
	if err != nil {
		return nil
	}

	for index := range runs {
		if len(runs[index].Report.Tests) == 0 {
			return runs[index].Report.Goals
		}
	}

	return nil
}

func suggestRow(root string) Node {
	open := len(openGoals(root))
	if open == 0 {
		return row(nodeSuggest, suggestTitle, noOpenGoal)
	}

	out := row(nodeSuggest, suggestTitle, counted(open, "open goal"))
	out.More = true

	return out
}

// suggestions looks for each open goal through the project and the packages already fetched.
// Nothing is sent anywhere.
func (r *recorder) suggestions(ctx context.Context, root string) []Node {
	now, err := r.server.project(filepath.Join(root, "rtly.toml")).Wait(ctx)
	if err != nil {
		return []Node{row(nodeSuggest+":error", plain(err.Error()), "")}
	}

	all := offeredIn(now)
	used := map[string]int{}

	for index := range all {
		for word := range all[index].words {
			used[word]++
		}
	}

	open := openGoals(root)
	out := make([]Node, 0, min(len(open), suggestedGoals))

	for index := range open[:min(len(open), suggestedGoals)] {
		goal := &open[index]
		node := row(
			nodeSuggest+":"+strconv.Itoa(index),
			plain(goal.Function+": "+clipped(goal.Statement)),
			"matched by the words of the goal",
		)
		node.Open = r.place(root, goal.File, goal.Line)

		node.Children = r.matches(root, now, goal, all, used)

		if len(node.Children) == 0 {
			node.Detail = noMatch
		}

		out = append(out, node)
	}

	return out
}

func offeredIn(now *ide.Snapshot) []offered {
	found := now.Symbols("", 0)
	out := make([]offered, 0, len(found))

	for index := range found {
		one := &found[index]

		states := statedBy(now, one)
		if len(states) == 0 {
			continue
		}

		said := strings.Join(states, " ")
		out = append(out, offered{
			words: wordsOf(one.Item.Name + " " + said), states: said, target: *one,
		})
	}

	return out
}

// statedBy is what a lemma or a function says of itself, and nothing for all else.
func statedBy(now *ide.Snapshot, one *ide.Target) []string {
	if one.Item.Kind == ide.Lemma || one.Item.Kind == ide.Spec {
		return []string{one.Item.Signature}
	}

	file := now.File(one.File)
	if one.Item.Kind != ide.Func || one.Item.Test || file == nil || !file.States(&one.Item) {
		return nil
	}

	return clauses(file, &one.Item)
}

// matches are the candidates that share words with the goal, a rare word counting for more.
func (r *recorder) matches(
	root string, now *ide.Snapshot, goal *goals.Goal, all []offered, used map[string]int,
) []Node {
	type scored struct {
		one   *offered
		score float64
	}

	wanted := wordsOf(goal.Statement)
	own := filepath.Join(root, filepath.FromSlash(goal.File))

	var found []scored

	for index := range all {
		one := &all[index]
		// The function of the goal states the goal itself.
		if one.target.Item.Path == goal.Function && one.target.File == own {
			continue
		}

		score := 0.0

		for word := range wanted {
			if one.words[word] {
				score += 1 / float64(used[word])
			}
		}

		if score > 0 {
			found = append(found, scored{one: one, score: score})
		}
	}

	slices.SortStableFunc(found, func(one, other scored) int {
		return cmp.Compare(other.score, one.score)
	})

	out := make([]Node, 0, suggestedEach)

	for _, match := range found[:min(len(found), suggestedEach)] {
		target := &match.one.target

		from := "this project"
		if !target.Local {
			from = target.Package + " " + target.Version
		}

		node := row(
			nodeSuggest+":"+target.File+":"+strconv.Itoa(target.Item.At.Start),
			plain(target.Item.Name+" ("+from+")"),
			plain(clipped(match.one.states)),
		)
		node.Open = r.declared(now, target)
		out = append(out, node)
	}

	return out
}

func (r *recorder) declared(now *ide.Snapshot, one *ide.Target) *Location {
	file := now.File(one.File)
	if file == nil {
		return nil
	}

	doc := Document{URI: fileURI(one.File), Path: one.File, Text: file.Text, Version: 0}
	encoding := r.server.Encoding()

	return &Location{URI: doc.URI, Range: Range{
		Start: doc.Position(one.Item.At.Start, encoding),
		End:   doc.Position(one.Item.At.End, encoding),
	}}
}

// wordsOf are the parts of the names in a text, without those that nearly every contract has.
func wordsOf(text string) map[string]bool {
	common := strings.Fields("result old self as int nat true false forall exists requires " +
		"ensures fn pub lemma u8 u16 u32 u64 u128 usize i8 i16 i32 i64 i128 isize")
	out := map[string]bool{}

	for _, word := range strings.FieldsFunc(strings.ToLower(text), func(char rune) bool {
		return !unicode.IsLetter(char) && !unicode.IsDigit(char)
	}) {
		first, size := utf8.DecodeRuneInString(word)
		if size < len(word) && !unicode.IsDigit(first) && !slices.Contains(common, word) {
			out[word] = true
		}
	}

	return out
}
