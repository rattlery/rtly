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

	code := doctor.Run(context.Background(), &out, "dev", srv.URL)
	if code != 0 || !strings.Contains(out.String(), "note      publishing needs ") {
		t.Fatalf("exit %d: %s", code, out.String())
	}
}

func TestRunReportsAndExitsZero(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	var out bytes.Buffer

	code := doctor.Run(context.Background(), &out, "dev", srv.URL)
	if code != 0 && code != 5 {
		t.Fatalf("exit %d: %s", code, out.String())
	}

	for _, want := range []string{"rtly      dev", "antt", "system", "publish", "answers"} {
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

	code := doctor.Run(context.Background(), &out, "dev", url)
	if code != 4 {
		t.Fatalf("exit %d", code)
	}
}

func TestRunNamesTheStatusWhenHubAnswers(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	var out bytes.Buffer

	code := doctor.Run(context.Background(), &out, "dev", srv.URL)
	if code != 4 || !strings.Contains(out.String(), "answered 404") ||
		strings.Contains(out.String(), "no answer") {
		t.Fatalf("exit %d: %s", code, out.String())
	}
}
