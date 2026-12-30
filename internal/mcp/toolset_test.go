package mcp_test

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestListedToolsAreTheDefinitions(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile("testdata/tools.json")
	if err != nil {
		t.Fatal(err)
	}

	var file struct {
		Local []map[string]any `json:"local"`
	}

	err = json.Unmarshal(raw, &file)
	if err != nil {
		t.Fatal(err)
	}

	session := start(t, newServer("http://127.0.0.1:1", nil))

	tools, err := session.ListTools(t.Context(), nil)
	if err != nil || len(tools.Tools) != len(file.Local) || len(file.Local) != 24 {
		t.Fatalf("%d tools, %d definitions, err %v", len(tools.Tools), len(file.Local), err)
	}

	got := map[string]map[string]any{}

	for _, tool := range tools.Tools {
		got[tool.Name] = wireForm(t, tool)
	}

	for _, want := range file.Local {
		name := fmt.Sprint(want["name"])
		if !reflect.DeepEqual(got[name], want) {
			t.Errorf("%s:\n got %v\nwant %v", name, got[name], want)
		}
	}
}

func wireForm(t *testing.T, tool *sdk.Tool) map[string]any {
	t.Helper()

	out, err := json.Marshal(tool)
	if err != nil {
		t.Fatal(err)
	}

	var one map[string]any

	err = json.Unmarshal(out, &one)
	if err != nil {
		t.Fatal(err)
	}

	return one
}

func TestEveryOldNameStillCalls(t *testing.T) {
	t.Parallel()

	const dir, pkg = "p", jsonPkg

	for _, each := range []struct {
		args      map[string]any
		tool, ran string
	}{
		{map[string]any{nameKey: pkg, fromKey: v100, "to": "1.1.0", dirKey: dir}, "diff", ".|diff " + pkg + " 1.0.0 1.1.0"},
		{map[string]any{dirKey: dir}, "list", "p|list"},
		{map[string]any{dirKey: dir}, treeName, "p|tree"},
		{map[string]any{nameKey: pkg, dirKey: dir}, "why", "p|why " + pkg},
		{map[string]any{nameKey: pkg, dirKey: dir}, auditName, "p|audit " + pkg + ";p|outdated " + pkg},
		{map[string]any{dirKey: dir}, outdatedName, "p|audit;p|outdated"},
		{map[string]any{namesKey: []string{pairName}, dirKey: dir, dryKey: true}, addName, "p|add a/b --dry-run"},
		{map[string]any{nameKey: pkg, dirKey: dir}, removeName, "p|remove " + pkg},
		{map[string]any{nameKey: pkg, dirKey: dir}, updateName, "p|update " + pkg},
		{map[string]any{dirKey: dir}, updateName, "p|update"},
		{map[string]any{dirKey: dir}, "lock", "p|lock"},
		{map[string]any{dirKey: dir}, "fetch", "p|fetch"},
		{map[string]any{dirKey: dir}, "verify", "p|verify"},
		{map[string]any{publishName: true}, "doctor", ".|doctor --publish"},
		{map[string]any{"keywords": "a,b", "ci": true, dirKey: dir}, "init", "p|init --keywords a,b --ci"},
		{map[string]any{"ci": true, "update_ci": true}, "init", ".|init --update-ci"},
		{map[string]any{dirKey: dir}, "claims", "p|claims --json"},
		{map[string]any{dirKey: dir}, publishName, "p|publish --dry-run --json"},
		{map[string]any{"names": []string{pairName, otherPair}}, removeTool, ".|remove a/b c/d"},
		{map[string]any{"names": []string{pairName, otherPair}}, "update_dependencies", ".|update a/b c/d"},
		{map[string]any{nameKey: pkg, treeName: true}, "list_dependencies", ".|why " + pkg},
	} {
		backend := &fakeBackend{ran: nil, code: 0}
		session := start(t, newServer("http://127.0.0.1:1", backend))

		out, bad := call(t, session, each.tool, each.args)
		if bad || strings.Join(backend.ran, ";") != each.ran {
			t.Errorf("%s = %v %q, ran %q", each.tool, bad, out, backend.ran)
		}
	}

	hub := hostedHub(t)
	for _, tool := range []string{contracts, readmeTool} {
		out, bad := call(t, start(t, newServer(hub, nil)), tool, map[string]any{nameKey: jsonPkg})
		if bad || !strings.HasPrefix(out, tool+"|"+jsonPkg) {
			t.Errorf("%s = %v %q", tool, bad, out)
		}
	}

	site := hubServer(t).URL
	for tool, args := range map[string]map[string]any{
		"search": {queryKey: jsonWord}, "info": {nameKey: jsonPkg}, "inspect": {specKey: jsonPkg},
	} {
		out, bad := call(t, start(t, newServer(site, nil)), tool, args)
		if bad || !strings.HasPrefix(out, marked) {
			t.Errorf("%s = %v %q", tool, bad, out)
		}
	}
}
