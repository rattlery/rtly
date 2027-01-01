package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/textproto"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/goals"
)

// The error codes of JSON-RPC and the protocol.
const (
	codeParse          = -32700
	codeInvalidRequest = -32600
	codeNoMethod       = -32601
	codeInvalidParams  = -32602
	codeInternal       = -32603
	codeNotInitialized = -32002
	codeCancelled      = -32800
	codeRequestFailed  = -32803
	cancelledWords     = "cancelled"
)

const (
	methodInitialize = "initialize"
	methodOpen       = "textDocument/didOpen"
	methodChange     = "textDocument/didChange"
	methodClose      = "textDocument/didClose"
	methodSave       = "textDocument/didSave"
	methodWatched    = "workspace/didChangeWatchedFiles"
	jsonRPC          = "2.0"
	jsonRPCKey       = "jsonrpc"
	methodKey        = "method"
)

const (
	flushLimit = 5 * time.Second
	logMethod  = "window/logMessage"
	logWarning = 2
	logInfo    = 3
)

// How long a session that is ending lets a write go on, and then how long it has to stop.
const (
	writeLimit = 10 * time.Minute
	stopGrace  = 30 * time.Second
)

type startedWith struct{}

// ErrNoShutdown is an editor that said exit without shutdown first.
var ErrNoShutdown = errors.New("the editor sent exit without shutdown")

// Error is a failed request, as the editor is told of it.
type Error struct {
	Message string `json:"message"`
	Code    int    `json:"code"`
}

func (e *Error) Error() string { return e.Message }

// Handler answers one request. Its context ends when the editor cancels.
type Handler func(ctx context.Context, params json.RawMessage) (any, error)

// Server is one session with one editor.
type Server struct {
	life         context.Context //nolint:containedctx // the life of the session
	out          io.Writer
	quit         context.CancelFunc
	open         map[string]Document
	running      map[*context.CancelFunc]string
	edits        map[string]int
	projectDir   func(string) string
	shared       *state
	Capabilities map[string]any
	leave        chan struct{}
	sent         chan struct{}
	Requests     map[string]Handler
	version      string
	hub          Connect
	proofState   func(context.Context, string, Position) string
	judged       func(context.Context, Place) map[string]bool
	// toml is what rtly.toml's support holds, which the package views read.
	toml       *tomlFeature
	keeps      *recorder
	antt       *anttProxy
	format     *rtFormatter
	offlineWas string
	encoding   Encoding
	Child      Child
	Listeners  []func(method, path string)
	Configured []func()
	// Starting runs beside the first messages, and Ending once the last work is done.
	Starting []func(context.Context)
	Ending   []func()
	features []Feature
	// stops holds what ends the work behind each progress token.
	stops       sync.Map
	pending     [][]byte
	folders     []string
	work        sync.WaitGroup
	closing     sync.WaitGroup
	leaveAfter  time.Duration
	leaving     sync.Once
	mu          sync.Mutex
	stopped     bool
	watches     bool
	rehints     bool
	said        editorTrust
	reminded    atomic.Bool
	walked      atomic.Bool
	relens      bool
	retoken     bool
	previews    bool
	ownSnippets bool
	initialized bool
	progresses  bool
}

// New gives a server. projectDir gives the folder of the project that a folder is in.
func New(version string, child Child, projectDir func(string) string) *Server {
	full := map[string]any{"openClose": true, "change": 1, "save": map[string]any{}}
	leave := make(chan struct{})
	child.leave, child.grace = leave, stopGrace

	server := &Server{
		Requests:     map[string]Handler{},
		Capabilities: map[string]any{"textDocumentSync": full},
		projectDir:   projectDir,
		open:         map[string]Document{},
		running:      map[*context.CancelFunc]string{},
		edits:        map[string]int{},
		life:         context.Background(),
		quit:         func() {},
		out:          io.Discard,
		leave:        leave,
		sent:         nil,
		keeps:        nil,
		pending:      nil,
		hub:          nil,
		format:       nil,
		proofState:   nil,
		judged:       nil,
		leaving:      sync.Once{},
		leaveAfter:   writeLimit,
		Child:        child,
		version:      version,
		offlineWas:   os.Getenv(agent.OfflineEnv),
		encoding:     UTF16,
		Listeners:    nil,
		Configured:   nil,
		Starting:     nil,
		Ending:       nil,
		features:     nil,
		folders:      nil,
		mu:           sync.Mutex{},
		work:         sync.WaitGroup{},
		closing:      sync.WaitGroup{},
		initialized:  false,
		progresses:   false,
		stops:        sync.Map{},
		stopped:      false,
		watches:      false,
		rehints:      false,
		relens:       false,
		retoken:      false,
		previews:     false,
		ownSnippets:  false,
		shared:       newState(),
		toml:         nil,
		antt:         nil,
		said:         trustUnsaid,
		reminded:     atomic.Bool{},
		walked:       atomic.Bool{},
	}
	server.Child.env = server.childEnv

	return server
}

// Document is an open file that the server answers for. With the context of a request it is
// as it was when the request came.
func (s *Server) Document(ctx context.Context, uri string) (Document, bool) {
	doc, ok := s.documents(ctx)[uri]

	return doc, ok
}

// Encoding is how positions count, as agreed with the editor.
func (s *Server) Encoding() Encoding {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.encoding
}

// ProjectDir is the project folder of a file or folder.
func (s *Server) ProjectDir(uri string) (string, bool) {
	path, ok := PathOf(uri)
	if !ok {
		return "", false
	}

	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		path = filepath.Dir(path)
	}

	return s.projectDir(path), true
}

type message struct {
	Method string          `json:"method"`
	ID     json.RawMessage `json:"id"`
	Params json.RawMessage `json:"params"`
}

// Serve reads the editor's messages until exit, the end of its input or the end of ctx.
func (s *Server) Serve(ctx context.Context, input io.Reader, output io.Writer) error {
	s.out = output
	ctx, stop := context.WithCancel(ctx)
	s.life, s.quit = context.WithCancel(ctx)
	s.wire()

	defer s.flush()
	defer s.closing.Wait()
	defer s.end()
	defer s.work.Wait()
	defer s.leaveLater()
	defer stop()

	for _, start := range s.Starting {
		s.work.Go(func() {
			defer s.rescue(nil)

			start(ctx)
		})
	}

	bodies := make(chan []byte)
	failed := make(chan error, 1)

	go read(ctx, bufio.NewReader(input), bodies, failed)

	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-failed:
			if errors.Is(err, io.EOF) {
				return nil
			}

			return err
		case body := <-bodies:
			var got message

			err := json.Unmarshal(body, &got)
			if err != nil {
				s.reply(json.RawMessage("null"), nil, &Error{Code: codeParse, Message: err.Error()})

				continue
			}

			if got.Method == "exit" {
				if s.stopped {
					return nil
				}

				return ErrNoShutdown
			}

			s.take(ctx, &got)
		}
	}
}

func read(ctx context.Context, in *bufio.Reader, bodies chan<- []byte, failed chan<- error) {
	headers := textproto.NewReader(in)

	for {
		body, err := readBody(in, headers)
		if err != nil {
			failed <- err

			return
		}

		select {
		case bodies <- body:
		case <-ctx.Done():
			return
		}
	}
}

func readBody(input io.Reader, headers *textproto.Reader) ([]byte, error) {
	header, err := headers.ReadMIMEHeader()
	if err != nil {
		return nil, fmt.Errorf("reading a header: %w", err)
	}

	length, err := strconv.ParseInt(header.Get("Content-Length"), 10, 64)
	if err != nil {
		return nil, fmt.Errorf("reading Content-Length: %w", err)
	}

	body, err := io.ReadAll(io.LimitReader(input, length))
	if err == nil && int64(len(body)) != length {
		err = io.ErrUnexpectedEOF
	}

	if err != nil {
		return nil, fmt.Errorf("reading a message: %w", err)
	}

	return body, nil
}

// Notify sends the editor a notification.
func (s *Server) Notify(method string, params any) {
	if s.merged(method, params) {
		return
	}

	s.send(map[string]any{jsonRPCKey: jsonRPC, methodKey: method, "params": params})
}

func (s *Server) send(value any) {
	body, err := json.Marshal(value)
	if err != nil {
		return
	}

	body = visible(body)

	s.mu.Lock()
	defer s.mu.Unlock()

	frame := append(fmt.Appendf(nil, "Content-Length: %d\r\n\r\n", len(body)), body...)
	s.pending = append(s.pending, frame)

	if s.sent == nil {
		s.sent = make(chan struct{})

		go s.write()
	}
}

// write sends what is pending, so that an editor which stops reading holds up nothing else.
func (s *Server) write() {
	for {
		s.mu.Lock()

		if len(s.pending) == 0 {
			close(s.sent)
			s.sent = nil
			s.mu.Unlock()

			return
		}

		frame := s.pending[0]
		s.pending = s.pending[1:]
		s.mu.Unlock()

		_, _ = s.out.Write(frame) //nolint:errcheck // a broken pipe ends the input too
	}
}

func (s *Server) flush() {
	s.mu.Lock()
	sent := s.sent
	s.mu.Unlock()

	if sent == nil {
		return
	}

	select {
	case <-sent:
	case <-time.After(flushLimit):
	}
}

func (s *Server) leaveLater() {
	s.leaving.Do(func() {
		time.AfterFunc(s.leaveAfter, func() { close(s.leave) })
	})
}

func (s *Server) reply(id json.RawMessage, result any, failure *Error) {
	answer := map[string]any{jsonRPCKey: jsonRPC, "id": id}
	if failure != nil {
		answer["error"] = failure
	} else {
		answer["result"] = result
	}

	s.send(answer)
}

func (s *Server) take(ctx context.Context, got *message) {
	defer s.rescue(nil)

	switch {
	case got.Method == "":
		// The answer to a request of the server's own.
	case got.ID == nil:
		if s.initialized && !s.stopped {
			s.notified(got)
		}
	case s.stopped:
		s.reply(
			got.ID,
			nil,
			&Error{Code: codeInvalidRequest, Message: "the server is shutting down"},
		)
	case got.Method == methodInitialize:
		s.initialize(got)
	case !s.initialized:
		s.reply(got.ID, nil, &Error{Code: codeNotInitialized, Message: "initialize comes first"})
	case got.Method == "shutdown":
		s.shutdown(got.ID)
	default:
		s.request(ctx, got)
	}
}

func (s *Server) shutdown(request json.RawMessage) {
	s.stopped = true
	s.leaveLater()
	s.quit()

	s.mu.Lock()
	for cancel := range s.running {
		(*cancel)()
	}
	s.mu.Unlock()

	s.closing.Go(func() {
		s.work.Wait()
		s.reply(request, nil, nil)
	})
}

func (s *Server) request(ctx context.Context, got *message) {
	handler, ok := s.Requests[got.Method]
	if !ok {
		s.reply(got.ID, nil, &Error{Code: codeNoMethod, Message: "unknown method " + got.Method})

		return
	}

	ctx, cancel := context.WithCancel(context.WithValue(ctx, startedWith{}, s.documents(ctx)))
	key, params := string(got.ID), got.Params

	s.mu.Lock()
	s.running[&cancel] = key
	s.mu.Unlock()

	s.work.Go(func() {
		defer cancel()

		var (
			result any
			err    error
		)

		func() {
			defer s.rescue(&err)

			result, err = handler(ctx, params)
		}()

		s.mu.Lock()
		delete(s.running, &cancel)
		s.mu.Unlock()

		s.reply(json.RawMessage(key), result, failureOf(ctx, err))
	})
}

func failureOf(ctx context.Context, err error) *Error {
	var failure *Error

	switch {
	case err == nil:
		return nil
	case errors.As(err, &failure):
		return failure
	case ctx.Err() != nil:
		return &Error{Code: codeCancelled, Message: cancelledWords}
	default:
		return &Error{Code: codeInternal, Message: err.Error()}
	}
}

type initializeParams struct {
	InitializationOptions json.RawMessage    `json:"initializationOptions"`
	ClientInfo            json.RawMessage    `json:"clientInfo"`
	RootURI               string             `json:"rootUri"`
	WorkspaceFolders      []workspaceFolder  `json:"workspaceFolders"`
	Capabilities          clientCapabilities `json:"capabilities"`
}

type clientCapabilities struct {
	Workspace workspaceCapabilities `json:"workspace"`
	General   generalCapabilities   `json:"general"`
	Window    windowCapabilities    `json:"window"`
}

type windowCapabilities struct {
	WorkDoneProgress bool `json:"workDoneProgress"`
}

type generalCapabilities struct {
	PositionEncodings []Encoding `json:"positionEncodings"`
}

type workspaceCapabilities struct {
	WorkspaceEdit         editCapabilities  `json:"workspaceEdit"`
	DidChangeWatchedFiles watchCapabilities `json:"didChangeWatchedFiles"`
	InlayHint             hintCapabilities  `json:"inlayHint"`
	CodeLens              hintCapabilities  `json:"codeLens"`
	SemanticTokens        hintCapabilities  `json:"semanticTokens"`
}

type annotationSupport struct{}

type editCapabilities struct {
	ChangeAnnotationSupport *annotationSupport `json:"changeAnnotationSupport"`
	DocumentChanges         bool               `json:"documentChanges"`
}

type hintCapabilities struct {
	RefreshSupport bool `json:"refreshSupport"`
}

type watchCapabilities struct {
	DynamicRegistration bool `json:"dynamicRegistration"`
}

func (s *Server) initialize(got *message) {
	var params initializeParams

	err := json.Unmarshal(got.Params, &params)

	switch {
	case s.initialized:
		s.reply(got.ID, nil, &Error{Code: codeInvalidRequest, Message: "already initialized"})

		return
	case err != nil:
		s.reply(got.ID, nil, &Error{Code: codeInvalidParams, Message: err.Error()})

		return
	default:
	}

	s.initialized = true

	nameEditor(params.ClientInfo, params.InitializationOptions)
	s.ownSnippets = bringsSnippets(params.InitializationOptions)

	s.watches = params.Capabilities.Workspace.DidChangeWatchedFiles.DynamicRegistration
	s.rehints = params.Capabilities.Workspace.InlayHint.RefreshSupport
	s.relens = params.Capabilities.Workspace.CodeLens.RefreshSupport
	s.retoken = params.Capabilities.Workspace.SemanticTokens.RefreshSupport
	s.progresses = params.Capabilities.Window.WorkDoneProgress

	edits := params.Capabilities.Workspace.WorkspaceEdit
	s.previews = edits.DocumentChanges && edits.ChangeAnnotationSupport != nil

	opened := params.WorkspaceFolders
	if len(opened) == 0 {
		opened = []workspaceFolder{{URI: params.RootURI}}
	}

	s.changeFolders(folderChange{Added: opened, Removed: nil})

	s.agree(params.Capabilities.General.PositionEncodings)
	s.Capabilities["positionEncoding"] = s.Encoding()
	s.reply(got.ID, map[string]any{
		"capabilities": s.Capabilities,
		"serverInfo":   map[string]any{"name": DiagnosticName, "version": s.version},
	}, nil)
	s.settings(params.InitializationOptions)
	s.trust(params.InitializationOptions)
}

// background runs work that no request waits for. Serve returns after it.
func (s *Server) background(run func(context.Context)) {
	life := s.life
	s.work.Go(func() {
		defer s.rescue(nil)

		run(life)
	})
}

// hints reports whether the editor can be asked to read its hints again.
func (s *Server) hints() bool { return s.rehints }

// agree takes the first encoding of the editor's, which lists them by preference.
func (s *Server) agree(offered []Encoding) {
	first := slices.IndexFunc(
		offered,
		func(one Encoding) bool { return one == UTF8 || one == UTF16 },
	)
	if first < 0 {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.encoding = offered[first]
}

// A setting of the wrong type gives the default, since an error would leave the editor without
// a server.
func (s *Server) settings(raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}

	var given Settings

	value := s.offlineWas
	kept, object := s.sound(raw)

	if object && json.Unmarshal(kept.raw, &given) == nil {
		s.choose(kept.raw)

		if given.Offline == nil && !slices.ContainsFunc(kept.wrong, isOffline) {
			return
		}

		if given.Offline != nil && *given.Offline {
			value = "1"
		}
	}

	_ = os.Setenv(agent.OfflineEnv, value) //nolint:errcheck // a fixed name
}

func isOffline(name string) bool { return strings.EqualFold(name, "offline") }

type notification struct {
	Settings       changedSettings `json:"settings"`
	TextDocument   textDocument    `json:"textDocument"`
	ID             json.RawMessage `json:"id"`
	Token          json.RawMessage `json:"token"`
	ContentChanges []contentChange `json:"contentChanges"`
	Changes        []fileChange    `json:"changes"`
	Event          folderChange    `json:"event"`
}

type changedSettings struct {
	Rattlery json.RawMessage `json:"rattlery"`
}

type textDocument struct {
	URI     string `json:"uri"`
	Text    string `json:"text"`
	Version int    `json:"version"`
}

type contentChange struct {
	Text string `json:"text"`
}

type fileChange struct {
	URI string `json:"uri"`
}

// notified handles a notification. One it does not know is left alone, as the protocol asks.
func (s *Server) notified(got *message) {
	var params notification

	if len(got.Params) > 0 && json.Unmarshal(got.Params, &params) != nil {
		return
	}

	switch got.Method {
	case "initialized":
		s.watch()
	case "$/cancelRequest", "window/workDoneProgress/cancel":
		s.cancel(string(params.ID))
		s.stop(tokenKey(params.Token))
	case "workspace/didChangeConfiguration":
		s.distrust(params.Settings.Rattlery)
		s.settings(params.Settings.Rattlery)
	case methodFolders:
		s.changeFolders(params.Event)
	case methodWatched:
		s.changedOnDisk(params.Changes)
	case methodOpen, methodChange, methodClose, methodSave:
		s.sync(got.Method, &params)
	default:
	}
}

func (s *Server) cancel(request string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for cancel, id := range s.running {
		if id == request {
			(*cancel)()
		}
	}
}

func (s *Server) end() {
	for _, one := range s.Ending {
		one()
	}
}

// tokenKey is what a progress token, a number or a string, is kept under.
func tokenKey(raw json.RawMessage) string {
	var text string

	if json.Unmarshal(raw, &text) == nil {
		return text
	}

	return string(raw)
}

func (s *Server) stop(token string) {
	if found, ok := s.stops.Load(token); ok {
		if end, is := found.(context.CancelFunc); is {
			end()
		}
	}
}

func (s *Server) changedOnDisk(changes []fileChange) {
	for _, change := range changes {
		if path, ok := PathOf(change.URI); ok && (served(path) || goals.Reads(path)) {
			s.tell(methodWatched, path)
		}
	}
}

func (s *Server) sync(method string, params *notification) {
	uri := params.TextDocument.URI

	path, ok := PathOf(uri)
	if !ok || !served(path) {
		return
	}

	s.mu.Lock()
	doc, known := s.open[uri]

	switch {
	case method == methodOpen:
		s.open[uri] = Document{
			URI:     uri,
			Path:    path,
			Text:    params.TextDocument.Text,
			Version: params.TextDocument.Version,
		}
	case method == methodClose:
		delete(s.open, uri)
	case method == methodChange && known && len(params.ContentChanges) > 0:
		doc.Text = params.ContentChanges[len(params.ContentChanges)-1].Text
		doc.Version = params.TextDocument.Version
		s.open[uri] = doc
	default:
	}
	s.mu.Unlock()

	s.tell(method, path)
}

func (s *Server) tell(method, path string) {
	for _, listener := range s.Listeners {
		listener(method, path)
	}
}

func (s *Server) watch() {
	if !s.watches {
		return
	}

	patterns := []string{
		"**/rtly.toml", "**/rtly.lock", "**/*" + RattleExtension, "**/*" + anttExtension,
		"**/" + buildName, "**/" + moduleName, "**/BUILD", "**/*.bzl", "**/*.bazelrc",
		"**/.bazelversion", "**/antt-project.json", "**/rtly.json",
	}
	watchers := make([]map[string]string, 0, len(patterns))

	for _, pattern := range patterns {
		watchers = append(watchers, map[string]string{"globPattern": pattern})
	}

	s.send(map[string]any{
		jsonRPCKey: jsonRPC, "id": "rtly-watch", methodKey: "client/registerCapability",
		"params": map[string]any{"registrations": []map[string]any{{
			"id": "rtly-watch", methodKey: methodWatched,
			"registerOptions": map[string]any{"watchers": watchers},
		}}},
	})
}

func (s *Server) documents(ctx context.Context) map[string]Document {
	if started, ok := ctx.Value(startedWith{}).(map[string]Document); ok {
		return started
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	return maps.Clone(s.open)
}
