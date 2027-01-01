package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/ide"
)

const (
	commandExpand  = "rattlery.server.expandMacro"
	noExpandSystem = "Macro expansion needs x86-64 Linux: open the folder in WSL or over SSH."
	noExpandTrust  = "Trust this folder to expand its macros, since that builds the project."
	noExpansion    = "Nothing to show: these macros write nothing outside function bodies."
	rattleActions  = `mnemonic("RattleInterface", //...)`
	// compiler, verb and at least the crate root.
	shortestLine = 2
	infoVerb     = "info"
)

var errNoCrate = errors.New("no Rattle library or binary of this project holds this file")

var macroCall = regexp.MustCompile(`\b[A-Za-z_]\w*!\s*[(\[{]|#\[derive\([^\]]*\]`)

type expander struct {
	server *Server
	can    func(uri string) Can
	// build runs Bazel for its effect, read for what it prints, compile the compiler itself.
	build   func(ctx context.Context, root string, args ...string) error
	read    func(ctx context.Context, root string, args ...string) ([]byte, error)
	compile func(ctx context.Context, dir string, env, line []string) error
	shown   atomic.Int64
	warned  atomic.Bool
}

func newExpander(server *Server) *expander {
	return &expander{
		server: server, can: server.Can, build: claims.ExecBazel, read: readBazel,
		compile: runCompiler, shown: atomic.Int64{}, warned: atomic.Bool{},
	}
}

func registerExpand(server *Server) {
	found := newExpander(server)

	server.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job:      Type,
		Langs:    []string{LanguageRattle},
		Actions:  expandActions,
		Commands: map[string]Handler{commandExpand: found.expand},
	})
}

//nolint:gocritic // the signature Feature asks for
func expandActions(_ context.Context, place Place, span ide.Span) []Action {
	if place.File == nil || !onMacro(place.File.Text, span.Start) {
		return nil
	}

	const title = "Show what the macros expand to"

	return []Action{{
		Title: title, Kind: "refactor.expand", Edit: nil, Preferred: false,
		Command: &Command{
			Title:     title,
			Command:   commandExpand,
			Arguments: []any{fileArgs(place.Doc.URI)},
		},
	}}
}

// fileArgs is the argument of a command that names only a file.
func fileArgs(uri string) CommandArgs {
	return CommandArgs{
		Folder: uri, Query: "", Packages: nil, Limit: 0, Dev: false, DryRun: false, Latest: false,
	}
}

func onMacro(text string, offset int) bool {
	if offset < 0 || offset > len(text) {
		return false
	}

	start := strings.LastIndexByte(text[:offset], '\n') + 1
	line, _, _ := strings.Cut(text[start:], "\n")

	return slices.ContainsFunc(macroCall.FindAllStringIndex(line, -1), func(found []int) bool {
		return start+found[0] <= offset && offset <= start+found[1]
	})
}

type expandSaid struct {
	Text string `json:"text"`
	URI  string `json:"uri"`
}

func (e *expander) expand(ctx context.Context, raw json.RawMessage) (any, error) {
	var params commandParams

	err := json.Unmarshal(raw, &params)
	if err != nil || len(params.Arguments) != 1 {
		return nil, &Error{Code: codeInvalidParams, Message: oneArgument}
	}

	uri := params.Arguments[0].Folder

	file, ok := PathOf(uri)
	if !ok {
		return nil, &Error{Code: codeInvalidParams, Message: "folder is not a file URI"}
	}

	can := e.can(uri)

	switch {
	case !can.Linux:
		return nil, &Error{Code: codeRequestFailed, Message: noExpandSystem}
	case !can.Trusted:
		return nil, &Error{Code: codeRequestFailed, Message: noExpandTrust + e.server.howToTrust()}
	}

	root, _ := e.server.checkDir(uri)

	ctx, shown := e.progress(ctx)
	defer shown.done()

	text, err := e.expanded(ctx, root, file, shown.report)

	switch {
	case ctx.Err() != nil:
		return nil, &Error{Code: codeCancelled, Message: cancelledWords}
	case err != nil:
		return nil, &Error{Code: codeRequestFailed, Message: err.Error()}
	}

	// rattle expand writes only what macros write outside bodies.
	if len(bytes.TrimSpace(text)) == 0 {
		return nil, &Error{Code: codeRequestFailed, Message: noExpansion}
	}

	return e.open(text)
}

// open puts the text in a new file and asks the editor to show it.
func (e *expander) open(text []byte) (any, error) {
	made, err := os.CreateTemp("", "rtly-expanded-*"+RattleExtension)
	if err != nil {
		return nil, fmt.Errorf("keep the expansion: %w", err)
	}

	_, err = made.Write(text)

	err = errors.Join(err, made.Close())
	if err != nil {
		return nil, fmt.Errorf("keep the expansion: %w", err)
	}

	uri := fileURI(made.Name())
	e.server.send(showRequest{
		JSONRPC: jsonRPC, Method: methodShowDocument,
		ID:     "rtly-expand-" + strconv.FormatInt(e.shown.Add(1), 10),
		Params: shownDocument{URI: uri, External: false},
	})

	return expandSaid{Text: string(text), URI: uri}, nil
}

type actionGraph struct {
	Targets []graphTarget `json:"targets"`
	Actions []graphAction `json:"actions"`
}

type graphTarget struct {
	Label string `json:"label"`
	ID    int    `json:"id"`
}

type graphAction struct {
	Arguments []string        `json:"arguments"`
	Variables []graphVariable `json:"environmentVariables"`
	TargetID  int             `json:"targetId"`
}

type graphVariable struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// crate is how Bazel checks the library or binary that holds a file.
type crate struct {
	label     string
	line, env []string
}

// nearest is the action whose crate root is the file, or else the nearest above it.
func nearest(actions []graphAction, file string) int {
	best, depth := -1, -1

	for index := range actions {
		line := actions[index].Arguments
		if len(line) < shortestLine {
			continue
		}

		root := line[len(line)-1]
		dir := strings.TrimPrefix(path.Dir(root)+"/", "./")

		switch {
		case root == file:
			return index
		case strings.HasPrefix(file, dir) && len(dir) > depth:
			best, depth = index, len(dir)
		default:
		}
	}

	return best
}

func crateOf(raw []byte, file string) (crate, error) {
	var graph actionGraph

	err := json.Unmarshal(raw, &graph)
	if err != nil {
		return crate{}, fmt.Errorf("read what Bazel builds: %w", err)
	}

	best := nearest(graph.Actions, file)
	if best < 0 {
		return crate{}, errNoCrate
	}

	action := &graph.Actions[best]
	out := crate{label: "", line: action.Arguments, env: nil}

	for _, target := range graph.Targets {
		if target.ID == action.TargetID {
			out.label = target.Label
		}
	}

	for _, one := range action.Variables {
		out.env = append(out.env, one.Key+"="+one.Value)
	}

	return out, nil
}

// expandLine turns the line that writes an interface into the one that writes the expansion.
func expandLine(line []string, output string) []string {
	var out []string

	for index := 0; index < len(line); index++ {
		switch {
		case line[index] == "interface" && index == 1:
			out = append(out, "expand")
		case line[index] == "--output" && index+1 < len(line):
			out = append(out, line[index], output)
			index++
		case line[index] == "--codegen-output":
			index++
		default:
			out = append(out, line[index])
		}
	}

	return out
}

// progressing is what the editor shows of one run.
type progressing struct {
	server *Server
	cancel context.CancelFunc
	token  string
	wire   json.RawMessage
}

// progress shows the editor what runs, with a way to stop it.
func (e *expander) progress(ctx context.Context) (context.Context, *progressing) {
	title := "Expanding macros"
	first := e.warned.CompareAndSwap(false, true)

	if first {
		title += " (the first run is slow)"
	}

	if !e.server.progresses {
		if first {
			e.server.Notify(
				methodShowMessage,
				shownMessage{Type: logInfo, Message: "rtly: " + title},
			)
		}

		return ctx, &progressing{server: e.server, cancel: func() {}, token: "", wire: nil}
	}

	return e.server.ownProgress(ctx, "rtly-expand-progress-"+
		strconv.FormatInt(e.shown.Add(1), 10), title)
}

func (s *Server) ownProgress(
	ctx context.Context, token, title string,
) (context.Context, *progressing) {
	ctx, cancel := context.WithCancel(ctx)
	s.stops.Store(token, cancel)
	s.send(progressRequest{
		JSONRPC: jsonRPC, Method: "window/workDoneProgress/create", ID: token,
		Params: progressToken{Token: token},
	})

	shown := &progressing{
		server: s, cancel: cancel, token: token, wire: json.RawMessage(strconv.Quote(token)),
	}
	shown.begin(title)

	return ctx, shown
}

func (p *progressing) begin(title string) {
	p.tell(progressValue{Kind: "begin", Title: title, Message: "", Cancellable: true})
}

func (p *progressing) tell(value progressValue) {
	if p.wire != nil {
		p.server.Notify("$/progress", progressParams{Token: p.wire, Value: value})
	}
}

func (p *progressing) report(stage string) {
	p.tell(progressValue{Kind: "report", Title: "", Message: stage, Cancellable: true})
}

func (p *progressing) done() { p.ended("") }

func (p *progressing) ended(why string) {
	p.server.stops.Delete(p.token)
	p.cancel()
	p.tell(progressValue{Kind: "end", Title: "", Message: why, Cancellable: false})
}

type progressRequest struct {
	JSONRPC string        `json:"jsonrpc"`
	ID      string        `json:"id"`
	Method  string        `json:"method"`
	Params  progressToken `json:"params"`
}

type progressToken struct {
	Token string `json:"token"`
}

type progressParams struct {
	Token json.RawMessage `json:"token"`
	Value progressValue   `json:"value"`
}

type progressValue struct {
	Kind        string `json:"kind"`
	Title       string `json:"title,omitempty"`
	Message     string `json:"message,omitempty"`
	Cancellable bool   `json:"cancellable"`
}

// dependencies are the labels of the crates that this one names.
func (e *expander) dependencies(ctx context.Context, root, label string) ([]string, error) {
	said, err := e.read(ctx, root, "cquery", "labels(deps, "+label+")", "--output=label")
	if err != nil {
		return nil, err
	}

	var out []string

	for line := range strings.Lines(string(said)) {
		one, _, _ := strings.Cut(strings.TrimSpace(line), " ")
		if one != "" {
			out = append(out, one)
		}
	}

	return out, nil
}

// built finds the crate of a file, and builds what that crate uses.
func (e *expander) built(
	ctx context.Context,
	root, file string,
	report func(string),
) (crate, error) {
	var none crate

	below, err := filepath.Rel(root, file)
	if err != nil {
		return none, fmt.Errorf("find the file in the project: %w", err)
	}

	report("Finding the crate")

	raw, err := e.read(ctx, root, "aquery", rattleActions, "--output=jsonproto")
	if err != nil {
		return none, err
	}

	found, err := crateOf(raw, filepath.ToSlash(below))
	if err != nil {
		return none, err
	}

	deps, err := e.dependencies(ctx, root, found.label)
	if err != nil {
		return none, err
	}

	report("Building the crates it uses, without proving them")

	// Rattle's rules build the code output group without proving it. Validations would prove.
	err = e.build(ctx, root, append([]string{
		"build", "--output_groups=code", "--norun_validations", found.label,
	}, deps...)...)
	if err != nil {
		return none, fmt.Errorf("build before the expansion: %w", err)
	}

	return found, nil
}

func (e *expander) expanded(
	ctx context.Context,
	root, file string,
	report func(string),
) ([]byte, error) {
	found, err := e.built(ctx, root, file, report)
	if err != nil {
		return nil, err
	}

	where, err := e.read(ctx, root, infoVerb, "execution_root")
	if err != nil {
		return nil, err
	}

	dir, err := os.MkdirTemp("", "rtly-expand-")
	if err != nil {
		return nil, fmt.Errorf("keep the expansion: %w", err)
	}

	defer func() { _ = os.RemoveAll(dir) }() //nolint:errcheck // a leftover in the temp folder is no harm

	output := filepath.Join(dir, "expanded")

	report("Expanding")

	err = e.compile(
		ctx,
		strings.TrimSpace(string(where)),
		found.env,
		expandLine(found.line, output),
	)
	if err != nil {
		return nil, err
	}

	text, err := os.ReadFile(output) //nolint:gosec // the file just asked for
	if err != nil {
		return nil, fmt.Errorf("read the expansion: %w", err)
	}

	return text, nil
}

func readBazel(ctx context.Context, root string, args ...string) ([]byte, error) {
	tool, err := exec.LookPath("bazel")
	if err != nil {
		return nil, claims.ErrNoBazel
	}

	line := claims.Args(root, args)
	cmd := exec.CommandContext(ctx, tool, line...) //nolint:gosec // path from LookPath
	said := &tail{kept: nil, limit: saidLimit, lost: false}

	var out bytes.Buffer

	cmd.Dir, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = root, &out, said, pipeWait
	noWindow(cmd)

	err = cmd.Run()
	if err != nil {
		return nil, fmt.Errorf(
			"bazel %s: %w: %s",
			args[0],
			err,
			strings.TrimSpace(string(said.kept)),
		)
	}

	return out.Bytes(), nil
}

func runCompiler(ctx context.Context, dir string, env, line []string) error {
	//nolint:gosec // the compiler Bazel itself runs for this project, which its user trusts
	cmd := exec.CommandContext(ctx, line[0], line[1:]...)
	said := &tail{kept: nil, limit: saidLimit, lost: false}
	cmd.Dir, cmd.WaitDelay = dir, pipeWait

	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = said, said

	noWindow(cmd)

	err := cmd.Run()
	if err != nil {
		return fmt.Errorf("rattle expand: %w: %s", err, strings.TrimSpace(string(said.kept)))
	}

	return nil
}
