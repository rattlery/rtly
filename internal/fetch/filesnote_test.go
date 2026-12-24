package fetch_test

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
)

type noNetwork struct{}

func (noNetwork) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, net.ErrClosed
}

func TestMovedHubNamesTheFileServerOnce(t *testing.T) {
	t.Setenv("RTLY_FILES", "")
	t.Setenv("RTLY_CACHE", t.TempDir())

	client, err := fetch.New("https://hub.invalid")
	if err != nil {
		t.Fatal(err)
	}

	var warned bytes.Buffer

	client.Warnings = &warned
	client.StateDir = ""
	client.HTTP = &http.Client{Transport: noNetwork{}, CheckRedirect: nil, Jar: nil, Timeout: 0}

	for range 2 {
		_, err = client.Info(context.Background(), t.TempDir(), "github.com/acme/lib")
		if err == nil {
			t.Fatal("no error")
		}
	}

	if strings.Count(warned.String(), "come from "+fetch.DefaultFilesURL) != 1 {
		t.Errorf("warned %q", warned.String())
	}
}
