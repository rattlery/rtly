package assistants

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/tailscale/hujson"
	"go.yaml.in/yaml/v4"
)

const (
	serverName    = "rtly"
	mcpServers    = "mcpServers"
	keyCommand    = "command"
	keyArgs       = "args"
	keyName       = "name"
	serveArg      = "mcp"
	mcpServersKey = "mcp_servers"
	goosWindows   = "windows"
	// gooseTimeout is in seconds.
	gooseTimeout = 300
)

type language int

const (
	langJSON language = iota
	langTOML
	langYAML
)

type shape int

const (
	shapePlain shape = iota
	shapeTyped
	shapeCopilot
	shapeLocal
	shapeTransport
	shapeNamed
	shapeGoose
	shapeContinue
)

// format is where a config keeps its servers and what an entry looks like.
type format struct {
	// name is that of an entry which starts rtly mcp and is not called rtly.
	name  string
	at    []string
	lang  language
	shape shape
	// list holds the servers as items with a name, not as keys.
	list bool
}

func (f format) key() string {
	if f.name != "" {
		return f.name
	}

	return serverName
}

//nolint:exhaustruct_v5 // no list or name
func jsonAt(
	s shape,
	at ...string,
) format {
	return format{lang: langJSON, shape: s, at: at}
} //nolint:exhaustruct_v5 // no list or name

type field struct {
	value any
	key   string
}

func (f format) entry(program string) []field {
	command := field{key: keyCommand, value: program}
	args := field{key: keyArgs, value: []string{serveArg}}
	name := field{key: keyName, value: serverName}
	stdio := field{key: "type", value: "stdio"}
	local := field{key: "type", value: "local"}
	enabled := field{key: "enabled", value: true}

	//nolint:exhaustive // the rest share the last line
	switch f.shape {
	case shapeTyped:
		return []field{stdio, command, args}
	case shapeCopilot:
		return []field{stdio, command, args, {key: "tools", value: []string{"*"}}}
	case shapeLocal:
		return []field{local, {key: keyCommand, value: []string{program, serveArg}}, enabled}
	case shapeTransport:
		return []field{name, {key: "transport", value: "stdio"}, command, args}
	case shapeNamed:
		return []field{name, command, args}
	case shapeGoose:
		return []field{
			name,
			stdio,
			{key: "cmd", value: program},
			args,
			enabled,
			{key: "timeout", value: gooseTimeout},
		}
	case shapeContinue:
		return []field{name, stdio, command, args}
	default:
	}

	return []field{command, args}
}

// otherBreaks end a line for the YAML parser and not for rtly.
const otherBreaks = "\r\xc2\x85\xe2\x80\xa8\xe2\x80\xa9"

var errShape = errors.New("it does not have the shape rtly expects")

// unbare ends the lines with line feeds when most of them end in a carriage return alone.
func unbare(text []byte) ([]byte, bool) {
	windows := bytes.Count(text, []byte("\r\n"))
	if bytes.Count(text, []byte("\r"))-windows <= bytes.Count(text, []byte("\n")) {
		return text, false
	}

	text = bytes.ReplaceAll(text, []byte("\r\n"), []byte("\n"))

	return bytes.ReplaceAll(text, []byte("\r"), []byte("\n")), true
}

// decode reads a config of any of the three languages.
func decode(lang language, text []byte) (map[string]any, error) {
	text, _ = unbare(text)
	out := map[string]any{}

	if len(bytes.TrimSpace(text)) == 0 {
		return out, nil
	}

	var err error

	switch lang {
	case langJSON:
		var plain []byte

		plain, err = hujson.Standardize(slices.Clone(text))
		if err == nil {
			err = json.Unmarshal(plain, &out)
		}
	case langTOML:
		err = toml.Unmarshal(text, &out)
	case langYAML:
		err = yaml.Unmarshal(text, &out)
	default:
	}

	if err != nil {
		return nil, wrap("it does not parse", err)
	}

	if out == nil {
		out = map[string]any{}
	}

	return out, nil
}

// entries are the servers of a config by name.
func (f format) entries(doc map[string]any) (map[string]any, error) {
	var node any = doc

	for _, key := range f.at {
		table, isTable := node.(map[string]any)
		if !isTable {
			return nil, errShape
		}

		node, isTable = table[key]
		if !isTable || node == nil {
			return map[string]any{}, nil
		}
	}

	if !f.list {
		table, isTable := node.(map[string]any)
		if !isTable {
			return nil, errShape
		}

		return table, nil
	}

	out := map[string]any{}

	for _, item := range items(node) {
		if name, named := item[keyName].(string); named {
			out[name] = item
		}
	}

	return out, nil
}

// server gives the entry this format names, if the config has it.
//
//nolint:gocritic // named results are refused by nonamedreturns
func (f format) server(
	doc map[string]any,
) (map[string]any, bool, error) {
	all, err := f.entries(doc)
	if err != nil {
		return nil, false, err
	}

	entry, held := all[f.key()]
	out, _ := entry.(map[string]any) //nolint:errcheck,revive // another type reads as absent

	return out, held, nil
}

func items(node any) []map[string]any {
	switch list := node.(type) {
	case []map[string]any:
		return list
	case []any:
		out := make([]map[string]any, 0, len(list))

		for _, item := range list {
			table, _ := item.(map[string]any) //nolint:errcheck,revive // another type reads as absent
			out = append(out, table)
		}

		return out
	default:
		return nil
	}
}

// launched is the program and arguments an entry starts.
//
//nolint:gocritic // named results are refused by nonamedreturns
func launched(
	entry map[string]any,
) (string, []any) {
	if both, ok := entry[keyCommand].([]any); ok && len(both) > 0 {
		program, _ := both[0].(string) //nolint:errcheck,revive // another type reads as absent

		return program, both[1:]
	}

	program, ok := entry[keyCommand].(string)
	if !ok {
		program, _ = entry["cmd"].(string) //nolint:errcheck,revive // another type reads as absent
	}

	args, _ := entry[keyArgs].([]any) //nolint:errcheck,revive // another type reads as absent

	return program, args
}

// without is the config with no rtly entry and no container that is empty for it.
func (f format) without(doc map[string]any) any {
	return prune(doc, f.at, f.list, f.key())
}

//nolint:revive,cyclop // the two layouts share one walk, one case per branch
func prune(
	node any,
	path []string,
	list bool,
	name string,
) any {
	if len(path) == 0 { //nolint:nestif // the list and the table end apart
		if list {
			kept := []any{}

			for _, item := range items(node) {
				if item[keyName] != name {
					kept = append(kept, item)
				}
			}

			return emptyAsNil(kept, len(kept))
		}

		table, ok := node.(map[string]any)
		if !ok {
			return node
		}

		kept := map[string]any{}

		for key, value := range table {
			if key != name {
				kept[key] = value
			}
		}

		return emptyAsNil(kept, len(kept))
	}

	table, ok := node.(map[string]any)
	if !ok {
		return node
	}

	kept := map[string]any{}

	for key, value := range table {
		if key == path[0] {
			value = prune(value, path[1:], list, name)
		}

		if value != nil {
			kept[key] = value
		}
	}

	return emptyAsNil(kept, len(kept))
}

func emptyAsNil(value any, size int) any {
	if size == 0 {
		return nil
	}

	return value
}

type change int

const (
	changeAdd change = iota
	// changeRepoint keeps an entry and names the program in it.
	changeRepoint
	changeRemove
)

// rewrite gives the new text of a config, and refuses one that would differ in more than the rtly entry.
func (f format) rewrite(
	text []byte,
	what change,
	program string,
) ([]byte, error) {
	body := bytes.TrimPrefix(text, []byte("\xef\xbb\xbf"))
	bom := text[:len(text)-len(body)]
	// Most lines decide, so that one pasted line does not change all the others.
	windows := bytes.Count(body, []byte("\r\n"))
	crlf := windows > bytes.Count(body, []byte("\n"))-windows
	body, bare := unbare(body)
	body = bytes.ReplaceAll(body, []byte("\r\n"), []byte("\n"))

	next, err := f.changed(body, what, program)
	if err != nil {
		if f.lang == langYAML && bytes.ContainsAny(body, otherBreaks) {
			return nil, fmt.Errorf(
				"%w: it has a line break of another kind (U+0085, U+2028, U+2029 "+
					"or a lone carriage return). Replace it with a normal line break and run this again",
				err,
			)
		}

		return nil, err
	}

	if bare {
		next = bytes.ReplaceAll(next, []byte("\n"), []byte("\r"))
	} else if crlf {
		next = bytes.ReplaceAll(next, []byte("\n"), []byte("\r\n"))
	}

	return append(slices.Clone(bom), next...), nil
}

// changed is the config with the edit, checked to differ in the rtly entry only.
//
//nolint:cyclop // one case per branch, read in one place
func (f format) changed(body []byte, what change, program string) ([]byte, error) {
	before, err := decode(f.lang, body)
	if err != nil {
		return nil, err
	}

	var next []byte

	switch f.lang {
	case langJSON:
		next, err = f.rewriteJSON(body, what, program)
	case langTOML:
		next, err = f.rewriteTOML(body, what, program)
	case langYAML:
		next, err = f.rewriteYAML(body, what, program)
	default:
	}

	if err != nil {
		return nil, err
	}

	after, err := decode(f.lang, next)
	if err != nil {
		return nil, fmt.Errorf("the edit would break it: %w", err)
	}

	_, held, err := f.server(after)
	if err != nil || held == (what == changeRemove) ||
		!reflect.DeepEqual(f.without(before), f.without(after)) {
		return nil, errShape
	}

	return next, nil
}

// snippet is what to paste into a config rtly will not edit.
func (f format) snippet(program string) string {
	f.name = "" //nolint:revive // the copy is the point

	out, err := f.rewrite(nil, changeAdd, program)
	if err != nil {
		return ""
	}

	return strings.TrimRight(string(out), "\n")
}

// scalar writes a value as JSON, which TOML and YAML read the same way.
func scalar(value any) string {
	var out strings.Builder

	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)

	if enc.Encode(value) != nil {
		return ""
	}

	return strings.TrimSuffix(out.String(), "\n")
}

func wrap(what string, err error) error { return fmt.Errorf("%s: %w", what, err) }
