package ide

import (
	"slices"
	"strings"
)

// globWalk follows the glob re-exports of one name. It visits each module once and never guesses.
type globWalk struct {
	of    *Snapshot
	seen  map[globStep]bool
	asker place
	found []Target
}

type globStep struct {
	spot, importer place
	name           string
}

// globbed is what the globs of a module pass on: one item, or items of one module that differ in kind.
func (s *Snapshot) globbed(asker place, scope, module, name string) []Target {
	walk := &globWalk{of: s, seen: map[globStep]bool{}, asker: asker, found: nil}
	walk.globs(place{scope: scope, module: module}, name, asker)

	kinds := map[Kind]bool{}

	for index := range walk.found {
		one := &walk.found[index]
		if kinds[one.Item.Kind] || s.ownerModule(one) != s.ownerModule(&walk.found[0]) {
			return nil
		}

		kinds[one.Item.Kind] = true
	}

	return walk.found
}

// node takes what a module has under a name: its own item, else its named use, else its globs.
func (w *globWalk) node(spot, importer place, name string) {
	step := globStep{spot: spot, importer: importer, name: name}
	if w.seen[step] {
		return
	}

	w.seen[step] = true

	if own := w.of.items(spot.scope, join(spot.module, name)); len(own) > 0 {
		w.take(own, importer)

		return
	}

	for _, one := range w.of.found.modules[spot] {
		for _, use := range one.parsed().Uses {
			if use.Name != name || use.InContract || inline(one, use.At.Start) {
				continue
			}

			if visible(use.Vis, spot, importer) {
				w.follow(one, strings.Split(use.Path, "::"), spot)
			}

			return
		}
	}

	w.globs(spot, name, importer)
}

func (w *globWalk) globs(spot place, name string, importer place) {
	for _, one := range w.of.found.modules[spot] {
		for _, use := range one.parsed().Uses {
			if use.Name != "*" || use.InContract || inline(one, use.At.Start) ||
				!visible(use.Vis, spot, importer) {
				continue
			}

			parts := strings.Split(use.Path, "::")
			parts[len(parts)-1] = name
			w.follow(one, parts, spot)
		}
	}
}

// follow goes to the last name of a path that the module at writes.
func (w *globWalk) follow(from *source, parts []string, spot place) {
	last := len(parts) - 1
	if to, ok := w.of.moduleAt(from, parts[:last], 0); ok {
		w.node(to, spot, parts[last])
	}
}

func (w *globWalk) take(items []Target, importer place) {
	for index := range items {
		one := &items[index]
		owner := w.of.ownerModule(one)

		reach := reachOf(w.of.files[one.File].text[one.Item.Whole.Start:one.Item.At.Start])
		if one.Item.Public && reach == "" {
			reach = kwPub
		}

		if one.Item.Kind == Impl || one.Item.Test ||
			!visible(reach, owner, importer) || !visible(reach, owner, w.asker) {
			continue
		}

		if !slices.ContainsFunc(w.found, func(had Target) bool { return same(&had, one) }) {
			w.found = append(w.found, *one)
		}
	}
}

// ownerModule is the module whose privacy an item has: that of the enum for a variant.
func (s *Snapshot) ownerModule(one *Target) place {
	above, _, _ := strings.CutLast(one.Item.Path, "::")
	if one.Item.Kind == Variant {
		above, _, _ = strings.CutLast(above, "::")
	}

	return place{scope: s.scope(one.File), module: join(s.files[one.File].module, above)}
}

// moduleAt is the module that a path names, written in the file.
func (s *Snapshot) moduleAt(from *source, parts []string, hops int) (place, bool) {
	scope := s.scope(from.path)
	if len(parts) == 0 {
		return place{scope: scope, module: from.module}, true
	}

	module, parts := supers(from.module, parts)
	rest := strings.Join(parts[1:], "::")

	if base, rooted := rootOf(parts[0], module); rooted {
		return place{scope: scope, module: join(base, rest)}, true
	}

	child := join(module, parts[0])
	if len(s.found.modules[place{scope: scope, module: child}]) > 0 ||
		len(s.items(scope, child)) > 0 {
		return place{scope: scope, module: join(child, rest)}, true
	}

	for _, use := range from.parsed().Uses {
		if use.Name == parts[0] && use.Path != parts[0] && hops < maxHops {
			return s.moduleAt(from, append(strings.Split(use.Path, "::"), parts[1:]...), hops+1)
		}
	}

	return s.otherCrate(from, parts[0], rest)
}

// otherCrate is the module in a locked package or in a crate of the project that the head names.
func (s *Snapshot) otherCrate(from *source, head, rest string) (place, bool) {
	if full, known := s.names[head]; known {
		return place{scope: full + "\x00", module: rest}, true
	}

	crate, known := s.found.crates[head]

	return place{scope: crate, module: rest}, known && from.pkg == ""
}

// inline says that the offset stands in a module written inside the file.
func inline(one *source, offset int) bool {
	return slices.ContainsFunc(one.parsed().Items, func(item Item) bool {
		return item.Kind == Module && item.Body.Start <= offset && offset < item.Body.End
	})
}

// reachOf is the word in the brackets of "pub(...)" in the head of an item.
func reachOf(head string) string {
	_, after, found := strings.Cut(head, "pub(")
	if !found {
		return ""
	}

	word, _, _ := strings.Cut(after, ")")
	word, _, _ = strings.Cut(strings.TrimSpace(word), " ")

	return word
}

// visible says whether what the owner declares with this word is seen from a place.
func visible(vis string, owner, from place) bool {
	switch vis {
	case kwPub:
		return true
	case kwCrate:
		return from.scope == owner.scope
	case kwSuper:
		above, _, _ := strings.CutLast(owner.module, "::")
		if above == owner.module {
			above = ""
		}

		owner.module = above
	default:
	}

	return from.scope == owner.scope &&
		(owner.module == "" || from.module == owner.module ||
			strings.HasPrefix(from.module, owner.module+"::"))
}
