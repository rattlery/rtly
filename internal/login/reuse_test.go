package login_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/login"
)

func TestSecondPassAsksNothing(t *testing.T) {
	t.Parallel()

	github, srv := githubServer(t), hubServer(t)

	var out bytes.Buffer

	client := &hub.Client{Base: srv.URL, HTTP: srv.Client()}
	device := login.New(client, github.Client(), func(string) string { return "" }, &out)
	device.GitHub, device.Poll = github.URL, time.Millisecond

	for range 2 {
		pass, err := device.Pass(context.Background())
		if err != nil || pass.Token == "" {
			t.Fatalf("pass %+v err %v", pass, err)
		}
	}

	if strings.Count(out.String(), "AB-CD") != 1 {
		t.Errorf("out = %q", out.String())
	}
}
