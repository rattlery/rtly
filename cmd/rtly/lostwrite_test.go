package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
)

const keyOwner = "github.com/acme"

func keyHub(t *testing.T, rules string) env {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/v0/publishers/" + keyOwner:
			reply(t, resp, `{"packages":[{"owner":"github.com/acme","name":"hex"}]}`)
		case "/v0/packages/" + keyOwner + "/hex":
			reply(t, resp, rules)
		default:
			resp.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	return env{stdout: &bytes.Buffer{}, client: &hub.Client{Base: srv.URL, HTTP: srv.Client()}}
}

func lostAnswer() error {
	return &hub.NetworkError{Msg: "no answer: the change may have been made", MayHaveArrived: true}
}

func TestALostKeyRemovalIsLookedUp(t *testing.T) {
	for rules, want := range map[string]string{
		`{"revoked_keys":[{"key_id":"k1","from":3}]}`: "",
		`{"key_required":true}`:                       "it did not take effect",
	} {
		deps := keyHub(t, rules)
		ctx := context.Background()

		err := lostKeyChange(ctx, deps, "Removed key k1", lostAnswer(), func() effect {
			keys, ok := lookUpKeys(ctx, deps, keyOwner)
			if !ok {
				t.Fatal("no lookup")
			}

			return keys.removed("k1")
		})

		switch {
		case want == "" && err != nil:
			t.Errorf("%s: %v", rules, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%s: %v", rules, err)
		}
	}
}

func TestALostLinkNamesTheAccountPage(t *testing.T) {
	err := lostLink(context.Background(), keyHub(t, ""), lostAnswer())

	var network *hub.NetworkError
	if !errors.As(err, &network) || !strings.Contains(err.Error(), "linked groups on") {
		t.Fatal(err)
	}
}
