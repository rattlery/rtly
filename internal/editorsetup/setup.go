// Package editorsetup writes the settings that make an editor start rtly lsp.
package editorsetup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/rattlery/rtly/internal/swap"
	"github.com/tailscale/hujson"
)

var (
	ErrUnknown   = errors.New("no such editor")
	ErrLeftAlone = errors.New("left alone")
)

// Machine is where the person who runs rtly keeps settings.
type Machine struct {
	Getenv            func(string) string
	Dir, Config, GOOS string
}

// File is one file to write: Adds is what is shown, Data is all of it afterwards.
type File struct {
	Path, Adds string
	Data       []byte
}

type Setup struct {
	Needs, Without string
	// Files are those that lack the settings. There are none once the editor is set up.
	Files []File
}

type part struct {
	path, text string
	// keys leads to the setting of a JSON file.
	keys []string
	mode mode
}

type mode uint8

const (
	ownFile mode = iota
	appended
	appendedTOML
	merged
)

// Names are the editors that Prepare knows.
func Names() []string {
	known := editors()

	out := make([]string, len(known))
	for index := range known {
		out[index] = known[index].name
	}

	return out
}

// Prepare reads what the editor has and works out what to write. It writes nothing.
func Prepare(name string, machine *Machine) (Setup, error) {
	known := editors()

	found := slices.IndexFunc(known, func(one editor) bool { return one.name == name })
	if found < 0 {
		return Setup{Files: nil, Needs: "", Without: ""}, fmt.Errorf("%w: %s", ErrUnknown, name)
	}

	parts := known[found].parts(machine.places())

	out := Setup{Files: nil, Needs: known[found].needs, Without: known[found].without}

	for index := range parts {
		one := &parts[index]

		data, err := one.after()
		if err != nil {
			return out, fmt.Errorf("%s was %w: %w. Add this by hand:\n%s",
				one.path, ErrLeftAlone, err, one.text)
		}

		if data != nil {
			out.Files = append(out.Files, File{Path: one.path, Adds: one.text, Data: data})
		}
	}

	return out, nil
}

const (
	dirPerm  = 0o700
	filePerm = 0o600
)

// Write writes one file.
func Write(one *File) error {
	err := os.MkdirAll(filepath.Dir(one.Path), dirPerm)
	if err == nil {
		err = swap.File(one.Path, one.Data, filePerm)
	}

	if err != nil {
		return fmt.Errorf("write %s: %w", one.Path, err)
	}

	return nil
}

var (
	errOther    = errors.New("it has other settings for this")
	errNotAList = errors.New("it does not hold settings in the shape expected")
)

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (p *part) read() ([]byte, bool, error) {
	raw, err := swap.Read(p.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, true, nil
	}

	if err == nil {
		raw, err = swap.Text(raw)
	}

	if err != nil {
		return nil, false, fmt.Errorf("read it: %w", err)
	}

	return raw, false, nil
}

// after is the whole file with the settings in it, or nil where they already are.
func (p *part) after() ([]byte, error) {
	raw, missing, err := p.read()
	if err != nil {
		return nil, err
	}

	old := strings.ReplaceAll(string(raw), "\r\n", "\n")

	switch {
	case missing || strings.TrimSpace(old) == "":
		return []byte(p.text), nil
	case p.mode == merged:
		return p.merge(raw)
	case old == p.text || p.mode != ownFile && strings.Contains(old, p.text):
		return nil, nil
	case p.mode == ownFile || strings.Contains(old, "rtly"):
		return nil, errOther
	}

	return p.appendTo(string(raw))
}

// appendTo is the file with the block at its end.
func (p *part) appendTo(old string) ([]byte, error) {
	end, block := "\n", p.text
	if strings.Contains(old, "\r\n") {
		end, block = "\r\n", strings.ReplaceAll(block, "\n", "\r\n")
	}

	out := old
	if out != "" {
		out = strings.TrimRight(out, "\r\n") + end + end
	}

	out += block

	if p.mode != appendedTOML {
		return []byte(out), nil
	}

	var whole map[string]any

	_, err := toml.Decode(out, &whole)
	if err != nil {
		return nil, fmt.Errorf("it does not read as TOML with this added: %w", err)
	}

	if strings.Contains(old, `"rattle"`) {
		return nil, errOther
	}

	return []byte(out), nil
}

// merge adds the setting to a JSON file and keeps its comments and every other setting.
func (p *part) merge(raw []byte) ([]byte, error) {
	var want any

	err := json.Unmarshal([]byte(p.text), &want)
	if err != nil {
		return nil, fmt.Errorf("read the setting: %w", err)
	}

	for _, key := range p.keys {
		want = want.(map[string]any)[key] //nolint:errcheck,forcetypeassert // our own text
	}

	tree, err := hujson.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("it does not read as JSON: %w", err)
	}

	plain := tree.Clone()
	plain.Standardize()

	var have any

	err = json.Unmarshal(plain.Pack(), &have)
	if err != nil {
		return nil, fmt.Errorf("it does not read as JSON: %w", err)
	}

	for index, key := range p.keys {
		node, ok := have.(map[string]any)
		if !ok {
			return nil, errNotAList
		}

		next, found := node[key]
		if !found {
			return add(&tree, p.keys[:index+1], nest(p.keys[index+1:], want))
		}

		have = next
	}

	if reflect.DeepEqual(have, want) {
		return nil, nil
	}

	return nil, errOther
}

func nest(keys []string, value any) any {
	for _, key := range slices.Backward(keys) {
		value = map[string]any{key: value}
	}

	return value
}

func add(tree *hujson.Value, keys []string, value any) ([]byte, error) {
	patch, err := json.Marshal([]map[string]any{
		{"op": "add", "path": "/" + strings.Join(keys, "/"), "value": value},
	})
	if err == nil {
		err = tree.Patch(patch)
	}

	if err != nil {
		return nil, fmt.Errorf("add the setting: %w", err)
	}

	return tree.Pack(), nil
}
