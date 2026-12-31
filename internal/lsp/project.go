package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/rattlery/rtly/internal/login"
)

// project is what the project and publish views show between two commands.
type project struct {
	server *Server
	// can is server.Can, which a test replaces.
	can    func(uri string) Can
	doctor map[string]json.RawMessage
	dry    map[string]json.RawMessage
	ci     map[string]ciPreview
	device *login.Device
	// tune lets a test point the login elsewhere than GitHub.
	tune  func(*login.Login)
	said  string
	shown int
	mu    sync.Mutex
}

// projectArgs is the one argument of a command of these views.
type projectArgs struct {
	Folder  string `json:"folder"`
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
	Bin     bool   `json:"bin,omitempty"`
	Example bool   `json:"example,omitempty"`
}

type projectRun func(ctx context.Context, dir string, args *projectArgs) (any, error)

func argsIn(raw json.RawMessage) (*projectArgs, error) {
	var params struct {
		Arguments []projectArgs `json:"arguments"`
	}

	err := json.Unmarshal(raw, &params)
	if err != nil || len(params.Arguments) != 1 {
		return nil, &Error{
			Code:    codeInvalidParams,
			Message: oneArgument,
		}
	}

	return &params.Arguments[0], nil
}

// apart runs a command that needs no project in an empty folder of its own.
func apart(run projectRun) Handler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		args, err := argsIn(raw)
		if err != nil {
			return nil, err
		}

		dir, err := os.MkdirTemp("", "rtly-apart-")
		if err != nil {
			return nil, fmt.Errorf("run apart: %w", err)
		}

		defer func() { _ = os.RemoveAll(dir) }() //nolint:errcheck // a temp folder

		return run(ctx, dir, args)
	}
}

// eitherWay runs a command in the folder it names, and apart when it names none.
func (p *project) eitherWay(run projectRun) Handler {
	inFolder, apart := p.handle(run), apart(run)

	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		args, err := argsIn(raw)
		if err == nil && args.Folder == "" {
			return apart(ctx, raw)
		}

		return inFolder(ctx, raw)
	}
}

func (p *project) handle(run projectRun) Handler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		args, err := argsIn(raw)
		if err != nil {
			return nil, err
		}

		dir, err := p.folder(args.Folder)
		if err != nil {
			return nil, err
		}

		return run(ctx, dir, args)
	}
}

// folder is the folder a URI names, if it is one the editor has open and trusts.
func (p *project) folder(uri string) (string, error) {
	path, ok := PathOf(uri)
	if !ok || !p.server.inWorkspace(uri) {
		return "", &Error{
			Code:    codeInvalidParams,
			Message: "nothing was run: the folder is not one open in the editor",
		}
	}

	if !p.can(uri).Trusted {
		message := "nothing was run: trust the folder in VS Code"
		if how := p.server.howToTrust(); how != "" {
			message = "nothing was run: trust the folder first." + how
		}

		return "", &Error{Code: codeInvalidParams, Message: message}
	}

	info, err := os.Stat(path)
	if err == nil && info.IsDir() {
		return path, nil
	}

	dir, _ := p.server.ProjectDir(uri)

	return dir, nil
}

// jsonFlag is where command puts --json.
const jsonFlag = 2

// say runs a command of rtly that has no --json and returns what it printed. It is not cut short,
// since these commands write.
func (p *project) say(ctx context.Context, dir string, args ...string) (string, error) {
	run := p.server.Child.command(context.WithoutCancel(ctx), dir, args)
	run.cmd.Args = slices.Delete(run.cmd.Args, jsonFlag, jsonFlag+1)

	err := run.cmd.Run()
	if err == nil && !run.out.lost {
		return string(run.out.kept), nil
	}

	said := lastSaid(string(run.said.kept))
	if said == "" {
		said = fmt.Sprintf("rtly %s: %v", args[0], errors.Join(err, errNoReply))
	}

	return "", &Error{Code: codeInternal, Message: said}
}

type projectSaid struct {
	Lines []string `json:"lines"`
}

func (p *project) spoken(ctx context.Context, dir string, args ...string) (any, error) {
	said, err := p.say(ctx, dir, args...)
	if err != nil {
		return nil, err
	}

	p.changed("project")

	return projectSaid{Lines: strings.Split(strings.TrimSpace(said), "\n")}, nil
}

func (p *project) changed(view string) { p.server.Refresh("view:" + view) }

// show asks the editor to open a file of this machine, or a web page outside itself.
func (p *project) show(uri string, external bool) {
	p.mu.Lock()
	p.shown++
	id := fmt.Sprintf("rtly-show-%d", p.shown)
	p.mu.Unlock()

	p.server.send(showRequest{
		JSONRPC: jsonRPC, ID: id, Method: "window/showDocument",
		Params: shownDocument{URI: uri, External: external},
	})
}

type showRequest struct {
	JSONRPC string        `json:"jsonrpc"`
	ID      string        `json:"id"`
	Method  string        `json:"method"`
	Params  shownDocument `json:"params"`
}

type shownDocument struct {
	URI      string `json:"uri"`
	External bool   `json:"external"`
}

// argsOf is the argument of a command that names only a folder.
func argsOf(folder string) *projectArgs {
	return &projectArgs{Folder: folder, Name: "", Version: "", Bin: false, Example: false}
}
