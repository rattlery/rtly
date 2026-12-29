package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/progress"
)

type twoHosts struct {
	project stdProject
	asked   []string
}

// hostsFor puts a files host and a mirror behind the project. Only std requests reach files.
func hostsFor(t *testing.T, files http.HandlerFunc, mirrored []byte) *twoHosts {
	t.Helper()

	out := &twoHosts{project: projectWithStd(t), asked: nil}
	inner := out.project.served.Server.Config.Handler
	first := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if strings.HasPrefix(req.URL.Path, "/std/") {
			files(resp, req)

			return
		}

		inner.ServeHTTP(resp, req)
	}))
	second := httptest.NewServer(
		http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
			if !strings.HasPrefix(req.URL.Path, "/std/") {
				http.NotFound(resp, req)

				return
			}

			out.asked = append(out.asked, req.Header.Get("Range"))
			http.ServeContent(resp, req, "std", time.Time{}, strings.NewReader(string(mirrored)))
		}),
	)

	t.Cleanup(first.Close)
	t.Cleanup(second.Close)
	t.Setenv("RTLY_FILES", first.URL)
	t.Setenv("RTLY_MIRROR", second.URL)

	return out
}

func failing(status int) http.HandlerFunc {
	return func(resp http.ResponseWriter, _ *http.Request) { resp.WriteHeader(status) }
}

func TestStdComesFromTheMirror(t *testing.T) { //nolint:paralleltest // t.Chdir
	for name, status := range map[string]int{ //nolint:paralleltest // t.Chdir
		"down": http.StatusInternalServerError, "barred": http.StatusForbidden,
		"lacking": http.StatusNotFound,
	} {
		t.Run(name, func(t *testing.T) {
			hosts := hostsFor(t, failing(status), packedProof(t))

			err := hosts.project.std(t)
			if err != nil {
				t.Fatal(err, hosts.project.got.errs)
			}

			assertStdUsed(t, &hosts.project)
		})
	}
}

func TestACutStdDownloadGoesOnFromTheMirror(t *testing.T) { //nolint:paralleltest // t.Chdir
	body := packedProof(t)
	hosts := hostsFor(t, func(resp http.ResponseWriter, _ *http.Request) {
		resp.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = resp.Write(body[:len(body)/2])        //nolint:errcheck // a test
		_ = http.NewResponseController(resp).Flush() //nolint:errcheck // a test

		panic(http.ErrAbortHandler)
	}, body)

	err := hosts.project.std(t)
	if err != nil {
		t.Fatal(err, hosts.project.got.errs)
	}

	assertStdUsed(t, &hosts.project)

	want := "bytes=" + strconv.Itoa(len(body)/2) + "-"
	if len(hosts.asked) != 1 || hosts.asked[0] != want {
		t.Fatal(hosts.asked, want)
	}
}

func TestAWrongStdFromTheMirrorIsNotUsed(t *testing.T) { //nolint:paralleltest // t.Chdir
	wrong := packedProof(t)
	wrong[len(wrong)-1] ^= 1
	hosts := hostsFor(t, failing(http.StatusInternalServerError), wrong)

	err := hosts.project.std(t)
	if code := finish(cmdToolchain, err, exitRefused); code != exitVerify || usesStd(".") {
		t.Fatal(code, err)
	}
}

func TestStdLackingOnBothHostsIsProvedHere(t *testing.T) {
	hosts := hostsFor(t, failing(http.StatusNotFound), nil)
	missing := httptest.NewServer(http.NotFoundHandler())

	t.Cleanup(missing.Close)
	t.Setenv("RTLY_MIRROR", missing.URL)

	err := hosts.project.std(t)
	if err != nil || !strings.Contains(hosts.project.got.out.String(), noStd) {
		t.Fatal(err, hosts.project.got.out)
	}
}

func TestStdSaysHowFarItIsWithoutATerminal(t *testing.T) { //nolint:paralleltest // t.Chdir
	was := progress.Every
	progress.Every = 0

	t.Cleanup(func() { progress.Every = was })

	for name, quiet := range map[string]bool{"plain": false, "quiet": true} { //nolint:paralleltest // t.Chdir
		t.Run(name, func(t *testing.T) {
			project := projectWithStd(t)
			project.got.deps.progress = nil
			ctx := project.got.ctx()

			if quiet {
				ctx = context.WithValue(ctx, quietKey{}, true)
			}

			project.got.errs.Reset()

			err := toolchainCmd(ctx, project.got.deps, []string{wordStd})
			if err != nil {
				t.Fatal(err)
			}

			said := project.got.errs.String()
			if quiet {
				if strings.Contains(said, "standard library") {
					t.Fatal(said)
				}

				return
			}

			has(t, said, "Downloading the standard library: ")
			has(t, said, "%\n")
			has(t, said, "Downloaded the standard library, now unpacking it.\n")

			if strings.ContainsAny(said, "\r\x1b") {
				t.Fatalf("%q", said)
			}
		})
	}
}
