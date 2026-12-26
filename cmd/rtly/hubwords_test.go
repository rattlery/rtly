package main

import (
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
)

func TestAFailedInstallIsNotHiddenByASimilarName(t *testing.T) {
	served := offLogHub(t)
	served.AddPackage(t, "acme", "other",
		map[string][]byte{ver100: fetchtest.TarManifest(t, "other\n", `{"deps":[]}`)})
	mustRun(t, cmdAdd, "github.com/acme/leaf2")
	editLeaf(t, setVersion("0.7.0"))

	handler := served.Server.Config.Handler
	served.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/index/github.com/acme/leaf2" {
				resp.WriteHeader(http.StatusNotFound)

				return
			}

			handler.ServeHTTP(resp, req)
		},
	)

	t.Setenv("RTLY_CACHE", t.TempDir())

	err := os.RemoveAll(unpacked(".", "github.com/acme/leaf2", ver100))
	if err != nil {
		t.Fatal(err)
	}

	_, out, errText := runCLI(t, cmdAdd, "github.com/acme/other")
	has(t, out+errText, "not every package in rtly.lock could be installed")
}

func TestHubTextStaysOutOfCommands(t *testing.T) { //nolint:paralleltest // t.Chdir
	const hostile = "x; some command #"

	replyHub(t, `{"packages":[{"owner":"`+hostile+`","name":"hex",`+
		`"repository":"https://github.com/acme/repo"}],"total":1}`)

	_, out, errText := runCLI(t, cmdInfo, "hex")
	lacks(t, out+errText, hostile)

	base := hub.New().Base
	if from := repositoryPackages(t.Context(), base, "github.com/acme/repo"); len(from) != 0 {
		t.Error(from)
	}

	deps := env{client: hub.New(), stdout: io.Discard} //nolint:exhaustruct_v5 // hub and writer

	client, err := newFetch(deps)
	if err != nil {
		t.Fatal(err)
	}

	if full := hubName(t.Context(), client, ".", "hex", "hex"); full != "" {
		t.Error(full)
	}

	var said strings.Builder

	sayNextSteps(t.Context(), &said, hostile+"/hex", hostile+"/hex")
	sayNextSteps(t.Context(), &said, "github.com/acme/hex",
		"github.com/acme/hex@1.0.0; some command")
	lacks(t, said.String(), "some command")
}
