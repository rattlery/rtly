// Package mcp serves the rtly tools over the Model Context Protocol.
package mcp

import (
	"context"
	_ "embed" // tools.json
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const defaultHub = "https://api.rattlery.dev"

// Backend runs one rtly command in a project folder and returns its output and exit code.
type Backend interface {
	Run(ctx context.Context, dir string, args []string) (string, int)
}

// Server holds the hub address and the backend.
type Server struct {
	listed  sync.Map
	Backend Backend
	signed  *signIn //exhaustruct:optional
	Hub     string
	Version string
	// A backend call moves the process folder while other calls run.
	root string //exhaustruct:optional
	// GitHub and Poll are set by tests.
	GitHub  string        //exhaustruct:optional
	Poll    time.Duration //exhaustruct:optional
	signing sync.Mutex    //exhaustruct:optional
}

// hiddenTool is callable and left out of the list.
func hiddenTool(name, description string, readOnly bool) *sdk.Tool {
	return &sdk.Tool{
		Name:        name,
		Description: description,
		Meta:        nil,
		Annotations: &sdk.ToolAnnotations{
			ReadOnlyHint:    readOnly,
			DestructiveHint: new(!readOnly),
			IdempotentHint:  false,
			OpenWorldHint:   nil,
			Title:           "",
		},
		InputSchema:  nil,
		OutputSchema: nil,
		Title:        "",
		Icons:        nil,
	}
}

//go:embed tools.json
var definitions []byte

func listed() map[string]*sdk.Tool {
	var all []struct {
		Annotations *sdk.ToolAnnotations `json:"annotations"`
		Name        string               `json:"name"`
		Title       string               `json:"title"`
		Description string               `json:"description"`
		InputSchema json.RawMessage      `json:"inputSchema"`
	}

	err := json.Unmarshal(definitions, &all)
	if err != nil {
		panic(err)
	}

	tools := make(map[string]*sdk.Tool, len(all))
	for _, one := range all {
		tools[one.Name] = &sdk.Tool{
			Name:         one.Name,
			Description:  one.Description,
			Meta:         nil,
			Annotations:  one.Annotations,
			InputSchema:  one.InputSchema,
			OutputSchema: nil,
			Title:        one.Title,
			Icons:        nil,
		}
	}

	return tools
}

const (
	cmdAdd    = "add"
	cmdAudit  = "audit"
	cmdFetch  = "fetch"
	cmdDiff   = "diff"
	cmdDoctor = "doctor"
	cmdRemove = "remove"
	cmdTree   = "tree"
	cmdUpdate = "update"

	argName  = "name"
	argNames = "names"

	toolGet      = "get_package"
	toolList     = "list_dependencies"
	toolAudit    = "audit_dependencies"
	toolAdd      = "add_dependencies"
	toolRemove   = "remove_dependencies"
	toolUpdate   = "update_dependencies"
	toolManifest = "write_manifest"
)

// newName gives the tool that answers an old name. fetch keeps its own.
func newName(old string) (string, bool) {
	name, found := map[string]string{
		"search":    "search_packages",
		"info":      toolGet,
		"inspect":   toolGet,
		"readme":    "get_readme",
		"contracts": "get_contracts",
		"diff":      "compare_versions",
		"list":      toolList,
		cmdTree:     toolList,
		"why":       toolList,
		cmdAudit:    toolAudit,
		"outdated":  toolAudit,
		cmdAdd:      toolAdd,
		cmdRemove:   toolRemove,
		cmdUpdate:   toolUpdate,
		"lock":      "sync_dependencies",
		"verify":    "verify_dependencies",
		cmdInit:     toolManifest,
		"claims":    "prove_package",
		"publish":   "publish_package",
	}[old]

	return name, found
}

func oldNames(next sdk.MethodHandler) sdk.MethodHandler {
	return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
		if call, ok := req.(*sdk.CallToolRequest); ok {
			old := call.Params.Name
			if name, found := newName(old); found {
				call.Params.Name = name
			}

			args, err := renamed(old, call.Params.Arguments)
			if err != nil {
				return refused(err), nil
			}

			call.Params.Arguments = args
		}

		res, err := next(ctx, method, req)
		if list, ok := res.(*sdk.ListToolsResult); ok {
			list.Tools = slices.DeleteFunc(list.Tools, func(tool *sdk.Tool) bool {
				return tool.Name == cmdFetch || tool.Name == cmdDoctor
			})
		}

		return res, err
	}
}

// renamed maps the arguments of an old tool name to those of the new one.
func renamed(old string, raw json.RawMessage) (json.RawMessage, error) {
	args := map[string]any{}
	if len(raw) > 0 {
		err := json.Unmarshal(raw, &args)
		if err != nil {
			return nil, fmt.Errorf("arguments: %w", err)
		}
	}

	if args == nil {
		args = map[string]any{}
	}

	// A null argument is one left out.
	maps.DeleteFunc(args, func(_ string, value any) bool { return value == nil })

	if spec, found := args["spec"]; found {
		if str(args[argName]) == "" {
			args[argName] = spec
		}

		delete(args, "spec")
	}

	err := oldShape(old, args)
	if err != nil {
		return nil, err
	}

	out, err := json.Marshal(args)
	if err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}

	return out, nil
}

func oldShape(old string, args map[string]any) error {
	switch old {
	case "diff":
		delete(args, "dir")
	case "tree":
		args["tree"] = true
	case "why":
		if str(args[argName]) == "" {
			return errNoSpec
		}
	case cmdInit:
		oldManifest(args)
	default:
		oldNamed(old, args)
	}

	return nil
}

// oldNamed turns the old name argument into names, which win when both are given.
func oldNamed(old string, args map[string]any) {
	one, single := args[argName]
	_, given := args[argNames]

	switch old {
	case cmdAdd:
		if given || !single {
			return
		}

		args[argNames] = []any{one}
	case cmdRemove:
		if !given {
			args[argNames] = listOf(args)
		}
	case cmdUpdate:
		if !given && str(one) != "" {
			args[argNames] = []any{one}
		}
	default:
		return
	}

	delete(args, argName)
}

func listOf(args map[string]any) []any {
	one, single := args[argName]
	if !single {
		return []any{}
	}

	return []any{one}
}

func oldManifest(args map[string]any) {
	if words, ok := args["keywords"].(string); ok {
		delete(args, "keywords")

		if words != "" {
			args["keywords"] = strings.Split(words, ",")
		}
	}

	switch {
	case args["update_ci"] == any(true):
		args["ci"] = "update"
	case args["ci"] == any(true):
		args["ci"] = "write"
	default:
		if _, flag := args["ci"].(bool); flag {
			delete(args, "ci")
		}
	}

	delete(args, "update_ci")
}

const (
	fetchAbout = "" +
		"Install the versions listed in rtly.lock, replacing installed files that were " +
		"changed."
	doctorAbout = "" +
		"Check that this machine can reach the hub, fetch and publish. Publishing needs " +
		"x86-64 Linux with antt or bazel. Where that is missing it is a note, or a failure " +
		"with publish set."
)

const instructions = "Use rtly to find, add, update, check, prove and publish packages for " +
	"Rattle, a proved programming language. Start with search_packages when you have no name. " +
	"Replies may name shell commands: rtly fetch and rtly lock are sync_dependencies, " +
	"rtly verify is verify_dependencies, rtly tree and rtly why are list_dependencies, " +
	"rtly outdated is audit_dependencies, rtly init is write_manifest, rtly claims is " +
	"prove_package, rtly diff is compare_versions, rtly new is create_project, " +
	"rtly login is start_login, rtly whoami is get_login_status. Run rtly doctor in a shell " +
	"when the registry or a toolchain cannot be reached."

// New builds the MCP server with every tool registered.
func (s *Server) New() *sdk.Server {
	root, err := os.Getwd()
	if err == nil {
		s.root = root
	}

	version := s.Version
	if version == "" {
		version = "dev"
	}

	info := &sdk.Implementation{
		Name:        "rtly",
		Version:     version,
		Title:       "Rattlery",
		Description: "Package manager and registry for Rattle, a proved programming language.",
		WebsiteURL:  "https://rattlery.dev/agents",
		Icons: []sdk.Icon{{
			Source:   "https://rattlery.dev/static/logo.svg",
			MIMEType: "image/svg+xml",
			Sizes:    []string{"any"},
			Theme:    "",
		}},
	}

	var options sdk.ServerOptions

	options.Instructions = instructions

	srv := sdk.NewServer(info, &options)
	srv.AddReceivingMiddleware(oldNames)
	s.addTools(srv, listed())
	sdk.AddTool(srv, hiddenTool(cmdFetch, fetchAbout, false), s.inProject(cmdFetch))
	sdk.AddTool(srv, hiddenTool(cmdDoctor, doctorAbout, true), s.doctor)

	return srv
}

// Serve runs the server on stdin and stdout until the client leaves.
func (s *Server) Serve(ctx context.Context) error {
	err := s.New().Run(ctx, &sdk.StdioTransport{MaxLineLength: 0})
	if err != nil {
		return fmt.Errorf("serve: %w", err)
	}

	return nil
}

func (s *Server) addTools(srv *sdk.Server, tools map[string]*sdk.Tool) {
	sdk.AddTool(srv, tools["search_packages"], s.search)
	sdk.AddTool(srv, tools[toolGet], s.inspect)
	sdk.AddTool(srv, tools["get_readme"], s.readme)
	sdk.AddTool(srv, tools["get_contracts"], s.contracts)
	sdk.AddTool(srv, tools["compare_versions"], s.diff)
	sdk.AddTool(srv, tools[toolList], s.list)
	sdk.AddTool(srv, tools[toolAudit], s.audit)
	sdk.AddTool(srv, tools["verify_dependencies"], s.inProject("verify"))
	sdk.AddTool(srv, tools[toolAdd], s.add)
	sdk.AddTool(srv, tools[toolRemove], s.remove)
	sdk.AddTool(srv, tools[toolUpdate], s.update)
	sdk.AddTool(srv, tools["sync_dependencies"], s.inProject("lock"))
	sdk.AddTool(srv, tools[toolManifest], s.initProject)
	sdk.AddTool(srv, tools["prove_package"], s.claims)
	sdk.AddTool(srv, tools["publish_package"], s.publish)
	sdk.AddTool(srv, tools["create_project"], s.create)
	sdk.AddTool(srv, tools["get_login_status"], s.loginStatus)
	sdk.AddTool(srv, tools["start_login"], s.startLogin)
	sdk.AddTool(srv, tools["get_settings"], s.settings)
	sdk.AddTool(srv, tools["find_definition"], s.definition)
	sdk.AddTool(srv, tools["find_uses"], s.uses)
	sdk.AddTool(srv, tools["read_contracts"], s.states)
	sdk.AddTool(srv, tools["check_promises"], s.promises)
	sdk.AddTool(srv, tools["read_goals"], s.goals)
}

func (s *Server) hub() string {
	if s.Hub != "" {
		return s.Hub
	}

	if env := os.Getenv("RTLY_HUB"); env != "" {
		return env
	}

	return defaultHub
}
