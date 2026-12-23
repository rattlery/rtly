package calls

import (
	"slices"
	"strings"
)

// found is all a path can stand for. outside is no dependency's name, lost one that may be.
type found struct {
	mod     *module
	typ     *typ
	funcs   []*function
	outside bool
	lost    bool
}

func (f *found) empty() bool {
	return f.mod == nil && f.typ == nil && f.funcs == nil && !f.outside && !f.lost
}

func (f *found) add(more *found) {
	if f.mod == nil {
		f.mod = more.mod
	}

	if f.typ == nil {
		f.typ = more.typ
	}

	if f.funcs == nil {
		f.funcs = more.funcs
	} else if len(more.funcs) > 0 && more.funcs[0] != f.funcs[0] {
		f.lost = true
	}

	f.outside = f.outside || more.outside
	f.lost = f.lost || more.lost
}

type step struct {
	in   *module
	name string
}

type universe struct {
	byName map[string][]*crate
	// offered holds the method names of the dependencies, provided those that a trait gives a type.
	offered  map[string]bool
	provided map[string]bool
	steps    int
}

// maxSteps ends the search in code whose names lead in circles.
const maxSteps = 20000

func none() found { return found{mod: nil, typ: nil, funcs: nil, outside: false, lost: false} }

func (u *universe) crate(from *crate, name string) found {
	out := none()

	if slices.Contains([]string{"std", "core", "alloc", "native", "proc_macro", wordTest}, name) {
		out.outside = true

		return out
	}

	all := u.byName[plain(name)]
	for _, item := range all {
		u.open(item)
	}

	near := slices.IndexFunc(all, func(item *crate) bool { return item.pkg == from.pkg })

	switch {
	case near >= 0:
		out.mod = all[near].root
	case len(all) == 1:
		out.mod = all[0].root
	case len(all) > 1:
		out.lost = true
	default:
	}

	return out
}

// open reads a crate the first time a name asks for it, so a package that is never named is not read.
func (u *universe) open(item *crate) {
	if item.opened {
		return
	}

	item.opened = true
	if !item.made {
		item.load(item.root, item.file, item.dir)
	}

	steps := u.steps
	u.link(item)
	u.steps = steps
}

// fromPackage tells whether a path starts at a locked package, directly or through a use.
func (u *universe) fromPackage(scope *module, names []string) bool {
	first := names[0]
	if first == "::" && len(names) > 1 {
		first = names[1]
	}

	for level := scope; level != nil; level = level.parent {
		if refs := level.uses[first]; len(refs) > 0 {
			path := refs[0].path
			if path[0] == "::" {
				path = path[1:]
			}

			if len(path) > 0 {
				first = path[0]
			}

			break
		}

		if !level.block {
			break
		}
	}

	got := u.crate(scope.crate, first)

	return got.lost || got.mod != nil && got.mod.crate.pkg != nil
}

func (u *universe) resolve(scope *module, self *owner, names []string, trail map[step]bool) found {
	u.steps++
	if u.steps > maxSteps {
		out := none()
		out.lost = true

		return out
	}

	if len(names) == 0 {
		return none()
	}

	got, rest := u.first(scope, self, names, trail)

	for _, name := range rest {
		got = u.member(&got, name, trail)
	}

	return got
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (u *universe) first(
	scope *module, self *owner, names []string, trail map[step]bool,
) (found, []string) {
	out := none()

	switch names[0] {
	case "::":
		if len(names) == 1 {
			return out, nil
		}

		return u.crate(scope.crate, names[1]), names[2:]
	case "crate":
		out.mod = scope.crate.root
	case wordSelf:
		out.mod = outermost(scope)
	case "super":
		out.mod = outermost(scope).parent
		if out.mod != nil {
			out.mod = outermost(out.mod)
		}
	case "Self":
		if self != nil {
			out.typ = self.typ
			out.outside = self.typ == nil
		}
	default:
		out = u.lookup(scope, names[0], trail)
	}

	return out, names[1:]
}

func outermost(scope *module) *module {
	for scope.block {
		scope = scope.parent
	}

	return scope
}

func (u *universe) lookup(scope *module, name string, trail map[step]bool) found {
	for level := scope; level != nil; level = level.parent {
		got := u.inside(level, scope, name, trail)
		if !got.empty() {
			return got
		}

		if !level.block {
			break
		}
	}

	got := u.crate(scope.crate, name)
	if got.empty() && common(name) {
		got.outside = true
	}

	return got
}

// inside looks a name up in one module, as code in from sees it.
func (u *universe) inside(home, from *module, name string, trail map[step]bool) found {
	out := found{
		mod:     home.mods[name],
		typ:     home.types[name],
		funcs:   nil,
		outside: false,
		lost:    false,
	}
	if item := home.funcs[name]; item != nil {
		out.funcs = []*function{item}
	}

	here := step{in: home, name: name}
	if trail[here] {
		return out
	}

	trail[here] = true
	defer delete(trail, here)

	for _, item := range home.uses[name] {
		got := u.resolve(home, nil, item.path, trail)
		if got.empty() {
			got.lost = true
		}

		out.add(&got)
	}

	if !out.empty() {
		return out
	}

	for _, item := range home.globs {
		if !item.public && !within(from, home) {
			continue
		}

		got := u.glob(home, from, item.path, name, trail)
		out.add(&got)
	}

	return out
}

func (u *universe) glob(in, from *module, path []string, name string, trail map[step]bool) found {
	target := u.resolve(in, nil, path, trail)

	switch {
	case target.mod != nil && target.mod.hidden[name] && !within(from, target.mod):
		return none()
	case target.mod != nil:
		return u.inside(target.mod, from, name, trail)
	case target.typ != nil:
		got := u.member(&target, name, trail)
		got.lost = false

		return got
	default:
		return none()
	}
}

func within(from, in *module) bool {
	for ; from != nil; from = from.parent {
		if from == in {
			return true
		}
	}

	return false
}

func (u *universe) member(got *found, name string, trail map[step]bool) found {
	switch {
	case got.mod != nil && name == "super":
		out := none()
		out.mod = got.mod.parent

		return out
	case got.mod != nil:
		out := u.inside(got.mod, got.mod, name, trail)
		if out.empty() {
			out.lost = got.mod.crate.pkg != nil
			out.outside = !out.lost
		}

		return out
	case got.typ != nil:
		return u.method(got.typ, name, trail)
	default:
		return found{mod: nil, typ: nil, funcs: nil, outside: got.outside, lost: !got.outside}
	}
}

func (u *universe) method(base *typ, name string, trail map[step]bool) found {
	out := none()

	if base.alias != nil {
		meant := u.resolve(base.module, nil, base.alias, trail)
		if meant.typ != nil && meant.typ.alias == nil {
			return u.method(meant.typ, name, trail)
		}

		out.outside = meant.outside
		out.lost = !meant.outside

		return out
	}

	funcs := base.methods[name]
	direct := slices.DeleteFunc(slices.Clone(funcs), func(item *function) bool {
		return item.owner.trait
	})

	if len(direct) > 0 {
		funcs = direct
	}

	dependency := base.module.crate.pkg != nil

	switch {
	case base.trait:
		out.lost = dependency
	case len(funcs) > 0:
		out.funcs = funcs
	case dependency && !constructor(name):
		out.lost = true
	default:
		out.lost = u.provided[name]
	}

	return out
}

func constructor(name string) bool { return name != "" && name[0] >= 'A' && name[0] <= 'Z' }

func common(name string) bool {
	return slices.Contains(strings.Fields("u8 u16 u32 u64 u128 usize i8 i16 i32 i64 i128 isize "+
		"f32 f64 bool char str Vec String Box Option Result Some None Ok Err Default From Into "+
		"TryFrom TryInto Iterator IntoIterator FromIterator Extend Clone Drop ToString ToOwned "+
		"AsRef AsMut PartialEq PartialOrd Eq Ord Fn FnMut FnOnce drop"), name)
}
