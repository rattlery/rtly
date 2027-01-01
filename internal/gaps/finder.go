package gaps

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/ide"
)

const (
	perFunction = 150 * time.Millisecond
	maxKept     = 10000
	shownInputs = 3
	shownAnswer = 3
	titleNames  = 2
	longest     = 24
	kept        = 8
	maxLate     = 3
	maxNamed    = 64
)

// Gap is an input for which the contract accepts answers that the code does not give.
type Gap struct {
	Inputs string `json:"inputs"`
	Code   string `json:"code"`
	brief  string
	Also   []string `json:"also"`
}

// Result is what was found for one function.
type Result struct {
	Function string
	Gaps     []Gap
	Tried    int
}

const NoOther = "No other answer found"

// Title is the line above the function.
func (r *Result) Title() string {
	if len(r.Gaps) == 0 {
		if r.Tried == 1 {
			return NoOther + " in 1 try"
		}

		return fmt.Sprintf("%s in %d tries", NoOther, r.Tried)
	}

	first := r.Gaps[0]
	out := "Contract also allows " + first.Also[0]

	if first.brief != "" {
		out += " when " + first.brief
	}

	return out
}

// short cuts the middle out of a value that is too long to read in a line.
func short(text string) string {
	runes := []rune(text)
	if len(runes) <= longest {
		return text
	}

	return string(runes[:kept]) + "…" + string(runes[len(runes)-kept:])
}

// Finder keeps results by the text of each function and of what it uses.
type Finder struct {
	kept map[[32]byte]*Result
	lock sync.Mutex
}

// NewFinder makes an empty finder.
func NewFinder() *Finder {
	return &Finder{kept: map[[32]byte]*Result{}, lock: sync.Mutex{}}
}

// Source is one file as it reads now.
type Source struct {
	finder   *Finder
	file     *ide.File
	named    map[string][]*ide.Item
	declared map[string]bool
	edges    []edge
	salt     [32]byte
}

// Source prepares the questions about one file.
func (f *Finder) Source(file *ide.File) *Source {
	out := &Source{
		finder:   f,
		file:     file,
		named:    map[string][]*ide.Item{},
		declared: map[string]bool{},
		edges:    edges(file),
		salt:     [32]byte{},
	}
	sum := sha256.New()

	for index := range file.Items {
		item := &file.Items[index]
		_, _ = sum.Write(
			fmt.Appendf(nil, "%d %s %t %t;", item.Kind, item.Path, item.Test, item.Ghost),
		)
		out.declared[item.Name] = true

		if item.Kind == ide.Func || item.Kind == ide.Const {
			out.named[item.Name] = append(out.named[item.Name], item)
		}
	}

	for _, one := range file.Uses {
		within := ""
		if module := out.module(one.At.Start); module != nil {
			within = module.Path
		}

		_, _ = sum.Write(
			fmt.Appendf(nil, "use %s %s %t %s;", one.Name, one.Path, one.InContract, within),
		)
		out.declared[one.Name] = true
	}

	out.salt = [32]byte(sum.Sum(nil))

	return out
}

// Asked says whether the function has a contract that says what it gives.
func Asked(item *ide.Item) bool {
	return item.Kind == ide.Func && !item.Test && !item.Ghost && item.Body.End > item.Body.Start &&
		item.Whole.End-item.Whole.Start <= maxText && item.Has(clauseEnsures)
}

// Kept gives the result that is already known. It is nil where there is nothing to say.
func (s *Source) Kept(item *ide.Item) (*Result, bool) {
	key, covered := s.key(item)
	if !covered {
		return nil, true
	}

	s.finder.lock.Lock()
	defer s.finder.lock.Unlock()

	found, ok := s.finder.kept[key]

	return found, ok
}

// Find looks for gaps in the contract of a function. It gives nil where there is nothing
// to say: no contract, or code or a contract that is not read for certain.
func (s *Source) Find(ctx context.Context, item *ide.Item) *Result {
	if !Asked(item) {
		return nil
	}

	if found, ok := s.Kept(item); ok {
		return found
	}

	out := s.search(ctx, item)
	// A search that was broken off says nothing about the next one.
	if ctx.Err() != nil {
		return out
	}

	key, ok := s.key(item)
	if !ok {
		return out
	}

	s.finder.lock.Lock()
	defer s.finder.lock.Unlock()

	if len(s.finder.kept) >= maxKept {
		clear(s.finder.kept)
	}

	s.finder.kept[key] = out

	return out
}

// PerFile is how long one pass over a file may take.
const PerFile = 2 * time.Second

// All looks at one function after another, until the context or the limit of a file ends,
// or stale says that the file reads differently now. What was found before is not looked
// at again.
func (s *Source) All(ctx context.Context, stale func() bool) {
	ctx, stop := context.WithTimeout(ctx, PerFile)
	defer stop()

	for index := range s.file.Items {
		item := &s.file.Items[index]
		if !Asked(item) {
			continue
		}

		if ctx.Err() != nil || stale() {
			return
		}

		s.Find(ctx, item)
	}
}

// reach is the function and every function and constant of the file that it names. It
// gives none where those are too many to read.
func (s *Source) reach(item *ide.Item) []*ide.Item {
	seen := map[*ide.Item]bool{item: true}
	queue := []*ide.Item{item}
	size := 0

	for index := 0; index < len(queue); index++ {
		one := queue[index]
		text := s.file.Text[one.Whole.Start:one.Whole.End]
		size += len(text)

		if size > maxTokens*maxWidth || len(seen) > maxNamed {
			return nil
		}

		for _, word := range ide.Lexemes(text) {
			for _, found := range s.named[text[word.Start:word.End]] {
				if !seen[found] && found.Whole.End-found.Whole.Start <= maxText {
					seen[found] = true
					queue = append(queue, found)
				}
			}
		}
	}

	return queue
}

// key covers where the function stands and everything that it reaches.
func (s *Source) key(item *ide.Item) ([32]byte, bool) {
	reached := s.reach(item)
	sum := sha256.New()
	_, _ = sum.Write(s.salt[:])
	_, _ = sum.Write(fmt.Appendf(nil, "%s;", item.Path))

	for one := s.inside(item.At.Start); one != nil; one = s.inside(one.At.Start) {
		_, _ = sum.Write(
			fmt.Appendf(nil, "%d %q;", one.Kind, s.file.Text[one.Whole.Start:one.Body.Start]),
		)
	}

	for _, one := range reached {
		_, _ = sum.Write(fmt.Appendf(nil, "%s;", one.Path))
		_, _ = sum.Write(one.Hash[:])
	}

	return [32]byte(sum.Sum(nil)), reached != nil
}

// subject is a compiled function with its contract.
type subject struct {
	called    *function
	constants []*big.Int
	requires  []claim
	ensures   []claim
}

func (s *subject) allowed(inputs []value) bool {
	env := append(slices.Clone(inputs), group())

	return !slices.ContainsFunc(s.requires, func(one claim) bool { return !one(env) })
}

func (s *subject) accepts(inputs []value, answer value) bool {
	env := append(slices.Clone(inputs), answer)

	return !slices.ContainsFunc(s.ensures, func(one claim) bool { return !one(env) })
}

func (s *Source) subject(item *ide.Item) *subject {
	unit := newUnit(s)
	unit.module, unit.generic = s.module(item.At.Start), s.generics(item)
	need(unit.plainNames() && !unit.openToGlobs())

	called, result := unit.compile(item)
	// A contract's name for the result that is also a parameter's could mean either.
	need(!slices.Contains(called.names, result))

	out := &subject{called: called, constants: s.constants(item), requires: nil, ensures: nil}
	reading := &contract{cursor: nil, unit: unit, names: nil, kinds: nil, byRef: nil, result: 0}

	for index, param := range called.params {
		reading.names = append(reading.names, called.names[index])
		reading.kinds = append(reading.kinds, lifted(param))
		reading.byRef = append(reading.byRef, param.final().ref)
	}

	for _, clause := range item.Clauses {
		switch clause.Kind {
		case clauseRequires:
			out.requires = append(out.requires, reading.holds(clause.Text))
		case clauseEnsures, clauseTotalWhen, clausePanicsIf:
		default:
			giveUp()
		}
	}

	reading.names = append(reading.names, result)
	reading.kinds = append(reading.kinds, lifted(called.result))
	reading.byRef = append(reading.byRef, false)

	for _, clause := range item.Clauses {
		if clause.Kind == clauseEnsures {
			out.ensures = append(out.ensures, reading.holds(clause.Text))
		}
	}

	need(len(out.ensures) > 0)

	return out
}

// constants are the numbers written in the function and in what it reaches.
func (s *Source) constants(item *ide.Item) []*big.Int {
	var out []*big.Int

	for _, one := range s.reach(item) {
		text := s.file.Text[one.Whole.Start:one.Whole.End]

		for _, word := range ide.Lexemes(text) {
			if word.Literal && len(out) < maxPool {
				if n := writtenNumber(text[word.Start:word.End]); n != nil {
					out = append(out, n)
				}
			}
		}
	}

	return out
}

// writtenNumber is the number that a literal writes, or nil.
func writtenNumber(literal string) *big.Int {
	if found, ok := byteLiteral(literal); ok {
		return big.NewInt(found)
	}

	n, ok := parseNumber(strings.ReplaceAll(literal, "_", ""))
	if !ok || n.BitLen() > wordBits {
		return nil
	}

	return n
}

// careful runs a read of untrusted text, and says whether it was understood.
func careful(read func()) (ok bool) { //nolint:nonamedreturns // set on recover
	defer func() {
		switch got := recover().(type) {
		case nil:
		case unsupported:
			ok = false
		default:
			panic(got)
		}
	}()

	read()

	return true
}

func inputsText(names []string, kinds []*typ, inputs []value) []string {
	parts := make([]string, len(inputs))
	for index := range inputs {
		parts[index] = names[index] + " = " + short(inputs[index].show(kinds[index]))
	}

	return parts
}

func briefly(parts []string) string {
	if len(parts) <= titleNames {
		return strings.Join(parts, ", ")
	}

	return strings.Join(parts[:titleNames], ", ") + ", …"
}

type weighed struct {
	gap  Gap
	size int
}

func (s *Source) search(ctx context.Context, item *ide.Item) *Result {
	var (
		out  *Result
		read *subject
	)

	// A contract that is always true has its own hint.
	if s.empty(item) || !careful(func() { read = s.subject(item) }) {
		return nil
	}

	kind := read.called.result.final()
	if kind.kind == kindUnit || kind.kind == kindSlice || kind.kind == kindNever ||
		kind.kind == kindAny {
		return nil
	}

	until := time.Now().Add(perFunction)
	pool := newPools(read.constants)

	if !careful(func() { out = read.hunt(ctx, pool, until) }) || out == nil {
		return nil
	}

	out.Function = item.Name

	return out
}

func (s *Source) empty(item *ide.Item) bool {
	var bodies []string

	for _, clause := range item.Clauses {
		if clause.Kind == clauseEnsures {
			bodies = append(bodies, clause.Text)
		}
	}

	always, _ := claims.Trivial(s.file.Text[item.At.End:item.Body.Start], bodies)

	return len(always) == len(bodies)
}

// hunter holds what one search has seen so far.
type hunter struct {
	subject *subject
	pool    *pools
	until   time.Time
	all     []weighed
	used    int
	late    int
	lost    bool
}

// try takes one set of inputs, and says whether it counts and whether to stop.
//
//nolint:gocritic,revive // nonamedreturns forbids the names they ask for
func (h *hunter) try(
	inputs []value,
) (bool, bool) {
	if !h.subject.allowed(inputs) {
		return false, false
	}

	given, panics, over := run(h.subject.called, inputs, h.until)
	if over {
		h.late++
		h.lost = h.late >= maxLate

		return false, h.lost
	}

	if panics {
		return false, false
	}

	// The code is proved against its contract, so a result outside it means a misreading.
	if !h.subject.accepts(inputs, given) {
		h.lost = true

		return false, true
	}

	h.used++

	if one, size := h.subject.gap(h.pool, inputs, given); len(one.Also) > 0 {
		h.all = append(h.all, weighed{gap: one, size: size})
	}

	return true, false
}

// hunt holds other answers against the contract, for one input after another. It gives nil
// where it cannot tell.
func (s *subject) hunt(ctx context.Context, pool *pools, until time.Time) *Result {
	found := &hunter{subject: s, pool: pool, until: until, all: nil, used: 0, late: 0, lost: false}

	pool.rows(s.called.params, func(inputs []value) (bool, bool) {
		if ctx.Err() != nil || time.Now().After(until) {
			// Where time ran out, the tries that were made still count.
			return false, true
		}

		return found.try(inputs)
	})

	if found.lost || found.used == 0 || ctx.Err() != nil {
		return nil
	}

	slices.SortStableFunc(found.all, func(a, b weighed) int { return cmp.Compare(a.size, b.size) })

	out := &Result{Function: "", Gaps: nil, Tried: found.used}
	for _, one := range found.all[:min(len(found.all), shownInputs)] {
		out.Gaps = append(out.Gaps, one.gap)
	}

	return out
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (s *subject) gap(pool *pools, inputs []value, given value) (Gap, int) {
	var near []*big.Int

	size := 0

	for _, one := range inputs {
		near = numbersIn(one, near)
		size += one.size()
	}

	result := s.called.result
	parts := inputsText(s.called.names, s.called.params, inputs)
	out := Gap{
		Inputs: strings.Join(parts, ", "),
		Code:   short(given.show(result)),
		brief:  briefly(parts),
		Also:   nil,
	}

	for _, answer := range pool.answers(result, given, near) {
		if s.accepts(inputs, answer) {
			out.Also = append(out.Also, short(answer.show(result)))
			if len(out.Also) == shownAnswer {
				break
			}
		}
	}

	return out, size
}
