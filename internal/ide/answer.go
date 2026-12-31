package ide

import (
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The reasons why a word names nothing in the project or its packages.
const (
	whyBuiltin  = "builtin"
	whyOutside  = "outside"
	whyStandard = "std"
	whyMacro    = "macro"
	whyCrate    = "crate"
	whyUnknown  = "unexplained"
)

const specsModule = "specs"

// At is what the word at the offset names.
func (s *Snapshot) At(name string, offset int) []Target {
	from := s.files[key(name)]
	if from == nil {
		return nil
	}

	one := s.facts(from).site(offset)
	if one == nil {
		return nil
	}

	found, _ := s.answer(from, one)

	return found
}

// answer is what a word names, or why it names nothing.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (s *Snapshot) answer(from *source, one *site) ([]Target, string) {
	s.index()

	facts := s.facts(from)

	switch {
	case one.role == declares:
		return declared(from, one.at.Start), ""
	case one.bind >= 0:
		return []Target{bound(from, facts, one.bind)}, ""
	case facts.inMacro(one.at.Start):
		return unsure(s.inMacro(from, one), Unknown), whyMacro
	default:
		return s.byRole(from, one)
	}
}

// byRole answers for a word outside macros that no binding of the file gives.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (s *Snapshot) byRole(from *source, one *site) ([]Target, string) {
	//nolint:exhaustive // plain and declared names go on below
	switch one.role {
	case member:
		return s.memberOf(from, one)
	case label:
		return s.fieldLabel(from, one)
	case recordLabel:
		return s.recordField(from, one)
	case specName:
		return s.spec(from, one.name()), whyOutside
	case ofFunction:
		return s.ofProof(from, one)
	default:
	}

	if field := s.recordedLabel(from, one); field != nil {
		return field, ""
	}

	if found := s.path(s.reader(from), one.parts, one.at.Start); len(found) > 0 {
		return found, ""
	}

	if from.parsed().Lang == AnTT {
		return s.proofName(from, one.name())
	}

	return nil, s.why(from, one.parts, one.at)
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (s *Snapshot) fieldLabel(from *source, one *site) ([]Target, string) {
	if found := s.labelled(from, one); len(found) > 0 {
		return found, ""
	}

	return nil, s.why(from, one.owner, one.at)
}

// recordField is the field of a record that a contract compares with a value.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (s *Snapshot) recordField(from *source, one *site) ([]Target, string) {
	reader := s.reader(from)

	open := reader.facts.openOf(one.tok)

	equals := open - len([]string{"≡", recordWord})
	if reader.facts.is(equals) != "≡" {
		return nil, whyUnknown
	}

	owner := reader.receiver(equals)
	if owner == nil || owner.item == nil {
		return nil, whyUnknown
	}

	if found := ofKind(s.membersNamed(owner.item, one.name()), Field); len(found) > 0 {
		return found, ""
	}

	return nil, whyUnknown
}

// recordedLabel is the field that a label of a record in a proof names, where only one struct has
// it.
func (s *Snapshot) recordedLabel(from *source, one *site) []Target {
	facts := s.facts(from)
	if from.parsed().Lang != AnTT || !facts.labelled(one.tok) || !facts.recorded(one.tok) {
		return nil
	}

	if s.proofRecordHas(s.scope(from.path), one.name()) {
		return nil
	}

	if found := s.anyNamed(from, one.name(), Field); len(found) == 1 {
		return found
	}

	return nil
}

func declared(from *source, offset int) []Target {
	file := from.parsed()
	for index := range file.Items {
		if item := &file.Items[index]; item.Kind != Impl && item.At.Start == offset {
			return []Target{target(from, item)}
		}
	}

	return nil
}

func (f *facts) inMacro(offset int) bool {
	return slices.ContainsFunc(f.macros, func(index int) bool {
		whole := f.file.Items[index].Whole

		return whole.Start <= offset && offset < whole.End
	})
}

// inMacro is what a word of a macro body can turn into.
func (s *Snapshot) inMacro(from *source, one *site) []Target {
	if found := s.path(s.reader(from), one.parts, one.at.Start); len(found) > 0 {
		return found
	}

	return s.anyNamed(from, one.name(), one.kind())
}

// path finds what a path names, members of types included.
func (s *Snapshot) path(reader *reader, parts []string, offset int) []Target {
	if len(parts) > 1 {
		head := parts[:len(parts)-1]
		if of := reader.named(head, offset, nil); of != nil && of.item != nil {
			if found := s.membersNamed(of.item, parts[len(parts)-1]); len(found) > 0 {
				return found
			}
		}
	}

	return several(s.resolveIn(reader.from, reader.module(offset), parts, 0))
}

func several(found []Target) []Target {
	if len(found) < 2 || found[0].Sure != Exact {
		return found
	}

	return unsure(found, Likely)
}

func (r *reader) isType(parts []string, offset int) bool {
	of := r.named(parts, offset, nil)

	return of != nil && of.item != nil
}

// memberOf is the field or method behind a dot.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (s *Snapshot) memberOf(from *source, one *site) ([]Target, string) {
	reader := s.reader(from)
	if reader.builtinMember(one) {
		return nil, whyBuiltin
	}

	owner := reader.receiver(one.tok - 1)
	if owner == nil {
		if found := unsure(s.anyNamed(from, one.name(), one.kind()), Likely); found != nil {
			return found, ""
		}
	} else if owner.item != nil {
		if found := s.declaredMember(owner.item, one); len(found) > 0 {
			return several(found), ""
		}
	}

	// A derived or outside trait, or an outside type, gives this name.
	return nil, whyStandard
}

func (r *reader) builtinMember(one *site) bool {
	return r.facts.file.Lang == AnTT ||
		stateWord(one.name()) && !one.called && r.facts.inContract(one.at.Start)
}

// declaredMember prefers a method for a call and a field otherwise.
func (s *Snapshot) declaredMember(of *Target, one *site) []Target {
	found := s.membersNamed(of, one.name())
	if fitting := ofKind(found, one.kind()); len(fitting) > 0 {
		return fitting
	}

	return found
}

// kind is what the word behind a dot names, by whether it is called.
func (s *site) kind() Kind {
	if s.called {
		return Func
	}

	return Field
}

func ofKind(found []Target, kind Kind) []Target {
	var out []Target

	for index := range found {
		if found[index].Item.Kind == kind {
			out = append(out, found[index])
		}
	}

	return out
}

// anyNamed is every member of the project with the name, for a receiver nothing tells.
func (s *Snapshot) anyNamed(from *source, name string, want Kind) []Target {
	s.index()

	var out []Target

	for _, path := range s.order {
		one := s.files[path]
		if one.pkg == "" && s.scope(path) != s.scope(from.path) {
			continue
		}

		facts := s.outline(one)

		for _, index := range facts.names[name] {
			if item := &one.parsed().Items[index]; facts.member[index] && item.Kind == want {
				out = append(out, target(one, item))
			}
		}
	}

	return out
}

// labelled is the field that a struct literal or pattern writes.
func (s *Snapshot) labelled(from *source, one *site) []Target {
	reader := s.reader(from)

	of := reader.named(one.owner, one.at.Start, nil)
	if of != nil && of.item != nil {
		return ofKind(s.membersNamed(of.item, one.name()), Field)
	}

	return nil
}

// spec is a definition of the specs of the same crate.
func (s *Snapshot) spec(from *source, name string) []Target {
	var out []Target

	shared := s.sharing(from.path, name)
	for index := range shared {
		file := shared[index].File
		if strings.HasPrefix(filepath.ToSlash(file), crateOf(file)+"/"+specsModule+"/") {
			out = append(out, shared[index])
		}
	}

	return several(out)
}

func isAnTT(name string) bool { return filepath.Ext(name) == anttExtension }

// proofName is a name of an AnTT file that no binding and no declaration of the file gives.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (s *Snapshot) proofName(from *source, name string) ([]Target, string) {
	for _, use := range from.parsed().Uses {
		if use.Name == name && !strings.Contains(use.Path, specsModule) &&
			!strings.Contains(use.Path, "proofs") {
			return nil, whyOutside
		}
	}

	if specs := s.spec(from, name); len(specs) > 0 {
		return specs, ""
	}

	var out []Target

	shared := s.sharing(from.path, name)
	for index := range shared {
		if isAnTT(shared[index].File) {
			out = append(out, shared[index])
		}
	}

	if len(out) > 0 {
		return several(out), ""
	}

	return nil, whyOutside
}

// ofProof is a word of a proof that names a function, or a local of the function.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (s *Snapshot) ofProof(from *source, one *site) ([]Target, string) {
	name := one.name()
	if one.owner != nil {
		name = one.owner[0]
	}

	var functions []Target

	shared := s.sharing(from.path, name)
	for index := range shared {
		if shared[index].Item.Kind == Func && !isAnTT(shared[index].File) {
			functions = append(functions, shared[index])
		}
	}

	if one.owner == nil {
		return several(functions), whyOutside
	}

	var out []Target

	for index := range functions {
		file := s.files[functions[index].File]
		facts := s.facts(file)
		whole := functions[index].Item.Whole

		for _, at := range facts.bound[one.name()] {
			if start := facts.binds[at].at.Start; whole.Start <= start && start < whole.End {
				out = append(out, bound(file, facts, at))

				break
			}
		}
	}

	return several(out), whyOutside
}

var preludeNames = []string{ //nolint:gochecknoglobals // a fixed list
	"bool",
	"char",
	"str",
	"u8",
	"u16",
	"u32",
	"u64",
	"u128",
	"usize",
	"i8",
	"i16",
	"i32",
	"i64",
	"i128",
	"isize",
	"f32",
	"f64",
	"Self",
	kwSome,
	"None",
	"Ok",
	"Err",
	"Option",
	"Result",
	"Vec",
	"String",
	"Box",
	"Copy",
	"Clone",
	"Debug",
	"Default",
	"PartialEq",
	"Eq",
	"PartialOrd",
	"Ord",
	"Hash",
	"Iterator",
	"IntoIterator",
	"From",
	"Into",
	"TryFrom",
	"TryInto",
	"AsRef",
	"AsMut",
	"Drop",
	"Send",
	"Sync",
	"Sized",
	"Fn",
	"FnMut",
	"FnOnce",
	"ToString",
	"ToOwned",
	"Extend",
	"DoubleEndedIterator",
	"ExactSizeIterator",
	"FromIterator",
	anttResult,
	specsModule,
	kwSelf,
	kwCrate,
	kwSuper,
	"_",
}

// why says why a path names nothing here.
func (s *Snapshot) why(from *source, parts []string, span Span) string {
	head, last := parts[0], parts[len(parts)-1]

	switch {
	case fromOutside(from, head):
		return whyOutside
	case slices.Contains(preludeNames, head) || slices.Contains(preludeNames, last):
		return whyBuiltin
	case strings.HasPrefix(from.text[span.End:], "!"):
		return whyMacro
	case s.isCrate(head):
		return whyCrate
	case len(parts) == 1 && typeLike(last):
		return whyStandard
	default:
		return whyUnknown
	}
}

// fromOutside is true of a path into the standard library or into what the file imports.
func fromOutside(from *source, head string) bool {
	return head == "std" || head == "core" || head == "alloc" ||
		slices.ContainsFunc(from.parsed().Uses, func(use Use) bool { return use.Name == head })
}

func (s *Snapshot) isCrate(name string) bool {
	_, crate := s.found.crates[name]

	return crate
}

// typeLike is true of a name written as a type, not as a constant.
func typeLike(name string) bool {
	first, _ := utf8.DecodeRuneInString(name)

	return unicode.IsUpper(first) && strings.ToUpper(name) != name
}
