package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/keep"
)

type limitedPublishes struct {
	t             *testing.T
	lifts, issued time.Time
	lock          sync.Mutex
	logins        int
	visibility    string
}

func ciToken(visibility string) string {
	claims := `{"repository_visibility":"` + visibility + `"}`

	return `{"value":"x.` + base64.RawURLEncoding.EncodeToString([]byte(claims)) + `.x"}`
}

func (f *limitedPublishes) ServeHTTP(resp http.ResponseWriter, req *http.Request) {
	f.lock.Lock()
	defer f.lock.Unlock()

	switch req.URL.Path {
	case tokenPath:
		reply(f.t, resp, ciToken(f.visibility))
	case oidcPath:
		f.logins++
		f.issued = hub.Now()

		reply(f.t, resp, fmt.Sprintf(`{"pass":"p%d","login":"bot"}`, f.logins))
	default:
		f.publish(resp, req)
	}
}

func (f *limitedPublishes) publish(resp http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		resp.WriteHeader(http.StatusNotFound)

		return
	}

	_, err := io.Copy(io.Discard, req.Body)
	if err != nil {
		f.t.Error(err)
	}

	stale := f.logins > 0 &&
		(req.Header.Get("Authorization") != fmt.Sprintf("Bearer p%d", f.logins) ||
			hub.Now().Sub(f.issued) > time.Minute)

	switch {
	case hub.Now().Before(f.lifts):
		resp.WriteHeader(http.StatusTooManyRequests)
		reply(f.t, resp, `{"error":"RATE_LIMITED","message":"bot reached the limit of 30 `+
			`publishes and changes an hour, which lifts at `+
			f.lifts.Format("15:04 UTC on 2 January 2006")+`. Write to us if you need more."}`)
	case stale:
		resp.WriteHeader(http.StatusUnauthorized)
	default:
		reply(f.t, resp,
			`{"name":"github.com/a/b","version":"1.0.0","sha256":"ab","index":0}`)
	}
}

// limitedHub refuses publishes until lifts has passed, and takes only a pass under a minute old.
func limitedHub(t *testing.T, lifts time.Duration) (env, *bytes.Buffer) {
	t.Helper()

	return limitedHubOf(t, lifts, "public")
}

func limitedHubOf(t *testing.T, lifts time.Duration, visibility string) (env, *bytes.Buffer) {
	t.Helper()

	fake := &limitedPublishes{
		t:          t,
		visibility: visibility,
		lifts:      hub.Now().Add(lifts).UTC(),
		lock:       sync.Mutex{},
		issued:     time.Time{},
		logins:     0,
	}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", srv.URL+"/token")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "req")

	said := &bytes.Buffer{}
	before := hub.RetryOut
	hub.RetryOut = said

	t.Cleanup(func() { hub.RetryOut = before })

	return env{
		stdin: strings.NewReader(""), stdout: io.Discard, errlog: log.New(io.Discard, "", 0),
		progress: nil, canPublish: false, client: &hub.Client{Base: srv.URL, HTTP: srv.Client()},
	}, said
}

func limitedUpload(ctx context.Context, deps env) error {
	return upload(ctx, deps, &release{
		runner: nil, name: pkgAB, version: ver100, signature: "", folder: "", confirmed: "",
		archive: []byte("a"), claims: []byte("c"), hubWarnings: nil,
		signLocally: false, inCI: false, checked: false,
	})
}

func TestCIWaitsForTheHourlyLimit(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")

	deps, said := limitedHub(t, 6*time.Minute)
	start := hub.Now()

	err := limitedUpload(context.Background(), deps)
	if err != nil {
		t.Fatal(err)
	}

	waited := hub.Now().Sub(start)
	if waited < 6*time.Minute || waited > 8*time.Minute {
		t.Errorf("waited %s", waited)
	}

	for _, want := range []string{"limit of 30", "Waiting until", "still waiting"} {
		if !strings.Contains(said.String(), want) {
			t.Errorf("%q lacks %q", said, want)
		}
	}
}

func TestCIGivesUpOnALimitThatStays(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")

	deps, said := limitedHub(t, 3*time.Hour)
	start := hub.Now()

	err := limitedUpload(context.Background(), deps)
	if err == nil || !strings.Contains(err.Error(), "Try again after ") {
		t.Fatalf("%v", err)
	}

	if waited := hub.Now().Sub(start); waited > hub.LimitBudget {
		t.Errorf("waited %s", waited)
	}

	if !strings.Contains(said.String(), "65 minutes in all") {
		t.Errorf("said %q", said)
	}
}

func TestALaptopDoesNotWaitForTheHourlyLimit(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	deps, said := limitedHub(t, 40*time.Minute)

	err := keep.Default(deps.client.Base).Save(keep.Entry{Pass: "kept", Login: "bot"})
	if err != nil {
		t.Fatal(err)
	}

	start := hub.Now()

	err = limitedUpload(context.Background(), deps)
	if err == nil || !strings.Contains(err.Error(), "Try again after ") ||
		!strings.Contains(err.Error(), "minutes") {
		t.Fatalf("%v", err)
	}

	if waited := hub.Now().Sub(start); waited > hub.RetryBudget {
		t.Errorf("waited %s: %q", waited, said)
	}
}

func TestCtrlCEndsTheWaitForTheLimit(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")

	deps, _ := limitedHub(t, 30*time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	sleeper := hub.Sleep
	hub.Sleep = func(context.Context, time.Duration) bool {
		cancel()

		return false
	}

	t.Cleanup(func() { hub.Sleep = sleeper })

	err := limitedUpload(ctx, deps)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("%v", err)
	}
}

// alwaysLimited refuses every publish, and every login too when logins is set.
func alwaysLimited(t *testing.T, retryAfter, message string, logins bool) (env, *bytes.Buffer) {
	t.Helper()

	deps, said := limitedHub(t, 0)
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		switch {
		case req.URL.Path == tokenPath:
			reply(t, resp, ciToken("public"))
		case req.URL.Path == oidcPath && !logins:
			reply(t, resp, `{"pass":"p","login":"bot"}`)
		case req.URL.Path == oidcPath || req.Method == http.MethodPost:
			resp.Header().Set("Retry-After", retryAfter)
			resp.WriteHeader(http.StatusTooManyRequests)
			reply(t, resp, `{"error":"RATE_LIMITED","message":"`+message+`"}`)
		default:
			resp.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", srv.URL+"/token")

	deps.client = &hub.Client{Base: srv.URL, HTTP: srv.Client()}

	return deps, said
}

func TestAHugeOrRepeatedRetryAfterEnds(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")

	for _, one := range []struct {
		retryAfter string
		logins     bool
	}{{"9223372037", false}, {"600", false}, {"600", true}} {
		deps, _ := alwaysLimited(t, one.retryAfter, "limit", one.logins)
		start := hub.Now()

		err := limitedUpload(context.Background(), deps)
		if waited := hub.Now().Sub(start); err == nil || waited > hub.LimitBudget+time.Minute {
			t.Errorf("%+v: waited %s: %v", one, waited, err)
		}
	}
}

func TestHubTextInTheWaitHoldsNoWorkflowCommand(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")

	deps, said := alwaysLimited(t, "600", `limit\n::error::planted`, false)

	err := limitedUpload(context.Background(), deps)
	if err == nil || strings.Contains(said.String(), "::error::") {
		t.Errorf("%v: %q", err, said)
	}
}

func TestOnlyAPublicRepositoryWaitsUnlessTold(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")

	for _, one := range []struct {
		visibility, setting string
		waits               bool
	}{{"private", "", false}, {"private", "1", true}, {"public", "0", false}} {
		t.Setenv("RTLY_WAIT_FOR_LIMIT", one.setting)

		deps, said := limitedHubOf(t, 6*time.Minute, one.visibility)
		start := hub.Now()

		err := limitedUpload(context.Background(), deps)
		if waited := hub.Now().
			Sub(start); (err == nil) != one.waits ||
			(waited > time.Minute) != one.waits {
			t.Errorf("%+v: waited %s: %v %q", one, waited, err, said)
		}
	}
}
