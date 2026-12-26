package assistants

import (
	"bytes"
	"slices"
	"strings"

	"github.com/tailscale/hujson"
)

const jsonUnit = "  "

func (f format) rewriteJSON(text []byte, what change, program string) ([]byte, error) {
	if len(bytes.TrimSpace(text)) == 0 {
		text = []byte("{}\n")
	}

	root, err := hujson.Parse(slices.Clone(text))
	if err != nil {
		return nil, wrap("it does not parse", err)
	}

	top, ok := root.Value.(*hujson.Object)
	if !ok {
		return nil, errShape
	}

	unit := indentOf(top, jsonUnit)

	switch what {
	case changeAdd:
		err = addJSON(
			top,
			append(slices.Clone(f.at), f.key()),
			object(f.entry(program)),
			"",
			unit,
		)
	case changeRepoint:
		err = repointJSON(top, append(slices.Clone(f.at), f.key()), program)
	case changeRemove:
		removeJSON(top, append(slices.Clone(f.at), f.key()))
	default:
	}

	if err != nil {
		return nil, err
	}

	return root.Pack(), nil
}

// object keeps the fields of an entry in the order they are given.
type object []field

func render(value any, indent, unit string) string {
	fields, ok := value.(object)
	if !ok {
		return strings.ReplaceAll(scalar(value), `","`, `", "`)
	}

	lines := make([]string, 0, len(fields))
	for _, one := range fields {
		lines = append(lines, indent+unit+scalar(one.key)+": "+render(one.value, indent+unit, unit))
	}

	return "{\n" + strings.Join(lines, ",\n") + "\n" + indent + "}"
}

func indentOf(obj *hujson.Object, fallback string) string {
	if len(obj.Members) == 0 {
		return fallback
	}

	before := string(obj.Members[0].Name.BeforeExtra)

	at := strings.LastIndexByte(before, '\n')
	if at < 0 || strings.TrimLeft(before[at+1:], " \t") != "" || at+1 == len(before) {
		return fallback
	}

	return before[at+1:]
}

func memberOf(obj *hujson.Object, key string) int {
	return slices.IndexFunc(obj.Members, func(member hujson.ObjectMember) bool {
		name, ok := member.Name.Value.(hujson.Literal)

		return ok && name.String() == key
	})
}

// addJSON sets the value at path, making the objects on the way. indent is that of the closing brace.
func addJSON(obj *hujson.Object, path []string, value object, indent, unit string) error {
	inner := indentOf(obj, indent+unit)

	if at := memberOf(obj, path[0]); at >= 0 && len(path) > 1 {
		child, ok := obj.Members[at].Value.Value.(*hujson.Object)
		if !ok {
			return errShape
		}

		return addJSON(child, path[1:], value, inner, unit)
	}

	var whole any = value
	for i := len(path) - 1; i > 0; i-- {
		whole = object{{key: path[i], value: whole}}
	}

	parsed, err := hujson.Parse([]byte(render(whole, inner, unit)))
	if err != nil {
		return wrap("write the entry", err)
	}

	parsed.BeforeExtra = hujson.Extra(" ")
	tail := string(obj.AfterExtra)
	closing := "\n" + indent

	if at := strings.LastIndexByte(tail, '\n'); at >= 0 {
		tail, closing = tail[:at], tail[at:]
	}

	member := hujson.ObjectMember{
		Name: hujson.Value{ //nolint:exhaustruct_v5 // the library fills the offsets
			BeforeExtra: hujson.Extra(tail + "\n" + inner),
			Value:       hujson.String(path[0]),
		},
		Value: parsed,
	}

	if last := len(obj.Members) - 1; last >= 0 && obj.Members[last].Value.AfterExtra != nil {
		member.Value.AfterExtra = hujson.Extra{}
	}

	obj.Members = append(obj.Members, member)
	obj.AfterExtra = hujson.Extra(closing)

	return nil
}

func repointJSON(obj *hujson.Object, path []string, program string) error {
	at := memberOf(obj, path[0])
	if at < 0 {
		return errShape
	}

	child, ok := obj.Members[at].Value.Value.(*hujson.Object)
	if !ok {
		return errShape
	}

	if len(path) > 1 {
		return repointJSON(child, path[1:], program)
	}

	command := memberOf(child, keyCommand)
	if command < 0 {
		return errShape
	}

	switch held := child.Members[command].Value.Value.(type) {
	case *hujson.Array:
		held.Elements[0].Value = hujson.String(program)
	default:
		child.Members[command].Value.Value = hujson.String(program)
	}

	return nil
}

// removeJSON takes the member at path out and leaves the list that held it.
//
//nolint:cyclop // one case per branch, read in one place
func removeJSON(
	obj *hujson.Object,
	path []string,
) {
	index := memberOf(obj, path[0])
	if index < 0 {
		return
	}

	if len(path) > 1 {
		if child, ok := obj.Members[index].Value.Value.(*hujson.Object); ok {
			removeJSON(child, path[1:])
		}

		return
	}

	gone := obj.Members[index]
	comments := string(gone.Name.BeforeExtra)

	if cut := strings.LastIndexByte(comments, '\n'); cut >= 0 {
		comments = comments[:cut]
	}

	obj.Members = slices.Delete(obj.Members, index, index+1)

	switch {
	case index < len(obj.Members):
		next := &obj.Members[index].Name
		next.BeforeExtra = hujson.Extra(comments + string(next.BeforeExtra))
	default:
		obj.AfterExtra = hujson.Extra(comments + string(obj.AfterExtra))

		if last := len(obj.Members) - 1; last >= 0 && gone.Value.AfterExtra != nil {
			obj.Members[last].Value.AfterExtra = hujson.Extra{}
		}
	}

	if len(obj.Members) == 0 && len(bytes.TrimSpace(obj.AfterExtra)) == 0 {
		obj.AfterExtra = nil
	}
}
