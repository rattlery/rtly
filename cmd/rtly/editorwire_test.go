package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// recorded is what the VS Code extension reads. A key ending in "?" may be missing, a list
// marked "empty" may have no entries and a text starting with "=" is that value.
type recorded struct {
	Types    map[string]any `json:"types"`
	Answers  map[string]any `json:"answers"`
	Commands []any          `json:"commands"`
}

// misses is where the value differs from the shape, or nothing.
func (r *recorded) misses(path string, shape, value any) []string {
	switch want := shape.(type) {
	case string:
		return r.named(path, want, value)
	case []any:
		list, ok := value.([]any)
		if !ok || (len(list) == 0 && len(want) == 1) {
			return []string{fmt.Sprintf("%s: %v is no list with entries", path, value)}
		}

		var out []string
		for index, one := range list {
			out = append(out, r.misses(fmt.Sprintf("%s[%d]", path, index), want[0], one)...)
		}

		return out
	case map[string]any:
		if choices, ok := want["$either"].([]any); ok {
			return r.either(path, choices, value)
		}

		return r.object(path, want, value)
	}

	return []string{path + ": the recording is wrong"}
}

func (r *recorded) named(path, want string, value any) []string {
	if shape, ok := r.Types[want]; ok {
		return r.misses(path, shape, value)
	}

	literal, exact := strings.CutPrefix(want, "=")
	kinds := map[string]reflect.Kind{
		"string": reflect.String, "number": reflect.Float64, "boolean": reflect.Bool,
	}

	switch {
	case want == "any":
		return nil
	case exact && fmt.Sprint(value) == literal:
		return nil
	case !exact && value != nil && reflect.TypeOf(value).Kind() == kinds[want]:
		return nil
	}

	return []string{fmt.Sprintf("%s: %v is not %s", path, value, want)}
}

func (r *recorded) either(path string, choices []any, value any) []string {
	var out []string

	for _, shape := range choices {
		missed := r.misses(path, shape, value)
		if len(missed) == 0 {
			return nil
		}

		out = append(out, missed...)
	}

	return out
}

func (r *recorded) object(path string, want map[string]any, value any) []string {
	got, ok := value.(map[string]any)
	if !ok {
		return []string{fmt.Sprintf("%s: %v is no object", path, value)}
	}

	var out []string

	known := map[string]bool{}

	for key, shape := range want {
		name, optional := strings.CutSuffix(key, "?")
		known[name] = true

		one, there := got[name]
		if there {
			out = append(out, r.misses(path+"."+name, shape, one)...)
		} else if !optional {
			out = append(out, path+"."+name+" is missing")
		}
	}

	for name := range got {
		if !known[name] {
			out = append(out, path+"."+name+" is not one the extension reads")
		}
	}

	return out
}

type wire struct {
	editor *session
	want   *recorded
	asked  map[string]bool
}

func (w *wire) ask(name, method string, params any) {
	w.editor.t.Helper()

	id := w.editor.ask(method, params)
	message := w.editor.until(func(one map[string]any) bool {
		return one["method"] == nil && one["id"] == float64(id)
	})
	delete(message, "id")
	delete(message, "jsonrpc")

	w.asked[name] = true

	missed := w.want.misses(name, w.want.Answers[name], message)
	if len(missed) != 0 {
		body, err := json.Marshal(message)
		w.editor.t.Error(strings.Join(missed, "\n"), "\n", string(body), err)
	}
}

func (w *wire) view(name, uri string, params map[string]any) {
	w.editor.t.Helper()

	params["uri"] = uri
	w.ask(name, "rattlery/view", params)
}

func (w *wire) command(name, folder string, args map[string]any) {
	w.editor.t.Helper()

	if folder != "" {
		args["folder"] = folder
	}

	w.ask(name, "workspace/executeCommand", map[string]any{
		commandKey: name, argumentsKey: []any{args},
	})
}

func readRecorded(t *testing.T) *recorded {
	t.Helper()

	body, err := os.ReadFile(filepath.Join("testdata", "editorwire.json"))
	if err != nil {
		t.Fatal(err)
	}

	want := new(recorded)

	err = json.Unmarshal(body, want)
	if err != nil {
		t.Fatal(err)
	}

	return want
}

type offered struct {
	Commands []any `json:"commands"`
}

type abilities struct {
	ExecuteCommandProvider offered `json:"executeCommandProvider"`
}

type initialized struct {
	Capabilities abilities `json:"capabilities"`
}

func offeredCommands(t *testing.T, said any) []any {
	t.Helper()

	body, err := json.Marshal(said)
	if err != nil {
		t.Fatal(err)
	}

	var reply initialized

	err = json.Unmarshal(body, &reply)
	if err != nil {
		t.Fatal(err)
	}

	return reply.Capabilities.ExecuteCommandProvider.Commands
}

const holedSource = "use acme__lib::{sure};\n\nfn halve(n: u32) -> u32\n    ensures { result <= n }\n" +
	"{\n    unimplemented!(\"\")\n}\n\nfn main() {\n    sure(1);\n}\n"

//nolint:paralleltest // t.Chdir
func TestTheServerAnswersInTheShapesTheExtensionReads(t *testing.T) {
	want := readRecorded(t)
	manifest := "dependencies = [\"" + libName + "@^1.0\"]\n"
	dir := editorProject(t, editorHub(t), manifest)
	writeFile(t, "main.rt", holedSource)
	writeFile(t, "BUILD.bazel", "rattle_test(name = \"halves\", srcs = [\"main.rt\"])\n")

	var said any

	editor := startSessionWith(t, map[string]any{
		"rootUri":               fileOf(dir),
		"initializationOptions": map[string]any{"trusted": true},
	}, &said)
	if got := offeredCommands(t, said); !reflect.DeepEqual(got, want.Commands) {
		t.Error("commands offered:", got)
	}

	asking := &wire{editor: editor, want: want, asked: map[string]bool{}}
	uri := editor.open(filepath.Join(dir, "main.rt"), holedSource)

	asking.requests(uri)
	asking.contracts(editor.open(filepath.Join(dir, "low.rt"), askedSource))
	asking.packageCommands(fileOf(dir))
	asking.projectCommands(fileOf(dir))
	asking.view("view project after", uri, map[string]any{"id": "project"})
	asking.view("view publish after", uri, map[string]any{"id": cmdPublish})
	asking.view("view packages after", uri, map[string]any{"id": packagesKey})

	for name := range want.Answers {
		if !asking.asked[name] {
			t.Error("never asked:", name)
		}
	}
}

const askedSource = "fn low(a: u32, b: u32) -> u32\n    ensures { result ≤ a }\n" +
	"{ if a < b { a } else { b } }\n"

func (w *wire) contracts(uri string) {
	w.editor.t.Helper()
	w.command(
		"rattlery.server.contractGaps",
		"",
		map[string]any{uriKey: uri, keyName: "low", "draw": true},
	)
	w.command("rattlery.server.tryContract", "", map[string]any{
		uriKey: uri, keyName: "low", "inputs": []string{"7", "2"}, "draw": true,
	})
}

const queryArg = "query"

func (w *wire) requests(uri string) {
	w.editor.t.Helper()

	for _, method := range []string{
		"rattlery/holes", "rattlery/symbols", "rattlery/tests", "rattlery/runTests",
	} {
		w.ask(method, method, map[string]any{uriKey: uri})
	}

	for _, id := range []string{
		"project", cmdPublish, "modules", "goals", packagesKey, "page", toolContracts, "promises",
		"record",
	} {
		w.view("view "+id, uri, map[string]any{"id": id})
	}

	w.view("view modules main.rt", uri, map[string]any{"id": "modules", "node": "main.rt"})
	w.view("view marks", uri, map[string]any{"id": "goals", "node": "marks"})
}

func (w *wire) packageCommands(folder string) {
	w.editor.t.Helper()

	other := []string{otherFull}
	for _, one := range []struct {
		args map[string]any
		name string
	}{
		{name: "search", args: map[string]any{queryArg: ownerName}},
		{name: "searchContracts", args: map[string]any{queryArg: "sure"}},
		{name: cmdAdd, args: map[string]any{"packages": other}},
		{name: "update", args: map[string]any{}},
		{name: "why", args: map[string]any{packagesKey: other}},
		{name: "outdated", args: map[string]any{}},
		{name: "audit", args: map[string]any{}},
		{name: "fetch", args: map[string]any{}},
		{name: cmdVerify, args: map[string]any{}},
		{name: cmdRemove, args: map[string]any{"packages": other}},
	} {
		w.command("rattlery.server."+one.name, folder, one.args)
	}
}

// The extension names no folder for the account commands.
func (w *wire) projectCommands(folder string) {
	w.editor.t.Helper()
	w.command("rattlery.server.newProject", folder, map[string]any{"name": "made"})
	w.command("rattlery.server.toolchainPin", folder, map[string]any{cmdVersion: "0.1.1"})

	for _, name := range []string{
		"toolchainInstall", "doctor", "sbom", "vendor", "cacheClean", "dryRun", "ciPreview",
		"ciWrite", "check", "stopCheck",
	} {
		w.command("rattlery.server."+name, folder, map[string]any{})
	}

	w.command("rattlery.server.comparePromises", folder, map[string]any{})

	for _, name := range []string{"anttType", "anttNormalForm"} {
		w.command("rattlery.server."+name, folder, map[string]any{queryArg: "Nat"})
	}

	for _, name := range []string{"conditions", "login", "loginOpen", "logout"} {
		w.command("rattlery.server."+name, "", map[string]any{})
	}
}
