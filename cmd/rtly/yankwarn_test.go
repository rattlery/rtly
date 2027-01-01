package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
)

func yankAll(t *testing.T, behind string) {
	t.Helper()

	target, err := url.Parse(behind)
	if err != nil {
		t.Fatal(err)
	}

	proxy := httputil.NewSingleHostReverseProxy(target) //nolint:gosec // a test hub on this machine
	proxy.ModifyResponse = func(resp *http.Response) error {
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return err //nolint:wrapcheck // the proxy's own error
		}

		body = bytes.ReplaceAll(body, []byte(`"yanked":false`), []byte(`"yanked":true`))
		resp.Body = io.NopCloser(bytes.NewReader(body))
		resp.ContentLength = int64(len(body))
		resp.Header.Set("Content-Length", strconv.Itoa(len(body)))

		return nil
	}

	front := httptest.NewServer(proxy)
	t.Cleanup(front.Close)
	t.Setenv("RTLY_HUB", front.URL)
	t.Setenv("RTLY_FILES", front.URL)
}

//nolint:paralleltest // t.Setenv
func TestAddingAYankedVersionByNameWarnsOnce(t *testing.T) {
	served := oneHub(t)
	yankAll(t, served.Server.URL)
	writeFile(t, "MODULE.bazel", "module(name = \"app\")\n")

	want := "Warning: " + libName + " " + ver100 + " is yanked"

	for range 2 {
		code, out, errText := runCLI(t, cmdAdd, libName+"@"+ver100)
		if code != exitOK || strings.Count(out+errText, want) != 1 {
			t.Fatal(code, out, errText)
		}
	}
}

//nolint:paralleltest // t.Setenv
func TestInstallingAYankedVersionByNameWarnsOnce(t *testing.T) {
	_, ctx := installSetup(t, "rattle_binary(name = \"hello\")\n")
	yankAll(t, os.Getenv("RTLY_HUB"))

	out := rtlyIn(ctx, t, exitOK, cmdInstall, widgets+"@"+ver100)
	if strings.Count(out, " is yanked") != 1 {
		t.Fatal(out)
	}
}
