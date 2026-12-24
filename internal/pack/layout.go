package pack

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/rattlery/core/canon"
)

var errShape = errors.New("no canonical form")

type keyAt struct {
	key  string
	line int
}

type reader struct {
	dec            *json.Decoder
	raw            []byte
	twice, unknown []keyAt
}

// fault names the line and the reason for what no layout of a manifest may hold.
func fault(raw []byte) string {
	err := json.Unmarshal(raw, new(json.RawMessage))
	if syntax, ok := errors.AsType[*json.SyntaxError](err); ok {
		return misspelt(raw[:max(syntax.Offset-1, 0)], raw, syntax)
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	for {
		token, err := dec.Token()
		if err != nil {
			return ""
		}

		line := lineOf(raw[:dec.InputOffset()])

		switch got := token.(type) {
		case nil:
			return "null is not allowed, give a value or remove the field" + line
		case json.Number:
			_, err = strconv.ParseUint(got.String(), 10, 64)
			if err != nil {
				return "write " + got.String() + " as a whole number" + line
			}
		default:
		}
	}
}

func misspelt(before, raw []byte, syntax *json.SyntaxError) string {
	rest := bytes.TrimSpace(raw[len(before):])
	kept := bytes.TrimRight(before, " \t\r\n")

	if bytes.HasSuffix(kept, []byte(",")) && len(rest) > 0 && (rest[0] == '}' || rest[0] == ']') {
		return "remove the comma before the closing " + string(rest[:1]) + lineOf(kept)
	}

	return "it is not valid JSON, " + syntax.Error() + lineOf(before)
}

func lineOf(before []byte) string {
	return " (line " + strconv.Itoa(1+bytes.Count(before, []byte("\n"))) + ")"
}

// canonical gives a manifest in any layout the bytes the hub checks. One that has none,
// such as with a key twice, stays as it is for the parser to refuse.
func canonical(raw []byte) []byte {
	val, read, err := readLayout(raw)
	if err != nil || len(read.twice) > 0 {
		return raw
	}

	out, err := canon.Encode(val, canon.MaxInput)
	if err != nil {
		return raw
	}

	return out
}

func readLayout(raw []byte) (canon.Value, reader, error) {
	read := reader{dec: json.NewDecoder(bytes.NewReader(raw)), raw: raw, twice: nil, unknown: nil}
	read.dec.UseNumber()

	if !utf8.Valid(raw) || !json.Valid(raw) {
		return canon.Value{}, read, errShape //nolint:exhaustruct // no value
	}

	val, err := read.value("", 0)

	return val, read, err
}

func (r *reader) value(under string, depth int) (canon.Value, error) {
	var val canon.Value

	token, err := r.dec.Token()
	if err != nil || depth > canon.MaxDepth {
		return val, errShape
	}

	switch got := token.(type) {
	case string:
		val.Kind, val.Text = canon.String, got
	case bool:
		val.Kind, val.Flag = canon.Bool, got
	case json.Number:
		val.Kind = canon.Number
		val.Number, err = strconv.ParseUint(got.String(), 10, 64)
	case json.Delim:
		val, err = r.nested(got, under, depth)
	default:
		err = errShape
	}

	if err != nil {
		return val, errShape
	}

	return val, nil
}

func (r *reader) nested(open json.Delim, under string, depth int) (canon.Value, error) {
	var (
		val canon.Value
		err error
	)

	if open == '{' {
		val.Kind = canon.Object
		val.Members, err = r.object(under, depth)
	} else {
		val.Kind = canon.Array
		val.Items, err = r.array(under, depth)
	}

	if err != nil {
		return val, err
	}

	_, err = r.dec.Token()
	if err != nil {
		return val, errShape
	}

	return val, nil
}

func (r *reader) array(under string, depth int) ([]canon.Value, error) {
	var items []canon.Value

	for r.dec.More() {
		item, err := r.value(under, depth+1)
		if err != nil {
			return nil, err
		}

		items = append(items, item)
	}

	return items, nil
}

func (r *reader) object(under string, depth int) ([]canon.Member, error) {
	var members []canon.Member

	seen := map[string]bool{}

	for r.dec.More() {
		token, err := r.dec.Token()

		key, ok := token.(string)
		if err != nil || !ok {
			return nil, errShape
		}

		found := keyAt{key: key, line: 1 + bytes.Count(r.raw[:r.dec.InputOffset()], []byte("\n"))}
		if seen[key] {
			r.twice = append(r.twice, found)
		}

		seen[key] = true

		if !allowed(under, depth, key) {
			r.unknown = append(r.unknown, found)
		}

		val, err := r.value(key, depth+1)
		if err != nil {
			return nil, err
		}

		members = append(members, canon.Member{Key: key, Value: val})
	}

	return members, nil
}

// allowed says whether key belongs in the object that sits under the field named under.
func allowed(under string, depth int, key string) bool {
	switch {
	case depth == 0:
		return slices.Contains(manifestKeys, key)
	case under == depsKey:
		return slices.Contains(strings.Fields("manifest name version"), key)
	case under == filesKey:
		return slices.Contains(strings.Fields("hash role size"), key)
	default:
		return true
	}
}
