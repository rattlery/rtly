package ide

import (
	"slices"
	"strconv"
	"strings"
)

// Typed is the type of a name or an expression, as the source text alone gives it.
type Typed struct {
	// Name is empty for an expression.
	Name, Type string
	At         Span
}

type form uint8

const (
	formNamed form = iota
	formRef
	formTuple
	formSlice
	formArray
	formParam
	// formIterator is only ever looped over, never shown.
	formIterator
)

// shape is a type. A nil shape, also inside another, is one that is not known.
type shape struct {
	// item is the declaration, where the name is one of the index.
	item *Target
	// name is the written path, the name of a type parameter or the length of an array.
	name string
	args []*shape
	form form
	mut  bool
}

// maxNodes ends types that are too large to show.
const maxNodes = 48

const (
	typeBool   = "bool"
	typeChar   = "char"
	typeStr    = "str"
	typeU8     = "u8"
	typeU32    = "u32"
	typeUsize  = "usize"
	typeString = "String"
	typeVec    = "Vec"
	typeOption = "Option"
	typeResult = "Result"
)

const (
	kwElse  = "else"
	kwWhile = "while"
	nameOk  = "Ok"
	nameErr = "Err"

	methodNew  = "new"
	methodLen  = "len"
	methodText = "to_string"
)

// isIntegerName says that the name is one of the integer types.
func isIntegerName(name string) bool {
	return name != "" && (name[0] == 'u' || name[0] == 'i') &&
		slices.Contains([]string{"8", "16", "32", "64", "128", "size"}, name[1:])
}

func nominal(name string, args ...*shape) *shape {
	return &shape{item: nil, name: name, args: args, form: formNamed, mut: false}
}

func wrap(kind form, mut bool, args ...*shape) *shape {
	return &shape{item: nil, name: "", args: args, form: kind, mut: mut}
}

func unit() *shape { return wrap(formTuple, false) }

func (t *shape) elem() *shape {
	if t == nil || len(t.args) == 0 {
		return nil
	}

	return t.args[0]
}

// bare is the type behind all its references.
func (t *shape) bare() *shape {
	for t != nil && t.form == formRef {
		t = t.elem()
	}

	return t
}

// foreign says that the type has the name, and it is not a declaration of the project.
func (t *shape) foreign(name string) bool {
	return t != nil && t.form == formNamed && t.name == name && (t.item == nil || !t.item.Local)
}

// text writes the type, and fails where any part of it is not known.
func (t *shape) text() (string, bool) {
	var out strings.Builder

	left := maxNodes
	if !t.write(&out, &left) {
		return "", false
	}

	return out.String(), true
}

func (t *shape) write(out *strings.Builder, left *int) bool {
	*left--
	if t == nil || *left < 0 {
		return false
	}

	switch t.form {
	case formRef:
		return t.writeRef(out, left)
	case formTuple:
		return t.writeTuple(out, left)
	case formSlice, formArray:
		return t.writeSequence(out, left)
	case formNamed, formParam:
		_, _ = out.WriteString(t.name)

		return len(t.args) == 0 || writeList(out, left, "<", t.args, ">")
	case formIterator:
		return false
	default:
	}

	return false
}

func (t *shape) writeSequence(out *strings.Builder, left *int) bool {
	closed := "]"
	if t.form == formArray {
		closed = "; " + t.name + "]"
	}

	return writeList(out, left, "[", t.args, closed)
}

func (t *shape) writeTuple(out *strings.Builder, left *int) bool {
	closed := ")"
	if len(t.args) == 1 {
		closed = ",)"
	}

	return writeList(out, left, "(", t.args, closed)
}

func (t *shape) writeRef(out *strings.Builder, left *int) bool {
	mark := "&"
	if t.mut {
		mark = "&mut "
	}

	_, _ = out.WriteString(mark)

	return t.elem().write(out, left)
}

func writeList(out *strings.Builder, left *int, open string, parts []*shape, closed string) bool {
	_, _ = out.WriteString(open)

	for index, part := range parts {
		if index > 0 {
			_, _ = out.WriteString(", ")
		}

		if !part.write(out, left) {
			return false
		}
	}

	_, _ = out.WriteString(closed)

	return true
}

// typer reads the types of one request.
type typer struct {
	of    *Snapshot
	memo  map[bindingAt]*shape
	depth int
}

type bindingAt struct {
	file  string
	index int
}

// unitOf is one file as the typer reads it.
type unitOf struct {
	*facts

	typing *typer
	in     *reader
}

// scoped is what the items around a place declare.
type scoped struct {
	self   *shape
	params map[string]bool
	consts map[string]bool
}

func (s *Snapshot) typer() *typer {
	return &typer{of: s, memo: map[bindingAt]*shape{}, depth: 0}
}

func (t *typer) unit(from *source) *unitOf {
	in := t.of.reader(from)

	return &unitOf{facts: in.facts, typing: t, in: in}
}

func (t *typer) rattle(name string) *unitOf {
	from := t.of.files[key(name)]
	if from == nil {
		return nil
	}

	out := t.unit(from)
	if out.file.Lang != Rattle {
		return nil
	}

	return out
}

// LetTypes is the type of each name that a let in the span binds without writing its type.
func (s *Snapshot) LetTypes(name string, within Span) []Typed {
	file := s.typer().rattle(name)
	if file == nil {
		return nil
	}

	var out []Typed

	for index := range file.binds {
		one := &file.binds[index]
		if one.at.Start < within.Start || one.at.Start >= within.End || one.mode != assigned ||
			file.is(one.first-1) != "=" || file.inContract(one.at.Start) {
			continue
		}

		if text, ok := file.binding(index).text(); ok {
			out = append(out, Typed{Name: one.name, Type: text, At: one.at})
		}
	}

	slices.SortFunc(out, func(one, other Typed) int { return one.At.Start - other.At.Start })

	return out
}

// TypeAt is the type of the local or the expression that the word at the offset stands for.
func (s *Snapshot) TypeAt(name string, offset int) (Typed, bool) {
	none := Typed{Name: "", Type: "", At: Span{Start: 0, End: 0}}

	file := s.typer().rattle(name)
	if file == nil || file.inContract(offset) {
		return none, false
	}

	pos := file.at(offset)
	if pos >= len(file.all) || file.start(pos) > offset {
		pos--
	}

	if pos < 0 || pos >= len(file.all) || offset >= file.stop(pos+1) || file.attribute(pos) {
		return none, false
	}

	found, label := file.spot(pos)

	text, ok := found.text()
	if !ok {
		return none, false
	}

	return Typed{
		Name: label,
		Type: text,
		At:   Span{Start: file.start(pos), End: file.stop(pos + 1)},
	}, true
}

func (u *unitOf) attribute(pos int) bool {
	for open := u.openOf(pos); u.is(open) != ""; open = u.openOf(open) {
		if u.is(open) == "[" &&
			(u.is(open-1) == "#" || u.is(open-1) == "!" && u.is(open-len("#!")) == "#") {
			return true
		}

		if open == 0 {
			break
		}
	}

	return false
}

func (u *unitOf) raw(pos int) string {
	if pos < 0 || pos >= len(u.all) {
		return ""
	}

	return u.text[u.all[pos].start:u.all[pos].end]
}

func (u *unitOf) literal(pos int) bool {
	return pos >= 0 && pos < len(u.all) && u.all[pos].class == literal
}

// spot is the type of what the lexeme at pos stands for, with the name where it is a local.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (u *unitOf) spot(pos int) (*shape, string) {
	if u.literal(pos) {
		return literalShape(u.raw(pos)), ""
	}

	word := u.is(pos)
	if !u.isWord(pos) || word == kwTrue || word == kwFalse {
		return boolean(word), ""
	}

	for _, index := range u.bound[word] {
		if u.binds[index].at.Start == u.start(pos) {
			return u.binding(index), word
		}
	}

	if u.is(pos-1) == "." {
		if u.is(pos-len("..")) == "." {
			return u.value(pos), ""
		}

		return u.member(pos), ""
	}

	return u.named(pos)
}

func boolean(word string) *shape {
	if word == kwTrue || word == kwFalse {
		return nominal(typeBool)
	}

	return nil
}

// value is the type of the local that the word means.
func (u *unitOf) value(pos int) *shape {
	index := u.local(u.is(pos), u.start(pos))
	if index < 0 {
		return nil
	}

	return u.binding(index)
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (u *unitOf) named(pos int) (*shape, string) {
	declares := []string{
		"fn",
		kwStruct,
		kwEnum,
		kwTrait,
		kwMod,
		kwType,
		kwUnion,
		kwImpl,
		"->",
		kwDyn,
		kwFor,
	}
	if u.is(pos+1) == "::" || slices.Contains(declares, u.is(pos-1)) {
		return nil, ""
	}

	start := pos
	for u.is(start-1) == "::" && u.isWord(start-2) { //nolint:mnd // the word before the sign
		start -= 2
	}

	if start == pos && u.local(u.is(pos), u.start(pos)) >= 0 {
		return u.localNamed(pos)
	}

	headed := u.is(pos+1) != "{" || u.is(start-1) == ":" || slices.Contains(declares, u.is(start-1))

	found, end := u.primary(start, headed)
	if end <= pos {
		return nil, ""
	}

	return found, ""
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (u *unitOf) localNamed(pos int) (*shape, string) {
	index := u.local(u.is(pos), u.start(pos))
	if u.binds[index].mode == generic || u.is(pos+1) == "(" {
		return nil, ""
	}

	return u.binding(index), u.is(pos)
}

// member is the type of the field or the method call whose name is at pos.
func (u *unitOf) member(pos int) *shape {
	end := pos + 1
	if u.is(end) == "::" && u.is(end+1) == "<" {
		end = u.findTyped(end+2, len(u.all), ">") + 1 //nolint:mnd // behind the angle bracket
	}

	if u.is(end) == "(" {
		end = u.after(end)
	}

	start := pos - 1
	for more := true; more && start > 0; {
		start, more = u.in.back(start)
	}

	if u.is(start-1) == "." || u.is(start-1) == "::" {
		return nil
	}

	found, stop := u.postfixed(start, end, false)
	if stop != end {
		return nil
	}

	return found
}

func literalShape(text string) *shape {
	switch {
	case text == "":
		return nil
	case text[0] >= '0' && text[0] <= '9':
		return numberShape(text)
	case strings.HasPrefix(text, "b"):
		return byteShape(text)
	default:
		return quotedShape(text)
	}
}

func quotedShape(text string) *shape {
	switch {
	case strings.HasPrefix(text, "\"") || strings.HasPrefix(text, "r\"") || strings.HasPrefix(text, "r#"):
		return wrap(formRef, false, nominal(typeStr))
	case len(text) > 1 && strings.HasPrefix(text, "'") && strings.HasSuffix(text, "'"):
		return nominal(typeChar)
	default:
		return nil
	}
}

// byteShape is the type of a byte or a byte string. One with escapes has a length left unread.
func byteShape(text string) *shape {
	switch {
	case strings.HasPrefix(text, "b'"):
		return nominal(typeU8)
	case !strings.HasPrefix(text, "b\"") || strings.Contains(text, "\\"):
		return nil
	}

	length := strconv.Itoa(len(text) - len("b\"\""))

	return wrap(formRef, false, &shape{
		item: nil, name: length, args: []*shape{nominal(typeU8)}, form: formArray, mut: false,
	})
}

// numberShape knows a number only by its suffix, since its use decides the type of any other.
func numberShape(text string) *shape {
	if strings.HasPrefix(text, "0x") && strings.HasSuffix(text, "f32") {
		return nil
	}

	for _, suffix := range preludeNames {
		number := isIntegerName(suffix) || suffix == "f32" || suffix == "f64"
		if number && strings.HasSuffix(text, suffix) {
			return nominal(suffix)
		}
	}

	return nil
}

// binding is the type of a local or a parameter.
func (u *unitOf) binding(index int) *shape {
	key := bindingAt{file: u.in.from.path, index: index}
	if found, ok := u.typing.memo[key]; ok {
		return found
	}

	if u.typing.depth > maxTypes {
		return nil
	}

	u.typing.memo[key] = nil
	u.typing.depth++
	out := u.bindingNow(&u.binds[index])
	u.typing.depth--
	u.typing.memo[key] = out

	return out
}

func (u *unitOf) bindingNow(one *binding) *shape {
	if u.inContract(one.at.Start) {
		return nil
	}

	name := u.at(one.at.Start)

	//nolint:exhaustive // the other bindings have no type in the text
	switch one.mode {
	case ownSelf:
		return u.receiverShape(name)
	case annotated:
		return u.fromWritten(one, name)
	case assigned:
		return u.fromValue(one, name)
	case iterated:
		return u.fromLoop(one, name)
	default:
		return nil
	}
}

// receiverShape is the type of self, by what stands before it.
func (u *unitOf) receiverShape(pos int) *shape {
	self := u.around(u.start(pos)).self
	before := pos - 1

	mut := u.is(before) == kwMut
	if mut {
		before--
	}

	if u.literal(before) {
		before--
	}

	if u.is(before) == "&" {
		return wrapped(mut, self)
	}

	return self
}

func wrapped(mut bool, elem *shape) *shape {
	if elem == nil {
		return nil
	}

	return wrap(formRef, mut, elem)
}

// fromWritten reads a binding whose pattern has its type behind a colon.
func (u *unitOf) fromWritten(one *binding, name int) *shape {
	colon := one.first - 1
	if u.is(colon) != ":" {
		return nil
	}

	var start int

	if one.kind == Local {
		start = u.patternStart(name, kwLet)
	} else {
		start = u.patternStart(colon, "(", ",", "|")
	}

	if start < 0 {
		return nil
	}

	held, end := u.typeAt(one.first, u.around(one.at.Start))
	if !slices.Contains([]string{",", ")", "=", ";", "|", kwElse}, u.is(end)) {
		return nil
	}

	return u.take(start, colon, held, byValue, name)
}

// patternStart walks back from pos over whole groups to one of the marks, or gives -1.
func (u *unitOf) patternStart(pos int, marks ...string) int {
	for place := pos - 1; place >= 0; place-- {
		text := u.is(place)

		switch {
		case slices.Contains(marks, text):
			return place + 1
		case text == ")" || text == "]" || text == "}":
			place = min(u.pair[place], place)
		case text == ";" || text == "=" || text == "=>":
			return -1
		default:
		}
	}

	return -1
}

// fromValue reads a binding of a let or of a match arm.
func (u *unitOf) fromValue(one *binding, name int) *shape {
	switch u.is(one.first - 1) {
	case "=":
		start := u.patternStart(name, kwLet)
		if start < 0 {
			return nil
		}

		before := u.is(start - 2) //nolint:mnd // the word before let
		conditional := before == "if" || before == kwWhile || before == "&"

		held, end := u.expression(one.first, conditional)
		if !u.ends(end, conditional) {
			return nil
		}

		return u.take(start, one.first-1, held, byValue, name)
	case kwMatch:
		start := u.at(one.from)

		held, end := u.expression(one.first, true)
		if u.is(end) != "{" || end != one.last {
			return nil
		}

		arrow := u.find(start, len(u.all), "=>")

		return u.take(start, u.find(start, arrow, "if"), held, byValue, name)
	default:
		return nil
	}
}

// ends says that a let's value stops at end, so nothing of it was left unread.
func (u *unitOf) ends(end int, conditional bool) bool {
	next := u.is(end)

	return next == ";" || next == kwElse ||
		conditional && (next == "{" || next == "&" && u.is(end+1) == "&")
}

// fromLoop reads a binding of a for loop.
func (u *unitOf) fromLoop(one *binding, name int) *shape {
	start := u.patternStart(name, kwFor)
	if start < 0 {
		return nil
	}

	held, end := u.expression(one.first, true)
	if u.is(end) == "." && u.is(end+1) == "." {
		held, end = u.upTo(held, one.first, end)
	} else {
		held = element(held)
	}

	if end != one.last {
		return nil
	}

	return u.take(start, one.first-1, held, byValue, name)
}

// upTo is what a loop over a range gives: the integer type of either end.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (u *unitOf) upTo(from *shape, first, dots int) (*shape, int) {
	second := dots + len("..")
	if u.is(second) == "=" {
		second++
	}

	until, end := u.expression(second, true)
	if from != nil && isInteger(from) && (until != nil || u.unsuffixed(second, end)) {
		return from, end
	}

	if until != nil && isInteger(until) && u.unsuffixed(first, dots) {
		return until, end
	}

	return nil, end
}

// unsuffixed says that the lexemes are one whole number that takes any integer type.
func (u *unitOf) unsuffixed(pos, end int) bool {
	text := u.raw(pos)

	return end == pos+1 && u.literal(pos) && text[0] >= '0' && text[0] <= '9' &&
		numberShape(text) == nil
}

func isInteger(held *shape) bool {
	return held.form == formNamed && held.item == nil && isIntegerName(held.name)
}

// element is what a loop over a value of the type gives.
func element(held *shape) *shape {
	switch {
	case held == nil:
		return nil
	case held.form == formIterator || held.form == formArray || held.foreign(typeVec):
		return held.elem()
	case held.form == formRef:
		inner := held.elem()
		if inner == nil || !sequence(inner) {
			return nil
		}

		return wrapped(held.mut, inner.elem())
	default:
		return nil
	}
}

func sequence(held *shape) bool {
	return held.form == formSlice || held.form == formArray || held.foreign(typeVec)
}

// around is what the items that hold the offset declare.
func (u *unitOf) around(offset int) *scoped {
	out := &scoped{self: nil, params: map[string]bool{}, consts: map[string]bool{}}

	var holders []*Item

	for index := range u.file.Items {
		item := &u.file.Items[index]
		if item.Whole.Start <= offset && offset < item.Whole.End {
			holders = append(holders, item)
		}
	}

	slices.SortStableFunc(
		holders,
		func(one, other *Item) int { return one.Whole.Start - other.Whole.Start },
	)

	for _, item := range holders {
		//nolint:exhaustive // the other items declare no type parameter
		switch item.Kind {
		case Impl:
			u.header(item, out)
		case Trait:
			out.self = &shape{item: nil, name: selfType, args: nil, form: formParam, mut: false}
			out.params[selfType] = true
			u.declare(u.at(item.At.End), out)
		case Func, Struct, Enum, Alias:
			u.declare(u.at(item.At.End), out)
		default:
		}
	}

	return out
}

// header reads the type parameters of an impl and the type it is on.
func (u *unitOf) header(item *Item, out *scoped) {
	pos := u.at(item.Whole.Start)
	for pos < len(u.all) && u.is(pos) != kwImpl {
		pos = max(u.after(pos), pos+1)
	}

	pos++
	if u.is(pos) == "<" {
		pos = u.declare(pos, out)
	}

	self, end := u.typeAt(pos, out)
	if u.is(end) == kwFor {
		self, _ = u.typeAt(end+1, out)
	}

	out.self = self
}

// declare notes the parameters in the angle brackets at open, and gives the place behind them.
func (u *unitOf) declare(open int, out *scoped) int {
	names, constant, end := u.parameters(open)
	for _, name := range names {
		out.params[name] = true
		out.consts[name] = constant[name]
	}

	return end
}

// parameters lists the type and const parameters in the angle brackets at open.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (u *unitOf) parameters(open int) ([]string, map[string]bool, int) {
	if u.is(open) != "<" {
		return nil, nil, open
	}

	var names []string

	constant := map[string]bool{}
	pos := open + 1

	for pos < len(u.all) && u.is(pos) != ">" {
		next := u.findTyped(pos, len(u.all), ",", ">")

		switch {
		case u.is(pos) == kwConst:
			names = append(names, u.is(pos+1))
			constant[u.is(pos+1)] = true
		case u.isWord(pos):
			names = append(names, u.is(pos))
		default:
		}

		if u.is(next) != "," {
			return names, constant, next + 1
		}

		pos = next + 1
	}

	return names, constant, pos + 1
}

// typeAt reads the type that is written at pos, and gives the place behind it.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (u *unitOf) typeAt(pos int, within *scoped) (*shape, int) {
	if u.typing.depth > maxTypes || pos >= len(u.all) {
		return nil, pos
	}

	u.typing.depth++
	defer func() { u.typing.depth-- }()

	switch u.is(pos) {
	case "&":
		next := pos + 1
		if u.literal(next) {
			next++
		}

		mut := u.is(next) == kwMut
		if mut {
			next++
		}

		elem, end := u.typeAt(next, within)

		return wrapped(mut, elem), end
	case "(":
		return u.typeTuple(pos, within)
	case "[":
		return u.typeSequence(pos, within)
	default:
		return u.typePath(pos, within)
	}
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (u *unitOf) typeTuple(open int, within *scoped) (*shape, int) {
	closed := u.pair[open]
	if closed <= open || closed >= len(u.all) {
		return nil, open
	}

	var parts []*shape

	trailing := false

	for pos := open + 1; pos < closed; {
		next := u.findTyped(pos, closed, ",")
		part, end := u.typeAt(pos, within)

		if end != next {
			part = nil
		}

		parts = append(parts, part)
		trailing = next < closed
		pos = next + 1
	}

	if len(parts) == 1 && !trailing {
		return parts[0], closed + 1
	}

	return wrap(formTuple, false, parts...), closed + 1
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (u *unitOf) typeSequence(open int, within *scoped) (*shape, int) {
	closed := u.pair[open]
	if closed <= open || closed >= len(u.all) {
		return nil, open
	}

	elem, end := u.typeAt(open+1, within)

	switch {
	case end == closed:
		return wrap(formSlice, false, elem), closed + 1
	case u.is(end) == ";" && end+2 == closed:
		return &shape{
			item: nil,
			name: u.raw(end + 1),
			args: []*shape{elem},
			form: formArray,
			mut:  false,
		}, closed + 1
	default:
		return nil, closed + 1
	}
}

// segments reads the path at pos: its names, the types given to it and the place behind it.
//
//nolint:gocritic,revive // unnamed results; a type takes its angle brackets bare, a value does not
func (u *unitOf) segments(pos int, typed bool, within *scoped) ([]string, []*shape, int) {
	parts := []string{u.is(pos)}

	var args []*shape

	next := pos + 1

	for {
		open := next
		if u.is(open) == "::" && u.is(open+1) == "<" {
			open++
		} else if !typed {
			open = -1
		}

		if u.is(open) == "<" {
			args, next = u.typeList(open, within)
		}

		if u.is(next) != "::" || !u.isWord(next+1) {
			return parts, args, next
		}

		parts = append(parts, u.is(next+1))
		next += 2
	}
}

// typeList reads the types in the angle brackets at open, without the lifetimes.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (u *unitOf) typeList(open int, within *scoped) ([]*shape, int) {
	var args []*shape

	pos := open + 1

	for pos < len(u.all) && u.is(pos) != ">" {
		next := u.findTyped(pos, len(u.all), ",", ">")

		if !u.literal(pos) || !strings.HasPrefix(u.raw(pos), "'") {
			part, end := u.typeAt(pos, within)
			if end != next {
				part = nil
			}

			args = append(args, part)
		}

		if u.is(next) != "," {
			return args, next + 1
		}

		pos = next + 1
	}

	return args, pos + 1
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (u *unitOf) typePath(pos int, within *scoped) (*shape, int) {
	if !u.isWord(pos) ||
		slices.Contains([]string{kwDyn, kwImpl, "fn", kwUnsafe, kwExtern, kwFor}, u.is(pos)) {
		return nil, pos
	}

	parts, args, end := u.segments(pos, true, within)
	if u.is(end) == "(" || u.is(end) == "!" {
		return nil, end
	}

	return u.typeNamed(parts, args, u.start(pos), within), end
}

// typeNamed is the type that a path names at the offset.
func (u *unitOf) typeNamed(parts []string, args []*shape, offset int, within *scoped) *shape {
	first := parts[0]
	if first == selfType || within.params[first] {
		return parameter(parts, within)
	}

	found := u.typing.of.resolveIn(u.in.from, u.in.module(offset), parts, 0)

	switch {
	case len(found) == 0:
		return nominal(strings.Join(parts, "::"), args...)
	case len(found) > 1:
		return nil
	case found[0].Item.Kind == Struct || found[0].Item.Kind == Enum:
		return &shape{
			item: &found[0],
			name: found[0].Item.Name,
			args: args,
			form: formNamed,
			mut:  false,
		}
	case found[0].Item.Kind == Alias:
		return u.aliased(&found[0], args)
	default:
		return nil
	}
}

// parameter is what Self or a type parameter stands for.
func parameter(parts []string, within *scoped) *shape {
	switch {
	case len(parts) > 1 || within.consts[parts[0]]:
		return nil
	case parts[0] == selfType:
		return within.self
	default:
		return &shape{item: nil, name: parts[0], args: nil, form: formParam, mut: false}
	}
}

// at opens the file of a declaration at the place behind its name.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (t *typer) at(found *Target) (*unitOf, int) {
	from := t.of.files[found.File]
	if from == nil {
		return nil, 0
	}

	there := t.unit(from)

	return there, there.at(found.Item.At.End)
}

func (u *unitOf) aliased(found *Target, args []*shape) *shape {
	there, pos := u.typing.at(found)
	if there == nil {
		return nil
	}

	names, _, end := there.parameters(pos)
	if there.is(end) != "=" || len(names) != len(args) {
		return nil
	}

	held, _ := there.typeAt(end+1, there.around(found.Item.At.Start))

	return replaced(held, given(names, args), set(names))
}

func given(names []string, args []*shape) map[string]*shape {
	out := map[string]*shape{}

	for index, name := range names {
		if index < len(args) {
			out[name] = args[index]
		}
	}

	return out
}

func set(names []string) map[string]bool {
	out := map[string]bool{}
	for _, name := range names {
		out[name] = true
	}

	return out
}

// replaced puts what is bound where a declared parameter stood. One that is not bound is not known.
func replaced(held *shape, bound map[string]*shape, declared map[string]bool) *shape {
	if held == nil {
		return nil
	}

	if held.form == formParam && declared[held.name] {
		return bound[held.name]
	}

	out := *held
	out.args = make([]*shape, len(held.args))

	for index, arg := range held.args {
		out.args[index] = replaced(arg, bound, declared)
	}

	return &out
}

// matching binds the declared parameters of a wanted type by the type that was given.
type matching struct {
	declared, clashed map[string]bool
	bound             map[string]*shape
}

func newMatching(declared map[string]bool) *matching {
	return &matching{declared: declared, clashed: map[string]bool{}, bound: map[string]*shape{}}
}

// spoil gives up on every parameter that the wanted type names.
func (m *matching) spoil(want *shape) {
	if want == nil {
		return
	}

	if want.form == formParam && m.declared[want.name] {
		m.clashed[want.name] = true
	}

	for _, arg := range want.args {
		m.spoil(arg)
	}
}

func (m *matching) match(want, got *shape) {
	switch {
	case want == nil:
	case got == nil:
		m.spoil(want)
	case want.form == formParam && m.declared[want.name]:
		m.bind(want.name, got)
	case want.form == formRef && got.form == formRef, want.coerces(got):
		m.match(want.elem(), got.elem())
	case !want.likes(got):
		m.spoil(want)
	default:
		for index := range want.args {
			m.match(want.args[index], got.args[index])
		}
	}
}

// coerces says that a slice is wanted where an array or a vector was given.
func (t *shape) coerces(given *shape) bool {
	return t.form == formSlice && (given.form == formArray || given.foreign(typeVec))
}

// likes says that two types have the same outside. The length of an array is not compared.
func (t *shape) likes(other *shape) bool {
	return t.form == other.form && len(t.args) == len(other.args) &&
		(t.name == other.name || t.form == formArray)
}

func (m *matching) bind(name string, got *shape) {
	text, ok := got.text()
	if !ok {
		m.clashed[name] = true

		return
	}

	if held, bound := m.bound[name]; bound {
		if before, _ := held.text(); before != text {
			m.clashed[name] = true
		}

		return
	}

	m.bound[name] = got
}

func (m *matching) apply(held *shape) *shape {
	for name := range m.clashed {
		delete(m.bound, name)
	}

	return replaced(held, m.bound, m.declared)
}

// expression reads the value at pos and gives the place behind what it read. A struct literal
// cannot stand in the head of an if, a match or a loop.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (u *unitOf) expression(pos int, headed bool) (*shape, int) {
	if u.typing.depth > maxTypes || pos >= len(u.all) {
		return nil, pos
	}

	u.typing.depth++
	defer func() { u.typing.depth-- }()

	switch u.is(pos) {
	case "&":
		next := pos + 1

		mut := u.is(next) == kwMut
		if mut {
			next++
		}

		elem, end := u.expression(next, headed)

		return wrapped(mut, elem), end
	case "*", "-", "!":
		held, end := u.expression(pos+1, headed)

		return unary(u.is(pos), held), end
	default:
		return u.postfixed(pos, len(u.all), headed)
	}
}

func unary(sign string, held *shape) *shape {
	switch {
	case held == nil:
		return nil
	case sign == "*" && held.form == formRef:
		return held.elem()
	case sign != "*" && held.form == formNamed && (isInteger(held) || held.name == typeBool):
		return held
	default:
		return nil
	}
}

// postfixed reads a value with the fields and the method calls behind it, up to limit.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (u *unitOf) postfixed(pos, limit int, headed bool) (*shape, int) {
	held, end := u.primary(pos, headed)

	for end < limit && u.is(end) == "." && u.is(end+1) != "." {
		name := u.raw(end + 1)
		next := end + 2 //nolint:mnd // the dot and the name

		var turbo []*shape

		if u.is(next) == "::" && u.is(next+1) == "<" {
			turbo, next = u.typeList(next+1, u.around(u.start(next)))
		}

		switch {
		case name == "await":
			return nil, end
		case u.is(next) == "(":
			held, end = u.method(held, name, turbo, next), u.after(next)
		default:
			held, end = u.field(held, name), next
		}
	}

	return held, end
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (u *unitOf) primary(pos int, headed bool) (*shape, int) {
	word := u.is(pos)

	switch {
	case u.literal(pos):
		return literalShape(u.raw(pos)), pos + 1
	case word == "(":
		return u.tupleValue(pos)
	case word == "[":
		return u.arrayValue(pos)
	case word == kwTrue || word == kwFalse:
		return nominal(typeBool), pos + 1
	case !u.isWord(pos) || !starts(word):
		return nil, pos
	default:
		return u.pathValue(pos, headed)
	}
}

// starts says that a path can begin with the word.
func starts(word string) bool {
	return !keyword(word) || slices.Contains([]string{kwSelf, selfType, kwCrate, kwSuper}, word)
}

// values reads the parts of the bracket group at open. A part that is not read whole is not known.
func (u *unitOf) values(open int) []*shape {
	closed := min(u.pair[open], len(u.all))

	var out []*shape

	for pos := open + 1; pos < closed; {
		next := u.find(pos, closed, ",")

		// A comma in the angle brackets or the closure of a part does not end it.
		part, end := u.expression(pos, false)
		if end != next {
			part = nil
		}

		out = append(out, part)
		pos = next + 1
	}

	return out
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (u *unitOf) tupleValue(open int) (*shape, int) {
	end := u.after(open)
	parts := u.values(open)

	if len(parts) == 1 && u.is(u.pair[open]-1) != "," {
		return parts[0], end
	}

	return wrap(formTuple, false, parts...), end
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (u *unitOf) arrayValue(open int) (*shape, int) {
	end := u.after(open)
	closed := min(u.pair[open], len(u.all))

	if semi := u.find(open+1, closed, ";"); semi < closed {
		elem, stop := u.expression(open+1, false)
		if stop != semi || semi+2 != closed {
			return nil, end
		}

		return &shape{
			item: nil,
			name: u.raw(semi + 1),
			args: []*shape{elem},
			form: formArray,
			mut:  false,
		}, end
	}

	parts := u.values(open)
	if len(parts) == 0 {
		return nil, end
	}

	first, alike := parts[0].text()
	for _, part := range parts[1:] {
		if text, known := part.text(); !known || text != first {
			alike = false
		}
	}

	if !alike {
		return nil, end
	}

	length := strconv.Itoa(len(parts))

	return &shape{item: nil, name: length, args: parts[:1], form: formArray, mut: false}, end
}

// written is a path of a value with what stands around it.
type written struct {
	within *scoped
	parts  []string
	args   []*shape
	offset int
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (u *unitOf) pathValue(pos int, headed bool) (*shape, int) {
	within := u.around(u.start(pos))
	parts, args, end := u.segments(pos, false, within)
	path := &written{within: within, parts: parts, args: args, offset: u.start(pos)}

	switch {
	case u.is(end) == "!":
		return nil, end
	case u.is(end) == "(":
		return u.call(path, end), u.after(end)
	case u.is(end) == "{" && !headed:
		return u.literalOf(path, end), u.after(end)
	default:
		return u.namedValue(path), end
	}
}

// declared is the declaration that Self stands for.
func (s *scoped) declared() *Target {
	if s.self == nil {
		return nil
	}

	return s.self.item
}

// declaration is what a path of a value names, where it names one thing. The owner is the type
// that stands before the last name.
func (u *unitOf) declaration(path *written) (*Target, *shape) {
	var owner *shape

	var found []Target

	last := len(path.parts) - 1
	if last == 0 && path.parts[0] == selfType {
		return path.within.declared(), path.within.self
	}

	if last > 0 {
		owner = u.typeNamed(path.parts[:last], path.args, path.offset, path.within)
		if owner != nil && owner.item != nil {
			found = u.typing.of.membersNamed(owner.item, path.parts[last])
		}
	}

	if len(found) == 0 {
		found = u.typing.of.resolveIn(u.in.from, u.in.module(path.offset), path.parts, 0)
	}

	if len(found) != 1 {
		return nil, owner
	}

	return &found[0], owner
}

// shadowed says that the project declares the name, so it is not the one of the standard library.
func (u *unitOf) shadowed(name string, offset int) bool {
	found := u.typing.of.resolveIn(u.in.from, u.in.module(offset), []string{name}, 0)

	return slices.ContainsFunc(found, func(one Target) bool { return one.Local })
}

func (u *unitOf) call(path *written, open int) *shape {
	name := path.parts[len(path.parts)-1]
	if len(path.parts) == 1 {
		if u.local(name, path.offset) >= 0 {
			return nil
		}

		if slices.Contains([]string{kwSome, nameOk, nameErr}, name) &&
			!u.shadowed(name, path.offset) {
			return wrappedValue(name, u.values(open))
		}
	}

	found, owner := u.declaration(path)

	switch {
	case found == nil:
		return outsideCall(path, owner)
	case found.Item.Kind == Func:
		return u.returned(
			found,
			&calling{receiver: nil, owner: owner, turbo: path.args, args: u.values(open)},
		)
	case found.Item.Kind == Struct || found.Item.Kind == Variant:
		return u.constructed(found, path, owner, u.values(open))
	default:
		return nil
	}
}

func wrappedValue(name string, parts []*shape) *shape {
	if len(parts) != 1 {
		return nil
	}

	switch name {
	case kwSome:
		return nominal(typeOption, parts[0])
	case nameOk:
		return nominal(typeResult, parts[0], nil)
	default:
		return nominal(typeResult, nil, parts[0])
	}
}

// outsideCall knows the few calls on the standard library that give one type.
func outsideCall(path *written, owner *shape) *shape {
	name := path.parts[len(path.parts)-1]

	if owner == nil {
		return nil
	}

	if owner.foreign(typeString) && (name == methodNew || name == kwFrom) {
		return nominal(typeString)
	}

	// With the element written in the path, the vector is known.
	builds := name == methodNew || name == "with_capacity"
	if builds && owner.foreign(typeVec) && len(owner.args) == 1 {
		return owner
	}

	return nil
}

// fields is what a struct or a variant holds.
type fields struct {
	there    *unitOf
	named    map[string]*shape
	holder   *Target
	generics []string
	listed   []*shape
}

func (t *typer) fieldsOf(found *Target) *fields {
	there, pos := t.at(found)
	if there == nil {
		return nil
	}

	out := &fields{
		there:    there,
		named:    map[string]*shape{},
		holder:   found,
		generics: nil,
		listed:   nil,
	}
	within := there.around(found.Item.At.Start)

	if found.Item.Kind == Variant {
		holder := there.holderOf(found.Item.At.Start, Enum)
		if holder == nil {
			return nil
		}

		whole := target(t.of.files[found.File], holder)
		out.holder = &whole
		out.generics, _, _ = there.parameters(there.at(holder.At.End))
	} else {
		out.generics, _, pos = there.parameters(pos)
		if there.is(pos) == kwWhere {
			pos = there.findTyped(pos, len(there.all), "{", ";")
		}
	}

	switch there.is(pos) {
	case "(":
		there.listFields(pos, within, out)
	case "{":
		there.namedFields(pos, within, out)
	default:
	}

	return out
}

func (u *unitOf) holderOf(offset int, kind Kind) *Item {
	for index := range u.file.Items {
		item := &u.file.Items[index]
		if item.Kind == kind && item.Whole.Start <= offset && offset < item.Whole.End {
			return item
		}
	}

	return nil
}

// modifiers is the place behind the attributes and the visibility at pos.
func (u *unitOf) modifiers(pos int) int {
	for {
		switch {
		case u.is(pos) == "#":
			pos = u.after(pos + 1)
		case u.is(pos) == kwPub && u.is(pos+1) == "(":
			pos = u.after(pos + 1)
		case u.is(pos) == kwPub || u.is(pos) == kwGhost:
			pos++
		default:
			return pos
		}
	}
}

func (u *unitOf) listFields(open int, within *scoped, out *fields) {
	closed := min(u.pair[open], len(u.all))

	for pos := open + 1; pos < closed; {
		next := u.findTyped(pos, closed, ",")

		held, end := u.typeAt(u.modifiers(pos), within)
		if end != next {
			held = nil
		}

		out.listed = append(out.listed, held)
		pos = next + 1
	}
}

func (u *unitOf) namedFields(open int, within *scoped, out *fields) {
	closed := min(u.pair[open], len(u.all))

	for pos := open + 1; pos < closed; {
		next := u.findTyped(pos, closed, ",")
		name := u.modifiers(pos)

		if u.is(name+1) == ":" {
			held, end := u.typeAt(name+2, within) //nolint:mnd // behind the name and the colon
			if end != next {
				held = nil
			}

			out.named[u.is(name)] = held
		}

		pos = next + 1
	}
}

// field is the type of a field of the value.
func (u *unitOf) field(held *shape, name string) *shape {
	held = held.bare()
	if held == nil {
		return nil
	}

	index, err := strconv.Atoi(name)
	numbered := err == nil && index >= 0

	if held.form == formTuple {
		if !numbered || index >= len(held.args) {
			return nil
		}

		return held.args[index]
	}

	return u.structField(held, name)
}

// structField is a field by its name, or by its number in a tuple struct.
func (u *unitOf) structField(held *shape, name string) *shape {
	if held.item == nil || held.item.Item.Kind != Struct {
		return nil
	}

	holds := u.typing.fieldsOf(held.item)
	if holds == nil {
		return nil
	}

	declared := holds.named[name]

	index, err := strconv.Atoi(name)
	if err == nil && index >= 0 && index < len(holds.listed) {
		declared = holds.listed[index]
	}

	return replaced(declared, given(holds.generics, held.args), set(holds.generics))
}

// built is the struct or the enum that holds the fields, with its parameters as bound.
func (f *fields) built(owner *shape, pairs *matching) *shape {
	args := make([]*shape, len(f.generics))

	for index, name := range f.generics {
		if owner != nil && len(owner.args) == len(f.generics) && owner.args[index] != nil {
			args[index] = owner.args[index]

			continue
		}

		args[index] = pairs.apply(
			&shape{item: nil, name: name, args: nil, form: formParam, mut: false},
		)
	}

	return &shape{item: f.holder, name: f.holder.Item.Name, args: args, form: formNamed, mut: false}
}

// constructed is what a tuple struct or a tuple variant gives when it is called.
func (u *unitOf) constructed(found *Target, path *written, owner *shape, args []*shape) *shape {
	holds := u.typing.fieldsOf(found)
	if holds == nil || len(holds.listed) != len(args) {
		return nil
	}

	pairs := newMatching(set(holds.generics))
	for index, want := range holds.listed {
		pairs.match(want, args[index])
	}

	return holds.built(turbofished(path, owner), pairs)
}

// turbofished is the holder of a constructor with the types that the path gives it.
func turbofished(path *written, owner *shape) *shape {
	if len(path.args) == 0 {
		return owner
	}

	return nominal("", path.args...)
}

// literalOf is the type of a struct literal.
func (u *unitOf) literalOf(path *written, open int) *shape {
	found, owner := u.declaration(path)
	if found == nil || found.Item.Kind != Struct && found.Item.Kind != Variant {
		return nil
	}

	if path.parts[len(path.parts)-1] == selfType {
		return owner
	}

	holds := u.typing.fieldsOf(found)
	if holds == nil {
		return nil
	}

	pairs := newMatching(set(holds.generics))

	if len(holds.generics) > 0 {
		closed := min(u.pair[open], len(u.all))

		for pos := open + 1; pos < closed; {
			next := u.find(pos, closed, ",")
			u.given(pos, next, holds, pairs)
			pos = next + 1
		}
	}

	return holds.built(turbofished(path, owner), pairs)
}

// given matches one field of a struct literal against its declaration.
func (u *unitOf) given(pos, next int, holds *fields, pairs *matching) {
	name := u.is(pos)
	want := holds.named[name]

	switch {
	case u.is(pos+1) == ":":
		got, end := u.expression(pos+2, false) //nolint:mnd // behind the name and the colon
		if end != next {
			got = nil
		}

		pairs.match(want, got)
	case pos+1 == next:
		pairs.match(want, u.value(pos))
	default:
	}
}

// namedValue is the type of a path that is neither called nor built from.
func (u *unitOf) namedValue(path *written) *shape {
	last := len(path.parts) - 1
	if last == 0 {
		if index := u.local(path.parts[0], path.offset); index >= 0 {
			if u.binds[index].mode == generic {
				return nil
			}

			return u.binding(index)
		}
	}

	found, owner := u.declaration(path)
	if found == nil {
		return nil
	}

	//nolint:exhaustive // nothing else is a value
	switch found.Item.Kind {
	case Const:
		there, colon := u.typing.at(found)
		if there == nil || there.is(colon) != ":" {
			return nil
		}

		held, _ := there.typeAt(colon+1, there.around(found.Item.At.Start))

		return held
	case Struct, Variant:
		return u.unitValue(found, path, owner)
	default:
		return nil
	}
}

// unitValue is a struct or a variant without fields.
func (u *unitOf) unitValue(found *Target, path *written, owner *shape) *shape {
	there, pos := u.typing.at(found)
	if there == nil {
		return nil
	}

	_, _, pos = there.parameters(pos)
	if there.is(pos) == "(" || there.is(pos) == "{" {
		return nil
	}

	holds := u.typing.fieldsOf(found)
	if holds == nil {
		return nil
	}

	return holds.built(turbofished(path, owner), newMatching(set(holds.generics)))
}

// calling is one call of a function of the project.
type calling struct {
	// receiver is set for a method call, owner for a path through a type.
	receiver, owner *shape
	turbo, args     []*shape
}

// signature is what a function declares.
type signature struct {
	within   *scoped
	result   *shape
	self     *shape
	generics []string
	params   []*shape
}

// signatureOf reads the declaration of a function. An async one gives a future, which is not shown.
func (t *typer) signatureOf(found *Target) *signature {
	there, pos := t.at(found)
	if there == nil {
		return nil
	}

	for before := pos - 2; before >= 0 && there.isWord(before); before-- { //nolint:mnd // before fn
		if there.is(before) == kwAsync {
			return nil
		}
	}

	within := there.around(found.Item.At.Start)
	out := &signature{within: within, result: unit(), self: nil, generics: nil, params: nil}
	out.generics, _, pos = there.parameters(pos)

	if there.is(pos) != "(" {
		return nil
	}

	there.parametersOf(pos, out)

	if arrow := there.after(pos); there.is(arrow) == "->" {
		held, end := there.typeAt(arrow+1, within)
		if !slices.Contains([]string{"{", ";", kwWhere}, there.is(end)) {
			held = nil
		}

		out.result = held
	}

	return out
}

func (u *unitOf) parametersOf(open int, out *signature) {
	closed := min(u.pair[open], len(u.all))

	for pos, first := open+1, true; pos < closed; first = false {
		next := u.findTyped(pos, closed, ",")
		colon := u.findTyped(pos, next, ":")

		switch {
		case first && u.find(pos, colon, kwSelf) < colon:
			out.self = out.within.self
		default:
			held, end := u.typeAt(colon+1, out.within)
			if end != next {
				held = nil
			}

			out.params = append(out.params, held)
		}

		pos = next + 1
	}
}

// returned is what a call of the function gives.
func (u *unitOf) returned(found *Target, call *calling) *shape {
	declared := u.typing.signatureOf(found)
	if declared == nil || call.receiver != nil && declared.self == nil {
		return nil
	}

	pairs := newMatching(map[string]bool{})
	for name := range declared.within.params {
		pairs.declared[name] = true
	}

	args := pairs.receive(declared, call)
	if len(args) != len(declared.params) {
		return nil
	}

	named := pairs.turbofish(declared, call)

	for index, want := range declared.params {
		// A value that is not known says nothing about a parameter that a turbofish named.
		if args[index] != nil || !named {
			pairs.match(want, args[index])
		}
	}

	return pairs.apply(declared.result)
}

// receive matches what the function is called on, and gives the arguments that are left.
func (m *matching) receive(declared *signature, call *calling) []*shape {
	switch {
	case call.receiver != nil:
		m.match(declared.self, call.receiver.bare())
	case call.owner != nil && len(call.owner.args) > 0:
		m.match(declared.within.self, call.owner)
	case declared.self != nil && len(call.args) > 0:
		m.match(declared.self, call.args[0].bare())

		return call.args[1:]
	default:
	}

	return call.args
}

// turbofish binds the parameters of the function by the types that the path gives it.
func (m *matching) turbofish(declared *signature, call *calling) bool {
	onOwner := call.owner != nil && len(call.owner.args) > 0
	if onOwner || len(call.turbo) == 0 || len(call.turbo) != len(declared.generics) {
		return false
	}

	for index, name := range declared.generics {
		m.match(
			&shape{item: nil, name: name, args: nil, form: formParam, mut: false},
			call.turbo[index],
		)
	}

	return true
}

func (u *unitOf) method(held *shape, name string, turbo []*shape, open int) *shape {
	bare := held.bare()
	if bare == nil {
		return nil
	}

	if bare.item != nil {
		found := u.typing.of.membersNamed(bare.item, name)
		if len(found) != 1 || found[0].Item.Kind != Func {
			return nil
		}

		return u.returned(
			&found[0],
			&calling{receiver: held, owner: nil, turbo: turbo, args: u.values(open)},
		)
	}

	return standardMethod(bare, name)
}

// standardMethod is the methods of the standard library whose result the receiver alone decides.
func standardMethod(held *shape, name string) *shape {
	text := held.form == formNamed && (held.name == typeStr || held.foreign(typeString))

	switch {
	case text:
		return textMethod(name)
	case sequence(held):
		return sequenceMethod(held, name)
	case held.form == formNamed && held.item == nil && isInteger(held):
		return integerMethod(held, name)
	default:
		return nil
	}
}

func integerMethod(held *shape, name string) *shape {
	if name == methodText {
		return nominal(typeString)
	}

	return arithmetic(held, name)
}

func textMethod(name string) *shape {
	switch name {
	case methodLen:
		return nominal(typeUsize)
	case "is_empty":
		return nominal(typeBool)
	case "as_bytes":
		return wrap(formRef, false, wrap(formSlice, false, nominal(typeU8)))
	case methodText:
		return nominal(typeString)
	default:
		return nil
	}
}

func sequenceMethod(held *shape, name string) *shape {
	if name == "to_vec" {
		return nominal(typeVec, held.elem())
	}

	if name == methodLen || name == "is_empty" {
		return textMethod(name)
	}

	return nil
}

func arithmetic(held *shape, name string) *shape {
	kind, operation, _ := strings.Cut(name, "_")
	if !slices.Contains([]string{"add", "sub", "mul", "div", "rem"}, operation) {
		return nil
	}

	switch kind {
	case "checked":
		return nominal(typeOption, held)
	case "saturating", "wrapping":
		return held
	default:
		return nil
	}
}
