package login_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/login"
)

const yes = "true"

func TestGitLabCI(t *testing.T) {
	t.Parallel()

	srv := hubServer(t)
	env := map[string]string{"GITLAB_CI": yes, "RATTLERY_ID_TOKEN": "gltok"}
	client := &hub.Client{Base: srv.URL, HTTP: srv.Client()}
	runner := login.New(
		client,
		srv.Client(),
		func(k string) string { return env[k] },
		new(bytes.Buffer),
	)

	pass, err := runner.Pass(context.Background())
	if err != nil || pass.Token != "p-gitlab" {
		t.Fatalf("pass %+v err %v", pass, err)
	}

	delete(env, "RATTLERY_ID_TOKEN")

	_, err = runner.Pass(context.Background())
	if !errors.Is(err, login.ErrGitLabToken) {
		t.Errorf("err = %v", err)
	}
}

func TestInCI(t *testing.T) {
	t.Parallel()

	for key, want := range map[string]bool{"GITLAB_CI": true, "GITHUB_ACTIONS": true, "OTHER": false} {
		got := login.InCI(func(k string) string {
			if k == key {
				return yes
			}

			return ""
		})
		if got != want {
			t.Errorf("%s: %v", key, got)
		}
	}
}
