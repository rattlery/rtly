package mcp_test

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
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
	if err != nil || len(tools.Tools) != len(file.Local) || len(file.Local) != 15 {
		t.Fatalf("%d tools, %d definitions, err %v", len(tools.Tools), len(file.Local), err)
	}

	got := map[string]map[string]any{}

	for _, tool := range tools.Tools {
		out, err := json.Marshal(tool)
		if err != nil {
			t.Fatal(err)
		}

		var one map[string]any

		err = json.Unmarshal(out, &one)
		if err != nil {
			t.Fatal(err)
		}

		got[tool.Name] = one
	}

	for _, want := range file.Local {
		name, _ := want["name"].(string)
		if !reflect.DeepEqual(got[name], want) {
			t.Errorf("%s:\n got %v\nwant %v", name, got[name], want)
		}
	}
}

func TestEveryOldNameStillCalls(t *testing.T) {
	t.Parallel()

	const dir, pkg = "p", jsonPkg

	for _, each := range []struct {
		args      map[string]any
		tool, ran string
	}{
		{map[string]any{nameKey: pkg, "from": v100, "to": "1.1.0", "dir": dir}, "diff", ".|diff " + pkg + " 1.0.0 1.1.0"},
		{map[string]any{"dir": dir}, "list", "p|list"},
		{map[string]any{"dir": dir}, "tree", "p|tree"},
		{map[string]any{nameKey: pkg, "dir": dir}, "why", "p|why " + pkg},
		{map[string]any{nameKey: pkg, "dir": dir}, "audit", "p|audit " + pkg + ";p|outdated " + pkg},
		{map[string]any{"dir": dir}, "outdated", "p|audit;p|outdated"},
		{map[string]any{namesKey: []string{"a/b"}, "dir": dir, "dry_run": true}, addName, "p|add a/b --dry-run"},
		{map[string]any{nameKey: pkg, "dir": dir}, removeName, "p|remove " + pkg},
		{map[string]any{nameKey: pkg, "dir": dir}, "update", "p|update " + pkg},
		{map[string]any{"dir": dir}, "update", "p|update"},
		{map[string]any{"dir": dir}, "lock", "p|lock"},
		{map[string]any{"dir": dir}, "fetch", "p|fetch"},
		{map[string]any{"dir": dir}, "verify", "p|verify"},
		{map[string]any{"publish": true}, "doctor", ".|doctor --publish"},
		{map[string]any{"keywords": "a,b", "ci": true, "dir": dir}, "init", "p|init --keywords a,b --ci"},
		{map[string]any{"ci": true, "update_ci": true}, "init", ".|init --update-ci"},
		{map[string]any{"dir": dir}, "claims", "p|claims --json"},
		{map[string]any{"dir": dir}, "publish", "p|publish --dry-run --json"},
		{map[string]any{"names": []string{"a/b", "c/d"}}, "remove_dependencies", ".|remove a/b c/d"},
		{map[string]any{"names": []string{"a/b", "c/d"}}, "update_dependencies", ".|update a/b c/d"},
		{map[string]any{nameKey: pkg, "tree": true}, "list_dependencies", ".|why " + pkg},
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
		"search": {queryKey: jsonWord}, "info": {nameKey: jsonPkg}, "inspect": {"spec": jsonPkg},
	} {
		out, bad := call(t, start(t, newServer(site, nil)), tool, args)
		if bad || !strings.HasPrefix(out, marked) {
			t.Errorf("%s = %v %q", tool, bad, out)
		}
	}
}
