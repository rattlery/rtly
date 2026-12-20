package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestExitCodePerFailureClass(t *testing.T) { //nolint:paralleltest // env
	classes := []struct {
		name   string
		status int
		html   bool
		want   int
	}{
		{"not a hub", http.StatusOK, true, exitNetwork},
		{"hub problem", http.StatusInternalServerError, false, exitNetwork},
		{"busy", http.StatusTooManyRequests, false, exitRefused},
		{"not found", http.StatusNotFound, false, exitRefused},
	}

	commands := [][]string{{cmdAdd, "foo/bar"}, {cmdYank, "foo/bar@1.0.0"}, {cmdLogin}}

	for _, class := range classes {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if class.html {
				w.Header().Set("Content-Type", "text/html")
			}

			w.WriteHeader(class.status)
		}))

		tokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, err := w.Write([]byte(`{"value":"jwt"}`))
			if err != nil {
				t.Error(err)
			}
		}))

		t.Setenv("RTLY_HUB", srv.URL)
		t.Setenv("GITHUB_ACTIONS", "true")
		t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", tokens.URL)
		t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "req")
		t.Chdir(t.TempDir())

		for _, args := range commands {
			code, _, errText := runCLI(t, args...)
			if code != class.want {
				t.Errorf(
					"%s: %v exit %d, want %d (%q)",
					class.name,
					args,
					code,
					class.want,
					errText,
				)
			}
		}

		srv.Close()
		tokens.Close()
	}
}
