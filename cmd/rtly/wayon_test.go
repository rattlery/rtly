package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOutsideDependencyIsWarnedWithTheWayOn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v0/packages/github.com/chalfel/coil" {
			resp.WriteHeader(http.StatusNotFound)

			return
		}

		_, _ = resp.Write([]byte("{}")) //nolint:errcheck // a test reply
	}))
	defer srv.Close()

	dryProject(t)
	t.Setenv("RTLY_HUB", srv.URL)
	put(t, "MODULE.bazel", "module(name = \"fang\")\ngit_override(\n    module_name = \"coil\",\n"+
		"    remote = \"https://github.com/chalfel/coil.git\",\n)\n")
	put(t, "BUILD.bazel", "load(\"@rattle//bazel:rules.bzl\", \"rattle_library\")\n\n"+
		"rattle_library(\n    name = \"fang\",\n    deps = [\"@coil\"],\n)\n")
	put(t, "src/lib.rs", "fn f() {}\n")
	put(t, "rattlery.json", manifestText(t, anyName, anyVersion))

	_, out, errOut := runCLI(t, cmdPublish, flagDryRun)
	if !strings.Contains(out, "which is outside the archive") ||
		!strings.Contains(out, "rtly add github.com/chalfel/coil") {
		t.Fatalf("out %q, err %q", out, errOut)
	}
}

func TestSearchIgnoresHubFieldsNamedLikeOurOwn(t *testing.T) {
	row := `{"total":1,"packages":[{"owner":"a","name":"b","latest":"1.0.0","tier":"proved",` +
		`"recheck":{"status":"rechecked"},"proof":{"n":1},"trust":{"n":1}}]}`

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v0/search" {
			resp.WriteHeader(http.StatusNotFound)

			return
		}

		_, _ = resp.Write([]byte(row)) //nolint:errcheck // a test reply
	}))
	defer srv.Close()

	t.Setenv("RTLY_HUB", srv.URL)

	code, out, errOut := runCLI(t, "search", "b")
	if code != exitOK || !strings.Contains(out, "a/b") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
}
