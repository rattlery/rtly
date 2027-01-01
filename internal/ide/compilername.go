package ide

import (
	"slices"
	"strings"
)

// CompilerName is a function as the compiler names it inside its file's module: the parts joined
// by "-", with "impl-Type" or "impl-Trait-for-Type" for the block around a method.
func (f *File) CompilerName(item *Item) string {
	parts := strings.Split(item.Path, "::")

	var around *Item

	for index := range f.Items {
		one := &f.Items[index]
		if one.Kind == Impl && one.Whole.Start <= item.At.Start && item.At.Start < one.Whole.End &&
			(around == nil || one.Whole.Start > around.Whole.Start) {
			around = one
		}
	}

	if around != nil && len(parts) > 1 {
		block := []string{implMark, around.Name}
		if trait := implTrait(around.Signature); trait != "" {
			block = []string{implMark, trait, kwFor, around.Name}
		}

		parts = slices.Concat(parts[:len(parts)-2], block, parts[len(parts)-1:])
	}

	return strings.Join(parts, "-")
}

// implTrait is the last name of the trait in the head of an impl block, or "".
func implTrait(signature string) string {
	name, depth := "", 0

	for _, one := range lex(signature) {
		switch text := signature[one.start:one.end]; {
		case text == "<":
			depth++
		case text == ">":
			depth--
		case depth > 0:
		case text == kwFor:
			return name
		case text == kwWhere:
			return ""
		case one.class == word && text != kwImpl:
			name = text
		default:
		}
	}

	return ""
}
