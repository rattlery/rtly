package doctor_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/doctor"
)

func TestRunNotesThatPublishingIsImpossibleAndExitsZero(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	srv := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	var out bytes.Buffer

	code := doctor.Run(
		context.Background(),
		&out,
		"dev",
		doctor.Hosts{Hub: srv.URL, Files: srv.URL, Mirror: ""},
	)
	if code != 0 || !strings.Contains(out.String(), "note      publishing needs ") {
		t.Fatalf("exit %d: %s", code, out.String())
	}

	const needs = ": build, run and publish need x86-64 Linux"
	if strings.Contains(out.String(), needs) == doctor.CanPublish() {
		t.Fatal(out.String())
	}
}

func TestRunReportsAndExitsZero(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	var out bytes.Buffer

	code := doctor.Run(
		context.Background(),
		&out,
		"dev",
		doctor.Hosts{Hub: srv.URL, Files: srv.URL, Mirror: ""},
	)
	if code != 0 && code != 5 {
		t.Fatalf("exit %d: %s", code, out.String())
	}

	for _, want := range []string{"OK    rtly      dev", "antt", "system", "publish", "answers"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in %s", want, out.String())
		}
	}
}

func TestRunExitsFourWhenHubIsDown(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()

	var out bytes.Buffer

	code := doctor.Run(
		context.Background(),
		&out,
		"dev",
		doctor.Hosts{Hub: url, Files: url, Mirror: ""},
	)
	if code != 4 {
		t.Fatalf("exit %d", code)
	}
}

func TestRunNamesTheStatusWhenHubAnswers(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	var out bytes.Buffer

	code := doctor.Run(
		context.Background(),
		&out,
		"dev",
		doctor.Hosts{Hub: srv.URL, Files: srv.URL, Mirror: ""},
	)
	if code != 4 || !strings.Contains(out.String(), "is not a Rattlery hub") ||
		strings.Contains(out.String(), "no answer") {
		t.Fatalf("exit %d: %s", code, out.String())
	}
}

func doctorHub(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	var out bytes.Buffer

	code := doctor.Run(
		context.Background(),
		&out,
		"dev",
		doctor.Hosts{Hub: srv.URL, Files: srv.URL, Mirror: ""},
	)
	if code != 4 {
		t.Fatalf("exit %d: %s", code, out.String())
	}

	return out.String()
}

func TestRunWordsAnAnsweringButWrongHubLikeAdd(t *testing.T) {
	t.Parallel()

	got := doctorHub(
		t,
		func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) },
	)
	if !strings.Contains(got, "FAIL  hub       127.0.0.1:") ||
		!strings.Contains(got, "is not a Rattlery hub") ||
		strings.Contains(got, "cannot reach") {
		t.Errorf("404: %s", got)
	}

	got = doctorHub(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")

		_, err := w.Write([]byte("<html></html>"))
		if err != nil {
			t.Error(err)
		}
	})
	if !strings.Contains(got, "is not a Rattlery hub") {
		t.Errorf("html: %s", got)
	}

	got = doctorHub(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	if !strings.Contains(got, "the hub had a problem (500)") {
		t.Errorf("500: %s", got)
	}
}

func TestRunSaysAMirrorRefuses(t *testing.T) {
	t.Parallel()

	api := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer api.Close()

	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer mirror.Close()

	var out bytes.Buffer

	doctor.Run(context.Background(), &out, "dev",
		doctor.Hosts{Hub: api.URL, Files: api.URL, Mirror: mirror.URL})

	if !strings.Contains(out.String(), "refuses the request (403)") {
		t.Error(out.String())
	}
}

func TestRunMarksEveryLine(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	var out bytes.Buffer

	doctor.Run(
		context.Background(),
		&out,
		"dev",
		doctor.Hosts{Hub: srv.URL, Files: srv.URL, Mirror: ""},
	)

	for line := range strings.SplitSeq(strings.TrimSpace(out.String()), "\n") {
		if !strings.HasPrefix(line, "OK    ") && !strings.HasPrefix(line, "INFO  ") &&
			!strings.HasPrefix(line, "FAIL  ") {
			t.Errorf("line without a mark: %q", line)
		}
	}

	if !strings.Contains(out.String(), "INFO  antt      not on PATH") {
		t.Errorf("antt line: %s", out.String())
	}
}

//nolint:paralleltest // another test's Server.Close drops the shared transport's connections
func TestRunProbesTheFilesHost(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer api.Close()

	files := httptest.NewServer(http.NotFoundHandler())
	url := files.URL
	files.Close()

	var out bytes.Buffer

	hosts := doctor.Hosts{Hub: api.URL, Files: url, Mirror: ""}

	code := doctor.Run(context.Background(), &out, "dev", hosts)
	if code != 4 || !strings.Contains(out.String(), "FAIL  files     127.0.0.1:") {
		t.Fatalf("exit %d: %s", code, out.String())
	}

	out.Reset()

	hosts.Mirror = api.URL

	code = doctor.Run(context.Background(), &out, "dev", hosts)
	if code != 0 || !strings.Contains(out.String(), "WARN  files     127.0.0.1:") ||
		!strings.Contains(out.String(), "OK    mirror    127.0.0.1:") {
		t.Fatalf("exit %d: %s", code, out.String())
	}
}
