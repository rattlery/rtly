package ide

import (
	"slices"
	"strconv"
	"strings"
)

// typ is what a value is, as far as the text says: an item of the project, or the name of a
// type from outside.
type typ struct {
	item *Target
	name string
	args []*typ
}

const (
	tupleType = "()"
	sliceType = "[]"
	selfType  = "Self"
)

// maxTypes ends types that are read from each other.
const maxTypes = 16

// reader reads types in one file.
type reader struct {
	of    *Snapshot
	from  *source
	facts *facts
	depth int
}

func (s *Snapshot) reader(from *source) *reader {
	return &reader{of: s, from: from, facts: s.facts(from), depth: 0}
}

func outside(name string, args ...*typ) *typ { return &typ{item: nil, name: name, args: args} }

func (t *typ) arg(index int) *typ {
	if t == nil || index >= len(t.args) {
		return nil
	}

	return t.args[index]
}

// element is what a loop over the type gives.
func (t *typ) element() *typ {
	if t == nil || t.item != nil || t.name == "HashMap" || t.name == "BTreeMap" {
		return nil
	}

	return t.arg(0)
}

// written reads the type from pos up to end.
func (r *reader) written(pos, end int) *typ {
	pos = r.typeStart(pos, end)
	if pos >= end || r.depth > maxTypes {
		return nil
	}

	r.depth++
	defer func() { r.depth-- }()

	switch r.facts.is(pos) {
	case "[":
		closed := min(r.facts.pair[pos], end)

		return outside(sliceType, r.written(pos+1, r.facts.findTyped(pos+1, closed, ";")))
	case "(":
		parts := r.list(pos, r.written)
		if len(parts) == 1 {
			return parts[0]
		}

		return outside(tupleType, parts...)
	default:
		return r.writtenPath(pos, end)
	}
}

// typeStart is the place of the path or bracket a type begins with, behind what stands before it.
func (r *reader) typeStart(pos, end int) int {
	words := r.facts
	for pos < end && (!words.isWord(pos) && words.is(pos) != "(" && words.is(pos) != "[" ||
		slices.Contains([]string{kwMut, kwDyn, kwImpl}, words.is(pos))) {
		pos++
	}

	return pos
}

func (r *reader) writtenPath(pos, end int) *typ {
	words := r.facts
	parts := []string{words.is(pos)}

	for words.is(pos+1) == "::" && words.isWord(pos+len("::")) {
		pos += len("::")
		parts = append(parts, words.is(pos))
	}

	return r.named(parts, words.start(pos), r.typeArgs(pos+1, end))
}

// typeArgs reads the types in the angle brackets at open.
func (r *reader) typeArgs(open, end int) []*typ {
	words := r.facts
	if words.is(open) != "<" {
		return nil
	}

	var args []*typ

	for arg := open + 1; arg < end; {
		next := words.findTyped(arg, end, ",", ">")
		args = append(args, r.written(arg, next))

		if words.is(next) != "," {
			break
		}

		arg = next + 1
	}

	return args
}

// list reads each part of the bracket group at open.
func (r *reader) list(open int, read func(int, int) *typ) []*typ {
	var out []*typ

	closed := min(r.facts.pair[open], len(r.facts.all))
	for pos := open + 1; pos < closed; {
		next := r.facts.find(pos, closed, ",")
		out = append(out, read(pos, next))
		pos = max(next, pos) + 1
	}

	return out
}

// named is the type that a path names at the offset.
func (r *reader) named(parts []string, offset int, args []*typ) *typ {
	if len(parts) == 1 {
		if parts[0] == selfType {
			return r.self(offset)
		}

		index := r.facts.local(parts[0], offset)
		if index >= 0 && r.facts.binds[index].mode == generic {
			return r.binding(index)
		}
	}

	found := r.of.resolveIn(r.from, r.module(offset), parts, 0)
	for index := range found {
		if holdsMembers(found[index].Item.Kind) {
			return &typ{item: &found[index], name: found[index].Item.Name, args: args}
		}

		if found[index].Item.Kind == Alias {
			return r.aliased(&found[index])
		}
	}

	return outside(parts[len(parts)-1], args...)
}

func holdsMembers(kind Kind) bool { return kind == Struct || kind == Enum || kind == Trait }

// reading reads the file of a declaration, one type deeper, from behind its name.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (r *reader) reading(found *Target) (*reader, int) {
	there := r.of.reader(r.of.files[found.File])
	there.depth = r.depth + 1

	return there, there.facts.at(found.Item.At.End)
}

// declaredType is the type behind the colon of a field or a constant.
func (r *reader) declaredType(found *Target, ends ...string) *typ {
	there, colon := r.reading(found)

	return there.written(colon+1, there.facts.findTyped(colon+1, len(there.facts.all), ends...))
}

func (r *reader) aliased(found *Target) *typ {
	there, start := r.reading(found)
	equals := there.facts.findTyped(start, len(there.facts.all), "=", ";")

	return there.written(equals+1, there.facts.find(equals+1, len(there.facts.all), ";"))
}

// self is the type of the impl or trait around the offset.
func (r *reader) self(offset int) *typ {
	one := r.facts.file.Enclosing(offset)
	for one != nil && one.Kind != Impl && one.Kind != Trait {
		if one.Container == "" {
			return nil
		}

		one = r.holder(one)
	}

	if one == nil {
		return nil
	}

	found := r.of.resolveIn(r.from, r.module(one.Whole.Start), []string{one.Name}, 0)
	for index := range found {
		if holdsMembers(found[index].Item.Kind) {
			return &typ{item: &found[index], name: found[index].Item.Name, args: nil}
		}
	}

	return outside(one.Name)
}

// holder is the item that directly holds the item.
func (r *reader) holder(inner *Item) *Item {
	var found *Item

	for index := range r.facts.file.Items {
		item := &r.facts.file.Items[index]
		if item.Whole.Start < inner.Whole.Start && inner.Whole.End <= item.Whole.End &&
			(found == nil || item.Whole.Start > found.Whole.Start) {
			found = item
		}
	}

	return found
}

// module is the module at the offset: the file's and the inline ones around it.
func (r *reader) module(offset int) string {
	out := r.from.module

	for _, index := range r.facts.modules {
		item := &r.facts.file.Items[index]
		if item.Body.Start <= offset && offset < item.Body.End {
			out = join(out, item.Name)
		}
	}

	return out
}

// binding is the type of a local or a parameter.
func (r *reader) binding(index int) *typ {
	one := &r.facts.binds[index]
	if r.depth > maxTypes {
		return nil
	}

	r.depth++
	defer func() { r.depth-- }()

	out := r.origin(one)
	for _, next := range one.steps {
		out = r.apart(out, &next, one.at.Start)
	}

	return out
}

// origin is the type that a binding starts from, before its pattern takes it apart.
func (r *reader) origin(one *binding) *typ {
	//nolint:exhaustive // an untyped binding has no type
	switch one.mode {
	case annotated:
		return r.written(one.first, one.last)
	case assigned:
		return r.value(one.first, one.last)
	case iterated:
		return r.value(one.first, one.last).element()
	case generic:
		if one.first < one.last {
			return r.written(one.first, one.last)
		}
	case ownSelf:
		return r.self(one.at.Start)
	case ownState:
		return r.modelled(r.self(one.at.Start))
	default:
	}

	return nil
}

// apart is the type of one part of a pattern.
func (r *reader) apart(whole *typ, next *step, offset int) *typ {
	switch next.kind {
	case inTuple:
		if whole == nil || whole.name != tupleType {
			return nil
		}

		return whole.arg(next.index)
	case inSlice:
		return whole.arg(0)
	case inField:
		return r.structField(whole, next, offset)
	case inVariant:
		return r.payload(whole, next, offset)
	default:
		return nil
	}
}

// structField takes a struct apart, named by the pattern where the value does not tell.
func (r *reader) structField(whole *typ, next *step, offset int) *typ {
	if len(next.path) > 0 && (whole == nil || whole.item == nil) {
		whole = r.named(next.path, offset, nil)
	}

	return r.field(whole, next.name)
}

func (r *reader) payload(whole *typ, next *step, offset int) *typ {
	name := next.path[len(next.path)-1]

	switch name {
	case kwSome, "Ok":
		return whole.arg(0)
	case "Err":
		return whole.arg(1)
	default:
	}

	var found []Target

	if whole != nil && whole.item != nil {
		found = r.of.membersNamed(whole.item, name)
	}

	if len(found) == 0 {
		found = r.of.resolveIn(r.from, r.module(offset), next.path, 0)
	}

	if len(found) == 0 {
		return nil
	}

	there, open := r.reading(&found[0])
	if there.facts.is(open) != "(" {
		return nil
	}

	parts := there.list(open, there.written)
	if next.index >= len(parts) {
		return nil
	}

	return parts[next.index]
}

// field is the type of a field.
func (r *reader) field(owner *typ, name string) *typ {
	if owner == nil {
		return nil
	}

	index, err := strconv.Atoi(name)
	if err == nil {
		if owner.name == tupleType {
			return owner.arg(index)
		}

		return r.position(owner, index)
	}

	if owner.item == nil {
		return nil
	}

	found := r.of.membersNamed(owner.item, name)
	for index := range found {
		if found[index].Item.Kind == Field {
			return r.declaredType(&found[index], ",", "}")
		}
	}

	return nil
}

// position is the type of a field of a tuple struct.
func (r *reader) position(owner *typ, index int) *typ {
	if owner.item == nil {
		return nil
	}

	there, open := r.reading(owner.item)
	if there.facts.is(open) == "<" {
		open = there.facts.findTyped(open+1, len(there.facts.all), "(", "{", ";")
	}

	if there.facts.is(open) != "(" {
		return nil
	}

	parts := there.list(open, there.written)
	if index >= len(parts) {
		return nil
	}

	return parts[index]
}

// returned is what a function gives, with Self for the type it is called on.
func (r *reader) returned(function *Target, calledOn *typ) *typ {
	there, pos := r.reading(function)
	if there.facts.is(pos) == "<" {
		pos = there.facts.findTyped(pos+1, len(there.facts.all), "(")
	}

	arrow := there.facts.after(pos)
	if there.facts.is(arrow) != "->" {
		return outside(tupleType)
	}

	end := there.facts.findTyped(
		arrow+1,
		there.facts.at(function.Item.Whole.End),
		"{",
		";",
		kwWhere,
	)
	out := there.written(arrow+1, end)

	return selved(out, there.self(function.Item.At.Start), calledOn)
}

// result is what the function around a contract gives.
func (r *reader) result(offset int) *typ {
	item := r.facts.file.Enclosing(offset)
	if item == nil || item.Kind != Func || r.depth > maxTypes {
		return nil
	}

	function := target(r.from, item)

	return r.modelled(r.returned(&function, nil))
}

// stateWord is true of the words that pick the state of a value in a contract.
func stateWord(name string) bool { return name == anttNow || name == anttOld || name == anttNew }

// modelled is the type as a contract sees it: with a Model of its own, its fields are not the
// struct's.
func (r *reader) modelled(held *typ) *typ {
	if held == nil || held.item == nil {
		return held
	}

	for _, one := range r.of.found.files[r.of.scope(held.item.File)] {
		items := one.parsed().Items
		for index := range items {
			item := &items[index]
			if item.Kind == Impl && item.Name == held.item.Item.Name &&
				strings.Contains(one.text[item.Whole.Start:item.Body.Start], "Model for") {
				return outside("Model")
			}
		}
	}

	return held
}

// selved puts what the type was called on where Self stood, to keep its arguments.
func selved(out, self, calledOn *typ) *typ {
	if out == nil || calledOn == nil || self == nil || self.item == nil {
		return out
	}

	if out.item != nil && out.item.File == self.item.File &&
		out.item.Item.At == self.item.Item.At &&
		len(calledOn.args) > 0 {
		return calledOn
	}

	for index := range out.args {
		out.args[index] = selved(out.args[index], self, calledOn)
	}

	return out
}

// value is the type of the expression from pos up to end.
func (r *reader) value(pos, end int) *typ {
	words := r.facts
	for pos < end && slices.Contains([]string{"&", "*", kwMut, "-", "!", kwMove, kwUnsafe, kwMatch}, words.is(pos)) {
		pos++
	}

	if pos >= end || r.depth > maxTypes {
		return nil
	}

	r.depth++
	defer func() { r.depth-- }()

	out, pos := r.primary(pos, end)
	for pos < end {
		var next int

		out, next = r.postfix(out, pos, end)
		if next <= pos {
			break
		}

		pos = next
	}

	return out
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (r *reader) primary(pos, end int) (*typ, int) {
	words := r.facts

	if words.all[pos].class == literal {
		return literalType(words.text[words.all[pos].start:words.all[pos].end]), pos + 1
	}

	switch words.is(pos) {
	case "(":
		parts := r.list(pos, r.value)
		if len(parts) == 1 {
			return parts[0], words.after(pos)
		}

		return outside(tupleType, parts...), words.after(pos)
	case "[":
		closed := words.pair[pos]

		return outside(sliceType, r.value(pos+1, words.find(pos+1, min(closed, end), ",", ";"))),
			words.after(pos)
	case kwTrue, kwFalse:
		return outside("bool"), pos + 1
	default:
	}

	if !words.isWord(pos) {
		return nil, end
	}

	return r.path(pos, end)
}

func literalType(text string) *typ {
	switch {
	case strings.HasSuffix(text, "\""):
		return outside("str")
	case strings.HasSuffix(text, "'"):
		return outside("char")
	default:
	}

	for _, suffix := range []string{"u8", "u16", "u32", "u64", "usize", "i8", "i16", "i32", "i64", "isize"} {
		if strings.HasSuffix(text, suffix) {
			return outside(suffix)
		}
	}

	return outside("integer")
}

// path reads a name or a path, with the call or the literal behind it.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (r *reader) path(pos, end int) (*typ, int) {
	words := r.facts
	offset := words.start(pos)
	parts, last := r.segments(pos, end)
	name, next := parts[len(parts)-1], last+1

	if out, ok := r.bare(parts, offset); ok && words.is(next) != "!" {
		return out, next
	}

	switch {
	case words.is(next) == "!":
		return r.expanded(name, next, end)
	case words.is(next) == "(":
		return r.call(parts, offset, next), words.after(next)
	case words.is(next) == "{" && r.isType(parts, offset):
		return r.named(parts, offset, nil), words.after(next)
	default:
		return r.item(parts, offset), next
	}
}

// bare is the type of a name alone that the code around it gives.
func (r *reader) bare(parts []string, offset int) (*typ, bool) {
	if len(parts) != 1 {
		return nil, false
	}

	if local := r.facts.local(parts[0], offset); local >= 0 {
		return r.binding(local), true
	}

	if parts[0] == anttResult && r.facts.inContract(offset) {
		return r.result(offset), true
	}

	return nil, false
}

// segments reads the path at pos and gives the place of its last name.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (r *reader) segments(pos, end int) ([]string, int) {
	words := r.facts
	parts := []string{words.is(pos)}

	for words.is(pos+1) == "::" {
		next := pos + len("::")
		if words.is(next) == "<" {
			pos = words.findTyped(next+1, end, ">")

			continue
		}

		if !words.isWord(next) {
			break
		}

		pos = next
		parts = append(parts, words.is(pos))
	}

	return parts, pos
}

// expanded is what a macro call gives. Only vec is known.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (r *reader) expanded(name string, bang, end int) (*typ, int) {
	words := r.facts

	var out *typ

	if name == "vec" {
		first := bang + len("![")
		out = outside("Vec", r.value(first, words.find(first, end, ",", ";", "]")))
	}

	return out, words.after(bang + 1)
}

// item is the type of a constant or a variant that a path names.
func (r *reader) item(parts []string, offset int) *typ {
	if parts[len(parts)-1] == "None" {
		return outside("Option")
	}

	found := r.of.path(r, parts, offset)
	if len(found) == 0 {
		return nil
	}

	if found[0].Item.Kind == Variant {
		return r.named(parts[:len(parts)-1], offset, nil)
	}

	if found[0].Item.Kind == Const {
		return r.declaredType(&found[0], "=", ";")
	}

	return nil
}

func (r *reader) call(parts []string, offset, open int) *typ {
	name := parts[len(parts)-1]
	if name == kwSome || name == "Ok" {
		return r.wrapped(name, open)
	}

	var calledOn *typ

	if len(parts) > 1 {
		calledOn = r.named(parts[:len(parts)-1], offset, nil)
	}

	if found := r.of.path(r, parts, offset); len(found) > 0 {
		return r.made(&found[0], calledOn)
	}

	if calledOn != nil && calledOn.item == nil &&
		slices.Contains([]string{"new", "with_capacity", kwFrom, kwDefault}, name) {
		return calledOn
	}

	return nil
}

// wrapped is what Some(x) or Ok(x) gives.
func (r *reader) wrapped(name string, open int) *typ {
	parts := r.list(open, r.value)

	switch {
	case len(parts) == 0:
		return nil
	case name == kwSome:
		return outside("Option", parts[0])
	default:
		return outside("Result", parts[0], nil)
	}
}

// made is what a call of the declaration gives.
func (r *reader) made(found *Target, calledOn *typ) *typ {
	if found.Item.Kind == Func {
		return r.returned(found, calledOn)
	}

	if found.Item.Kind == Struct {
		return &typ{item: found, name: found.Item.Name, args: nil}
	}

	if found.Item.Kind == Variant {
		return calledOn
	}

	return nil
}

// postfix reads what follows a value: a field, a method, an index, a question mark or a cast.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (r *reader) postfix(value *typ, pos, end int) (*typ, int) {
	words := r.facts

	switch words.is(pos) {
	case "?":
		return value.arg(0), pos + 1
	case "[":
		if words.find(pos+1, words.pair[pos], ".") < words.pair[pos] {
			return value, words.after(pos)
		}

		return value.element(), words.after(pos)
	case "as":
		next := words.find(pos+1, end, ".", ")", "as", "+", "-", "*", "/", "=", "<", ">")

		return r.written(pos+1, next), next
	case ".":
		return r.dotted(value, pos, end)
	case "==", "&&", "||", "!=", "<", ">":
		return outside("bool"), end
	default:
		return value, end
	}
}

// dotted reads the field or the method behind the dot at pos.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (r *reader) dotted(value *typ, pos, end int) (*typ, int) {
	words := r.facts
	if words.is(pos+1) == "." {
		return outside("Range", value), end
	}

	name := words.is(pos + 1)
	if pos+1 < len(words.all) && words.all[pos+1].class == literal {
		name = words.text[words.all[pos+1].start:words.all[pos+1].end]
	}

	next := pos + len(".x")
	if words.is(next) == "::" {
		next = words.findTyped(next+len("::"), end, ">") + 1
	}

	if words.is(next) != "(" {
		out := r.field(value, name)
		if out == nil && stateWord(name) {
			out = r.modelled(value)
		}

		return out, next
	}

	return r.method(value, name), words.after(next)
}

func (r *reader) method(owner *typ, name string) *typ {
	if owner == nil {
		return nil
	}

	if owner.item != nil {
		found := r.of.membersNamed(owner.item, name)
		for index := range found {
			if found[index].Item.Kind == Func {
				return r.returned(&found[index], owner)
			}
		}
	}

	return standard(owner, name)
}

// standard is what the best known methods of the standard library give.
func standard(owner *typ, name string) *typ {
	if out := fixed(name); out != nil {
		return out
	}

	if out := iterating(owner, name); out != nil {
		return out
	}

	return unwrapping(owner, name)
}

// fixed is a method that gives the same type whatever it is called on.
func fixed(name string) *typ {
	switch name {
	case "bytes":
		return outside("Iter", outside("u8"))
	case "chars":
		return outside("Iter", outside("char"))
	case "as_bytes", "into_bytes":
		return outside("Vec", outside("u8"))
	case "len", "capacity", "count":
		return outside("usize")
	case "to_string", "into_string":
		return outside("String")
	case "as_str":
		return outside("str")
	default:
		return nil
	}
}

func iterating(owner *typ, name string) *typ {
	switch name {
	case "clone",
		"rev",
		"skip",
		"take",
		"filter",
		"step_by",
		"peekable",
		"copied",
		"cloned",
		"as_slice",
		"to_vec",
		"as_ref",
		"as_mut",
		"to_owned",
		"trim":
		return owner
	case "iter", "iter_mut", "into_iter", "drain":
		return outside("Iter", owner.element())
	case "enumerate":
		return outside("Iter", outside(tupleType, outside("usize"), owner.element()))
	case "windows", "chunks", "split":
		return outside("Iter", owner)
	default:
		return nil
	}
}

func unwrapping(owner *typ, name string) *typ {
	switch name {
	case "unwrap", "expect", "unwrap_or", "unwrap_or_default", "unwrap_or_else":
		return owner.arg(0)
	case "get", "get_mut", "first", "last", "pop", "next", "peek", "nth", "max", "min":
		if owner.name == "Option" {
			return nil
		}

		return outside("Option", owner.element())
	case "ok_or", "ok_or_else":
		return outside("Result", owner.arg(0), nil)
	default:
		return nil
	}
}

// receiver is the type of what stands before the dot.
func (r *reader) receiver(dot int) *typ {
	start := dot

	for more := true; more && start > 0; {
		start, more = r.back(start)
	}

	return r.value(start, dot)
}

// back walks one piece of the receiver to the left, and says whether more of it can follow.
func (r *reader) back(start int) (int, bool) {
	words := r.facts
	before := start - 1

	switch words.is(before) {
	case ")", "]", "}":
		return r.backOverGroup(before)
	case "?":
		return before, true
	}

	if before >= len(words.all) || words.all[before].class == sign {
		return start, false
	}

	next := words.is(before - 1)
	if next == "." && words.is(before-len("..")) != "." || next == "::" {
		return before - 1, true
	}

	return before, false
}

// backOverGroup steps over the bracket group that ends at closed.
func (r *reader) backOverGroup(closed int) (int, bool) {
	words := r.facts
	start := min(words.pair[closed], closed)
	next := words.is(start - 1)

	if next == "!" {
		return start - len("x!"), true
	}

	return start, slices.Contains([]string{")", "]", "?"}, next) ||
		words.isWord(start-1) && !keyword(next)
}
