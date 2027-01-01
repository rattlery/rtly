package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	logins "github.com/rattlery/rtly/internal/keep"
	"github.com/rattlery/rtly/internal/login"
	"github.com/rattlery/rtly/internal/pkgdir"
	"github.com/rattlery/rtly/internal/swap"
	"github.com/rattlery/rtly/internal/toolchain"
)

const (
	cmdNewProject       = "rattlery.server.newProject"
	cmdToolchainInstall = "rattlery.server.toolchainInstall"
	cmdToolchainPin     = "rattlery.server.toolchainPin"
	cmdDoctor           = "rattlery.server.doctor"
	cmdSbom             = "rattlery.server.sbom"
	cmdVendor           = "rattlery.server.vendor"
	cmdCacheClean       = "rattlery.server.cacheClean"
	cmdLogin            = "rattlery.server.login"
	cmdLoginOpen        = "rattlery.server.loginOpen"
	cmdLogout           = "rattlery.server.logout"

	sbomFile    = "sbom.cdx.json"
	wordNew     = "new"
	sbomPerm    = 0o666
	exampleName = "hello"
)

var errNoFolder = errors.New("open a folder first")

func registerProject(s *Server) { s.Register(newProjects(s).feature()) }

func newProjects(s *Server) *project {
	return &project{
		server: s,
		can:    s.Can,
		doctor: map[string]json.RawMessage{},
		dry:    map[string]json.RawMessage{},
		ci:     map[string]ciPreview{},
		device: nil, tune: nil, said: "", shown: 0, mu: sync.Mutex{},
	}
}

func (p *project) feature() Feature {
	return Feature{
		Hover: nil, Complete: nil, Actions: nil, Lenses: nil, Hints: nil, Changed: nil,
		Requests: nil, Langs: nil,
		Job: Packages,
		Commands: map[string]Handler{
			cmdNewProject:       p.handle(p.newProject),
			cmdToolchainInstall: p.handle(p.install),
			cmdToolchainPin:     p.handle(p.pin),
			cmdDoctor:           p.eitherWay(p.checkMachine),
			cmdSbom:             p.handle(p.sbom),
			cmdVendor:           p.handle(p.vendor),
			cmdCacheClean:       p.handle(p.cacheClean),
			cmdLogin:            apart(p.login),
			cmdLoginOpen:        apart(p.loginOpen),
			cmdLogout:           apart(p.logout),
			cmdDryRun:           p.handle(p.dryRun),
			cmdCIPreview:        p.handle(p.previewCI),
			cmdCIWrite:          p.handle(p.writeCI),
		},
		Views: map[string]func(context.Context, ViewAsk) (Page, error){
			"project": p.projectView,
			"publish": p.publishView,
		},
	}
}

type projectMade struct {
	Folder string `json:"folder"`
	File   string `json:"file"`
}

// freeProjectName is the first name of which the folder has nothing yet.
func freeProjectName(dir string) string {
	name := exampleName

	for next := 2; ; next++ {
		_, err := os.Lstat(filepath.Join(dir, name)) //nolint:gosec // a folder the editor opened
		if err != nil {
			return name
		}

		name = exampleName + "-" + strconv.Itoa(next)
	}
}

func (p *project) newProject(ctx context.Context, dir string, args *projectArgs) (any, error) {
	name, program := args.Name, args.Bin

	if args.Example {
		name, program = exampleName, true
		dir = filepath.Join(fetch.DefaultCacheDir(), "examples")

		err := os.MkdirAll(dir, swap.DirPerm)
		if err != nil {
			return nil, fmt.Errorf("open the example: %w", err)
		}
	}

	if name == "" {
		name = freeProjectName(dir)
	}

	line, main := []string{wordNew, name}, "lib.rt"
	if program {
		line, main = []string{wordNew, "--bin", name}, "main.rt"
	}

	made := filepath.Join(dir, filepath.Base(name))
	file := filepath.Join(made, "src", main)

	_, missing := os.Stat(file)
	if !args.Example || missing != nil {
		_, err := p.say(ctx, dir, line...)
		if err != nil {
			return nil, err
		}
	}

	p.show(fileURI(file), false)

	return projectMade{Folder: fileURI(made), File: fileURI(file)}, nil
}

func (p *project) install(ctx context.Context, dir string, _ *projectArgs) (any, error) {
	return p.spoken(ctx, dir, "toolchain", "install")
}

func (p *project) pin(ctx context.Context, dir string, args *projectArgs) (any, error) {
	return p.spoken(ctx, dir, "toolchain", "pin", args.Version)
}

func (p *project) vendor(ctx context.Context, dir string, _ *projectArgs) (any, error) {
	return p.spoken(ctx, dir, "vendor")
}

func (p *project) sbom(ctx context.Context, dir string, _ *projectArgs) (any, error) {
	bill, err := p.say(ctx, dir, "sbom")
	if err != nil {
		return nil, err
	}

	file := filepath.Join(dir, sbomFile)

	err = swap.File(file, []byte(bill), sbomPerm)
	if err != nil {
		return nil, fmt.Errorf("write %s: %w", sbomFile, err)
	}

	p.show(fileURI(file), false)

	return projectMade{Folder: fileURI(dir), File: fileURI(file)}, nil
}

func (p *project) cacheClean(ctx context.Context, dir string, _ *projectArgs) (any, error) {
	return p.server.Child.Write(ctx, dir, "cache", "clean")
}

func (p *project) checkMachine(ctx context.Context, dir string, _ *projectArgs) (any, error) {
	reply, err := p.server.Child.Run(ctx, dir, "doctor")
	if err != nil {
		return nil, err
	}

	p.mu.Lock()
	p.doctor[dir] = reply
	p.mu.Unlock()
	p.changed("project")

	return reply, nil
}

type loginCode struct {
	URI  string `json:"uri"`
	Code string `json:"code"`
}

// login starts a GitHub login and waits for it behind the request. No browser opens here.
func (p *project) login(ctx context.Context, _ string, _ *projectArgs) (any, error) {
	client := hub.New()
	runner := login.New(client, agent.Client(nil), os.Getenv, io.Discard)

	runner.Keep, runner.Remember = logins.Default(client.Base), true

	if p.tune != nil {
		p.tune(runner)
	}

	code, err := runner.Start(ctx)
	if err != nil {
		return nil, &Error{Code: codeInternal, Message: err.Error()}
	}

	p.mu.Lock()
	p.device, p.said = code, ""
	p.mu.Unlock()
	p.changed("project")

	//nolint:contextcheck // the wait goes on after the request is answered
	p.server.background(func(life context.Context) {
		life, cancel := context.WithTimeout(life, time.Duration(code.Expiry)*time.Second)
		defer cancel()

		_, err := runner.Finish(life, code)

		p.mu.Lock()
		defer p.mu.Unlock()

		if p.device != code {
			return
		}

		p.device = nil
		if err != nil {
			p.said = err.Error()
		}

		p.changed("project")
	})

	return loginCode{URI: code.URI, Code: code.Code}, nil
}

func (p *project) loginOpen(context.Context, string, *projectArgs) (any, error) {
	p.mu.Lock()
	code := p.device
	p.mu.Unlock()

	if code == nil || !strings.HasPrefix(code.URI, "https://") {
		return nil, &Error{Code: codeInvalidParams, Message: "no login is waiting: log in first"}
	}

	p.show(code.URI, true)

	return loginCode{URI: code.URI, Code: code.Code}, nil
}

func (p *project) logout(ctx context.Context, dir string, _ *projectArgs) (any, error) {
	return p.spoken(ctx, dir, "logout")
}

// row is a node of these views without buttons or children.
func row(id, label, detail string, acts ...Act) Node {
	return Node{
		Open: nil, ID: id, Label: label, Detail: detail, Icon: "", Tip: "",
		Acts: acts, Children: nil, More: false,
	}
}

func pageOf(title, markdown string, nodes ...Node) Page {
	return Page{Title: title, Markdown: markdown, AsOf: "", Took: "", TookAt: 0, Nodes: nodes}
}

// projectAct is one button of a view, run with these arguments.
func projectAct(title, command, ask string, args *projectArgs) Act {
	raw, err := json.Marshal(args)
	if err != nil {
		raw = nil
	}

	return Act{Title: title, Command: command, Ask: ask, Args: raw}
}

// viewFolder is the folder a view is about: that of the document asked, or the first open one.
func (p *project) viewFolder(uri string) (string, error) {
	if uri != "" {
		dir, ok := p.server.ProjectDir(uri)
		if ok && p.server.inWorkspace(uri) {
			return dir, nil
		}
	}

	p.server.mu.Lock()
	defer p.server.mu.Unlock()

	if len(p.server.folders) == 0 {
		return "", errNoFolder
	}

	return p.server.folders[0], nil
}

func (p *project) projectView(_ context.Context, ask ViewAsk) (Page, error) {
	dir, err := p.viewFolder(ask.URI)
	if err != nil {
		return pageOf("Project", "Open a folder first."), nil //nolint:nilerr // said
	}

	here := argsOf(fileURI(dir))

	nodes := []Node{
		toolchainNode(dir, here),
		p.machineNode(dir, here),
		packagesNode(dir, here),
		p.accountNode(here),
		startNode(dir, here),
	}

	for index, icon := range []string{"tools", "vm", "package", "account", "add"} {
		nodes[index].Icon = icon
	}

	return pageOf("Project", "", nodes...), nil
}

func startNode(dir string, here *projectArgs) Node {
	name := freeProjectName(dir)
	with := func(bin, example bool) *projectArgs {
		args := argsOf(here.Folder)
		args.Name, args.Bin, args.Example = name, bin, example

		return args
	}
	question := "Create " + name + " in " + dir + "?"

	return row(wordNew, "New project", "",
		projectAct("New library", cmdNewProject, question, with(false, false)),
		projectAct("New program", cmdNewProject, question, with(true, false)),
		projectAct("Open an example", cmdNewProject, "", with(false, true)),
	)
}

func toolchainNode(dir string, here *projectArgs) Node {
	node := row("toolchain", "Rattle toolchain", "", projectAct(
		"Install", cmdToolchainInstall,
		"Download and install the Rattle toolchain for this folder?", here,
	))

	cfg, err := config.Load(dir)
	if err == nil && cfg.Toolchain != "" && pkgdir.Strange(dir, config.FileName) == "" {
		node.Detail = "pinned to " + cfg.Toolchain
	}

	root, err := toolchain.DefaultRoot()
	if err != nil {
		return node
	}

	for _, found := range toolchain.List(root) {
		child := row("toolchain/"+found.Version, found.Version, "installed")
		if config.ValidVersion(found.Version) && found.Version != cfg.Toolchain {
			child.Acts = []Act{projectAct(
				"Pin", cmdToolchainPin, "Pin this folder to "+found.Version+"?",
				pinArgs(here.Folder, found.Version),
			)}
		}

		node.Children = append(node.Children, child)
	}

	return node
}

func pinArgs(folder, version string) *projectArgs {
	args := argsOf(folder)
	args.Version = version

	return args
}

type doctorReply struct {
	Checks []doctorCheck `json:"checks"`
}

type doctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Text   string `json:"text"`
}

func (p *project) machineNode(dir string, here *projectArgs) Node {
	node := row("machine", "This machine", "", projectAct("Check", cmdDoctor, "", here))

	var reply doctorReply

	p.mu.Lock()
	raw := p.doctor[dir]
	p.mu.Unlock()

	if json.Unmarshal(raw, &reply) != nil {
		return node
	}

	for index, check := range reply.Checks {
		child := row("machine/"+strconv.Itoa(index), check.Name, check.Status)
		child.Tip = check.Text
		node.Children = append(node.Children, child)
	}

	return node
}

func packagesNode(dir string, here *projectArgs) Node {
	return row(
		"packages",
		"Package files",
		"",
		projectAct("Export a bill of materials", cmdSbom, "Write "+sbomFile+" in "+dir+"?", here),
		projectAct(
			"Vendor",
			cmdVendor,
			"Copy the locked packages into "+fetch.VendorPath+"?",
			here,
		),
		projectAct(
			"Clear the cache",
			cmdCacheClean,
			"Delete every package in this machine's cache?",
			here,
		),
	)
}

func (p *project) accountNode(here *projectArgs) Node {
	node := row("account", "Account", "not logged in")

	p.mu.Lock()
	code, said := p.device, p.said
	p.mu.Unlock()

	entry, found := logins.Default(hub.New().Base).Load()

	switch {
	case code != nil:
		node.Detail = "enter " + code.Code + " at " + code.URI
		node.Acts = []Act{projectAct("Open in the browser", cmdLoginOpen, "", here)}
	case found:
		node.Detail = "logged in as " + entry.Login
		node.Acts = []Act{projectAct("Log out", cmdLogout, "Revoke this device's login?", here)}
	default:
		node.Detail = "not logged in, click to log in"
		node.Tip = said
		node.Acts = []Act{projectAct(
			"Log in", cmdLogin,
			"Ask "+hub.Host(hub.New().Base)+" and GitHub for a login code?", here,
		)}
	}

	return node
}
