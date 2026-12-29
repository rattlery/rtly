package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/keep"
	"github.com/rattlery/rtly/internal/login"
	"github.com/zalando/go-keyring"
)

const (
	tokenPath = "/token"
	oidcPath  = "/v0/login/oidc"
)

func asActions(t *testing.T) {
	t.Helper()
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GITHUB_STEP_SUMMARY", "")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", os.Getenv("RTLY_HUB")+tokenPath)
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "x")
}

func refusing(t *testing.T, status int, code, message string) offline {
	t.Helper()
	keyring.MockInit()

	budget := hub.RetryBudget
	hub.RetryBudget = 0

	t.Cleanup(func() { hub.RetryBudget = budget })

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case tokenPath:
			tell(t, resp, `{"value":"jwt"}`)
		case oidcPath:
			tell(t, resp, `{"pass":"p","login":"ada"}`)
		case "/v0/publish":
			resp.WriteHeader(status)
			tell(t, resp, fmt.Sprintf(`{"error":%q,"message":%q}`, code, message))
		default:
			resp.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("RTLY_HUB", srv.URL)
	t.Setenv("GITLAB_CI", "")
	t.Setenv("GITHUB_ACTIONS", "")

	err := keep.Default(srv.URL).Save(keep.Entry{Pass: "p1", Login: "ada"})
	if err != nil {
		t.Fatal(err)
	}

	return newOffline(t)
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")

	return lines[len(lines)-1]
}

func TestHubRefusalsNameTheirFix(t *testing.T) { //nolint:paralleltest // t.Setenv
	const (
		later = "Fix: run rtly publish again later"
		pack  = "rtly pack, then publish the new files with --archive"
	)

	for _, test := range []struct { //nolint:paralleltest // t.Setenv
		code, want string
		status     int
		ci         bool
	}{
		{"RATE_LIMITED", later, http.StatusTooManyRequests, false},
		{"QUOTA_EXCEEDED", later, http.StatusTooManyRequests, false},
		{"DISK_LOW", later, http.StatusInsufficientStorage, false},
		{"BUSY", later, http.StatusServiceUnavailable, false},
		{"UNAUTHORIZED", "owner of this repository", http.StatusUnauthorized, true},
		{"FORBIDDEN", "owner of this repository", http.StatusForbidden, true},
		{"FORBIDDEN", "rtly login --remember", http.StatusForbidden, false},
		{"CLAIMS_TOO_LARGE", "claims less", http.StatusRequestEntityTooLarge, false},
		{"SLOW_UPLOAD", "run rtly publish again", http.StatusRequestTimeout, false},
		{"CLAIMS_INVALID", pack, http.StatusUnprocessableEntity, false},
		{codeVersionExists, pack, http.StatusConflict, false},
		{"MANIFEST_MISMATCH", "rtly self update", http.StatusUnprocessableEntity, false},
		{"VERSION_BUILD_METADATA", "remove the +", http.StatusUnprocessableEntity, false},
		{"PUBLISH_LIMITED", "publish from a listed workflow", http.StatusForbidden, false},
		{"PUBLISH_LIMITED", "Who may publish", http.StatusForbidden, false},
	} {
		t.Run(test.code, func(t *testing.T) {
			off := refusing(t, test.status, test.code, "no")
			if test.ci {
				asActions(t)
			}

			_, errText := publishTo(t, &off)
			if !strings.Contains(lastLine(errText), test.want) {
				t.Error(errText)
			}
		})
	}
}

func TestLoginErrorsNameTheirFix(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		err  error
		want string
	}{
		{login.ErrDenied, "rtly login --remember"},
		{login.ErrOIDCPermission, "run the workflow again"},
		{login.ErrGitLabToken, "run the pipeline again"},
		{fmt.Errorf("%w: bad", login.ErrReply), "again later"},
		{context.Canceled, "nothing was published"},
	} {
		var fixed fixedError

		err := withFix(
			test.err,
			publishRun{ci: false, gitlab: false, archive: false, signed: false, elsewhere: false},
		)
		if !errors.As(err, &fixed) || !strings.Contains(fixed.fix, test.want) {
			t.Errorf("%v: %v", test.err, err)
		}
	}
}

func TestJSONKeepsTheFixApart(t *testing.T) { //nolint:paralleltest // t.Setenv
	off := refusing(t, http.StatusUnprocessableEntity, "CLAIMS_INVALID", "bad claims")

	_, out, _ := runCLI(t, cmdPublish, flagArchive, off.archive, flagJSON)

	failure, ok := replyOf(t, out)[keyError].(map[string]any)
	if !ok || failure["message"] != "the hub refused (422): bad claims" || failure["fix"] == nil {
		t.Fatal(out)
	}
}

func TestAMissingArchiveNamesThePath(t *testing.T) {
	t.Chdir(t.TempDir())

	code, _, errText := runCLI(t, cmdPublish, flagArchive, "nope.tar.gz", flagClaims, "nope.json")
	if code != exitUsage || !strings.Contains(lastLine(errText), "check the file path") {
		t.Fatal(code, errText)
	}
}

func TestAMissingToolchainIsNotSentToCI(t *testing.T) {
	t.Parallel()

	fix := publishFix(
		claims.ErrNoAntt,
		publishRun{ci: false, gitlab: false, archive: false, signed: false, elsewhere: false},
	)
	if !strings.Contains(fix, "toolchain install") {
		t.Error(fix)
	}
}
