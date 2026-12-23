package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/lock"
)

const searchPath = "/v0/search"

func TestShorthandVersionsAreReadAndSaid(t *testing.T) {
	t.Parallel()

	var out strings.Builder

	got := readShorthand(&out, []string{"a/b@latest", "a/c@0.3", "a/d@1.2.0", "a/e"})
	if strings.Join(got, " ") != "a/b a/c@^0.3 a/d@1.2.0 a/e" ||
		!strings.Contains(out.String(), "Reading @0.3 as ^0.3.") {
		t.Errorf("%v %q", got, out.String())
	}
}

func TestOtherToolsCommandsGetTheRtlyWord(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]string{
		"show": "rtly info", "uninstall": "rtly remove", "rm": "rtly remove",
		"upgrade": "rtly update", "sync": "rtly fetch", "test": "antt",
	} {
		if got := unknownMessage(name); !strings.Contains(got, want) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestJSONFailuresPrintAnErrorObject(t *testing.T) {
	t.Setenv("RTLY_HUB", "http://127.0.0.1:1")
	t.Chdir(t.TempDir())

	for _, args := range [][]string{
		{cmdInfo, fooBar, flagJSON},
		{cmdSearch, "x", flagJSON},
		{cmdOutdated, flagJSON},
		{cmdDiff, fooBar, ver100, ver110, flagJSON},
		{cmdWhy, fooBar, flagJSON},
	} {
		code, out, _ := runCLI(t, args...)

		var reply map[string]map[string]any

		err := json.Unmarshal([]byte(out), &reply)
		if err != nil || code == exitOK || reply["error"]["exit"] != float64(code) {
			t.Errorf("%v: code %d, out %q, %v", args, code, out, err)
		}
	}
}

func TestSearchLimitReadsFurtherPages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if req.URL.Path != searchPath {
			http.NotFound(resp, req)

			return
		}

		name := "one"
		if req.URL.Query().Get("page") == "2" {
			name = "two"
		}

		writeBody(t, resp, `{"packages":[{"owner":"acme","name":"`+name+`"}],"total":3}`)
	}))
	defer srv.Close()

	t.Setenv("RTLY_HUB", srv.URL)
	t.Chdir(t.TempDir())

	code, out, errText := runCLI(t, cmdSearch, "x", flagLimit, "2")
	if code != exitOK || !strings.Contains(out, "acme/two") ||
		!strings.Contains(out, "Showing 2 of 3 matches. Add --limit 3") {
		t.Errorf("code %d, out %q, err %q", code, out, errText)
	}
}

func TestMissingNameListsCloseOnes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v0/publishers/github.com/acme" {
			http.NotFound(resp, req)

			return
		}

		writeBody(t, resp, `{"packages":[{"name":"json"},{"name":"postgres"}]}`)
	}))
	defer srv.Close()

	t.Setenv("RTLY_HUB", srv.URL)
	t.Chdir(t.TempDir())

	code, _, errText := runCLI(t, cmdAdd, "acme/jsno")
	if code != exitRefused || !strings.Contains(errText, "Close names: github.com/acme/json") ||
		strings.Contains(errText, "postgres") {
		t.Errorf("code %d, err %q", code, errText)
	}
}

//nolint:paralleltest // updateFixture changes the folder
func TestRemoveTakesSeveralAndChangesNothingOnAWrongOne(t *testing.T) {
	updateFixture(t, 0, provedClaims)

	code, _, _ := runCLI(t, cmdRemove, libName, "acme/none")
	file, err := lock.Read(".")

	if code != exitRefused || err != nil || len(file.Packages) != 1 {
		t.Fatalf("%d %v %v", code, file.Packages, err)
	}

	code, out, errText := runCLI(t, cmdRemove, libName, libName)
	if code != exitOK || !strings.Contains(out, "Removed github.com/acme/lib") {
		t.Fatalf("%d %q %q", code, out, errText)
	}
}

func writeBody(t *testing.T, resp http.ResponseWriter, body string) {
	t.Helper()

	_, err := io.WriteString(resp, body)
	if err != nil {
		t.Error(err)
	}
}
