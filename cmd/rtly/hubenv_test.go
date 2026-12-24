package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	fooBar    = "github.com/foo/bar"
	fooBarOne = "github.com/foo/bar@1.0.0"
)

func TestHubEnvChecked(t *testing.T) {
	for _, bad := range []string{"rattlery.dev", "not a url", "http://example.com", "ftp://x.y"} {
		t.Setenv("RTLY_HUB", bad)
		t.Chdir(t.TempDir())

		for _, args := range [][]string{{cmdAdd, fooBar}, {cmdDoctor}} {
			code, _, errText := runCLI(t, args...)
			if code != exitUsage || !strings.Contains(errText, "RTLY_HUB must be an https://") {
				t.Errorf("%q %v: code %d, err %q", bad, args, code, errText)
			}
		}
	}

	t.Setenv("RTLY_HUB", "http://example.com")

	code, _, _ := runCLI(t, "version")
	if code != exitOK {
		t.Errorf("version code %d", code)
	}
}

func TestWrongHostHTML(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")

		_, err := io.WriteString(w, "<html></html>")
		if err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()

	t.Setenv("RTLY_HUB", srv.URL)
	t.Setenv("GITHUB_ACTIONS", "")
	t.Chdir(t.TempDir())

	for _, args := range [][]string{{cmdAdd, fooBar}, {cmdYank, fooBarOne}} {
		_, _, errText := runCLI(t, args...)
		if !strings.Contains(errText, "127.0.0.1:") ||
			!strings.Contains(errText, "is not a Rattlery hub") {
			t.Errorf("%v: %q", args, errText)
		}
	}
}
