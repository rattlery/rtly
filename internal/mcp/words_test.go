package mcp_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

type saying struct {
	out  string
	ran  []string
	code int
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (s *saying) Run(_ context.Context, _ string, args []string) (string, int) {
	s.ran = append(s.ran, strings.Join(args, " "))

	return s.out, s.code
}

func TestSearchNamesPackagesInFull(t *testing.T) {
	t.Parallel()

	session := inspecting(t, `{"did_you_mean":"rattlery/json","packages":[`+
		`{"owner":"rattlery","name":"json","downloads":62}]}`)

	out, bad := call(t, session, "search", map[string]any{queryKey: jsonWord})
	for _, want := range []string{
		`"did_you_mean":"github.com/rattlery/json"`, `"owner":"github.com/rattlery"`,
		`"name":"json"`, `"package":"github.com/rattlery/json"`, `"downloads":62`,
	} {
		if bad || !strings.Contains(out, want) {
			t.Errorf("no %s in %q", want, out)
		}
	}
}

func TestEmptySearchSuggestsWhatTheCommandDoes(t *testing.T) {
	t.Parallel()

	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		write(w, `{"did_you_mean":"rattlery/coil","packages":[]}`)
	}))
	t.Cleanup(hub.Close)

	backend := &saying{ran: nil, out: `{"packages":[],"did_you_mean":"github.com/a/toml"}`, code: 0}
	session := start(t, newServer(hub.URL, backend))
	out, _ := call(t, session, "search", map[string]any{queryKey: "tom"})

	if !strings.Contains(out, "github.com/a/toml") || strings.Contains(out, "coil") {
		t.Errorf("search = %q %v", out, backend.ran)
	}
}

func TestAssistantUsesTheCommandLineWords(t *testing.T) {
	t.Parallel()

	out, bad := call(
		t,
		start(t, newServer(fetchtest.Refused, nil)),
		"search",
		map[string]any{queryKey: "x"},
	)
	if !bad || !strings.HasPrefix(out, "cannot reach the hub at ") {
		t.Errorf("search = %q", out)
	}

	missing := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(missing.Close)

	said := "rtly: no such package. Close names: github.com/acme/json\n"
	backend := &saying{ran: nil, out: said, code: 1}

	out, bad = call(t, start(t, newServer(missing.URL, backend)), "info",
		map[string]any{nameKey: "github.com/acme/jsn"})
	if !bad || !strings.Contains(out, "Close names") ||
		backend.ran[0] != "info github.com/acme/jsn" {
		t.Errorf("info = %q %v", out, backend.ran)
	}
}

func TestAddCanOnlyLook(t *testing.T) {
	t.Parallel()

	backend := &saying{ran: nil, out: "ok", code: 0}
	call(t, start(t, newServer("", backend)), addName,
		map[string]any{nameKey: jsonPkg, dryKey: true})

	if len(backend.ran) != 1 || backend.ran[0] != "add "+jsonPkg+" --dry-run" {
		t.Error(backend.ran)
	}
}
