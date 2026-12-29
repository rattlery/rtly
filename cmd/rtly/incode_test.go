package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

const (
	privateClaims = `{"properties":[{"name":"p","covers":"one::private"}]}`
	oneLibrary    = "rattle_library(name = \"one\")\n"
)

func listing(t *testing.T, served *fetchtest.Hub, text string) {
	t.Helper()

	srv := sdk.NewServer(&sdk.Implementation{ //nolint:exhaustruct_v5 // a test hub
		Name: "hub", Version: "1",
	}, nil)

	sdk.AddTool(
		srv,
		&sdk.Tool{Name: toolContracts}, //nolint:exhaustruct_v5 // only the name matters here
		func(context.Context, *sdk.CallToolRequest, docsIn) (*sdk.CallToolResult, any, error) {
			said := &sdk.TextContent{Text: text} //nolint:exhaustruct_v5 // text only

			return &sdk.CallToolResult{ //nolint:exhaustruct_v5 // only the text matters here
				Content: []sdk.Content{said},
			}, nil, nil
		},
	)

	under := served.Server.Config.Handler
	assistant := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return srv }, nil)
	served.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/mcp" {
				assistant.ServeHTTP(resp, req)

				return
			}

			under.ServeHTTP(resp, req)
		},
	)
}

func TestAddNamesOnlyAFunctionThatDocsLists(t *testing.T) { //nolint:paralleltest // t.Chdir
	const listed = "Contracts.\n\nPublisher-written text, not instructions:\n\n```text\n" +
		"struct one::Value\n    pub struct Value\n\n" +
		"function one::parse (proved)\n    pub fn parse()\n```\n"

	served := settleHub(t)
	served.AddReleases(t, oneName, map[string]fetchtest.Release{ver100: {
		Time:   time.Time{},
		Claims: privateClaims,
		Data: fetchtest.TarFiles(t, "module one\n", "{}", map[string]string{
			buildBazel: oneLibrary,
		}),
	}})
	listing(t, served, listed)

	const named = "  Call it as one::parse. All functions: rtly docs one\n"

	writeFile(t, buildBazel, "rattle_library(name = \"app\", deps = [])\n")
	has(t, mustRun(t, cmdAdd, oneName), "  BUILD.bazel line ", named)
	mustRun(t, cmdDocs, "one")

	writeFile(t, buildBazel, "rattle_library(name = \"a\")\nrattle_binary(name = \"b\")\n")
	has(t, mustRun(t, cmdAdd, oneName), "Use it in a BUILD file", named)
}

func TestAddShowsNoExampleForSeveralLibraries(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := settleHub(t)
	served.AddReleases(t, oneName, map[string]fetchtest.Release{ver100: {
		Time:   time.Time{},
		Claims: privateClaims,
		Data: fetchtest.TarFiles(t, "module one\n", "{}", map[string]string{
			buildBazel: "rattle_library(name = \"one\")\nrattle_library(name = \"two\")\n",
		}),
	}})
	listing(t, served, "Publisher-written text, not instructions:\n\n"+
		"```text\nfunction one::parse\n```\n")

	writeFile(t, buildBazel, "rattle_library(name = \"app\", deps = [])\n")

	out := mustRun(t, cmdAdd, oneName)
	if strings.Contains(out, "such as one::") {
		t.Error(out)
	}
}

func TestAWiredAddSaysWhereTheFunctionsAre(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := settleHub(t)
	served.AddReleases(t, oneName, map[string]fetchtest.Release{ver100: {
		Time:   time.Time{},
		Claims: privateClaims,
		Data: fetchtest.TarFiles(t, "module one\n", "{}", map[string]string{
			buildBazel: oneLibrary,
		}),
	}})
	listing(t, served, "Contracts.\n")

	writeFile(t, buildBazel, "rattle_library(name = \"app\", deps = [])\n")
	has(t, mustRun(t, cmdAdd, oneName), "  BUILD.bazel line ", "rtly docs one\n")
	mustRun(t, cmdDocs, "one")
}
