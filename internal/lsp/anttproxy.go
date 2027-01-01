package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"

	"github.com/rattlery/rtly/internal/anttlsp"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/pkgdir"
)

const (
	sourceAntt     = "antt"
	methodFormat   = "textDocument/formatting"
	outsideProject = "NoModule"
	tokenWords     = 5
	documentKey    = "textDocument"
	versionKey     = "version"
)

// anttProxy passes .antt documents on to `antt lsp` while it runs.
type anttProxy struct {
	server  *Server
	client  *anttlsp.Client
	command func(ctx context.Context, args ...string) (*exec.Cmd, error)
	holes   map[string][]Range
	fed     map[string]Document
	outside map[string]bool
	started int
	mu      sync.Mutex
	down    bool
}

func registerAntt(server *Server) {
	server.antt = &anttProxy{
		server: server, client: nil, command: anttCommand, fed: map[string]Document{},
		holes: map[string][]Range{}, outside: map[string]bool{}, started: 0, mu: sync.Mutex{},
		down: false,
	}
	server.Register(Feature{
		Hover:    nil,
		Complete: nil,
		Actions:  server.antt.actions,
		Lenses:   nil,
		Hints:    nil,
		Changed:  nil,
		Requests: nil,
		Commands: map[string]Handler{
			commandType:   server.antt.tell,
			commandNormal: server.antt.tell,
		},
		Views: nil,
		Langs: []string{LanguageAntt},
		Job:   Type,
	})
}

func anttCommand(ctx context.Context, args ...string) (*exec.Cmd, error) {
	program, err := claims.Antt()
	if err != nil {
		return nil, fmt.Errorf("antt: %w", err)
	}

	//nolint:gosec // the antt of the pinned toolchain, else the user's own
	return exec.CommandContext(ctx, program, args...), nil
}

// wire runs after every feature has its methods, since antt answers instead of them.
func (p *anttProxy) wire() {
	server := p.server
	server.Listeners = append(server.Listeners, p.follow)
	server.Requests[methodHover] = p.withGoals(
		p.instead(methodHover, server.Requests[methodHover]),
	)
	server.Requests[methodDefinition] = p.instead(
		methodDefinition,
		server.Requests[methodDefinition],
	)
	server.Requests[methodTokens] = p.instead(methodTokens, server.Requests[methodTokens])
	server.Requests[methodFormat] = p.instead(methodFormat, server.Requests[methodFormat])
	server.Capabilities["documentFormattingProvider"] = true
	server.Capabilities["definitionProvider"] = true

	p.widenLegend()
}

func (p *anttProxy) legend() []string {
	provider, found := p.server.Capabilities["semanticTokensProvider"].(map[string]any)
	if !found {
		return nil
	}

	legend, found := provider["legend"].(map[string]any)
	if !found {
		return nil
	}

	types, found := legend["tokenTypes"].([]string)
	if !found {
		return nil
	}

	return types
}

// widenLegend adds the names antt has and we do not. Ours keep their numbers.
func (p *anttProxy) widenLegend() {
	types := p.legend()
	if types == nil {
		return
	}

	types = slices.Clone(types)

	for _, name := range []string{
		"keyword", "comment", "number", "string", "typeParameter", "interval", "cofibration",
		"hole", "operator",
	} {
		if !slices.Contains(types, name) {
			types = append(types, name)
		}
	}

	provider, ok := p.server.Capabilities["semanticTokensProvider"].(map[string]any)
	if !ok {
		return
	}

	if legend, ok := provider["legend"].(map[string]any); ok {
		legend["tokenTypes"] = types
	}
}

// allowed says whether antt may run for a document.
func (p *anttProxy) allowed(doc *Document) bool {
	dir, known := p.server.ProjectDir(doc.URI)

	return known && !p.server.silenced(Look, LanguageAntt) &&
		p.server.trustsDocument(doc.URI) && pkgdir.Strange(dir, "rtly.toml") == ""
}

// revive lets an antt that ended be started again, which only opening or saving a file does.
func (p *anttProxy) revive() {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.down = false
}

// feed gives antt the text of a document and returns the running antt, if any.
func (p *anttProxy) feed(doc *Document) *anttlsp.Client {
	if !p.allowed(doc) {
		p.stop()

		return nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.client == nil && !p.down {
		p.start(filepath.Dir(doc.Path))
	}

	if p.client == nil {
		return nil
	}

	had, known := p.fed[doc.URI]

	switch {
	case !known:
		p.fed[doc.URI] = *doc
		p.client.Notify(methodOpen, map[string]any{documentKey: map[string]any{
			uriField:     doc.URI,
			"languageId": LanguageAntt,
			versionKey:   doc.Version,
			textArg:      doc.Text,
		}})
	case doc.Version > had.Version:
		p.fed[doc.URI] = *doc
		p.client.Notify(methodChange, map[string]any{
			documentKey:      map[string]any{uriField: doc.URI, versionKey: doc.Version},
			"contentChanges": []any{map[string]any{textArg: doc.Text}},
		})
	default:
	}

	return p.client
}

func (p *anttProxy) start(dir string) {
	life := p.server.life
	if life.Err() != nil {
		return
	}

	cmd, err := p.command(life, "lsp", "--stdio")
	if err != nil {
		p.down = true

		return
	}

	cmd.Dir = dir
	cmd.WaitDelay = pipeWait
	noWindow(cmd)

	p.started++
	number := p.started

	client, err := anttlsp.Start(cmd, p.heard, func() { p.gone(number) })
	if err != nil {
		p.down = true

		return
	}

	p.client, p.down = client, false
	p.server.work.Go(func() { <-client.Done() })
}

func (p *anttProxy) stop() {
	p.mu.Lock()
	client := p.client
	p.mu.Unlock()

	if client != nil {
		client.Kill()
		<-client.Done()
		p.gone(p.number())
	}
}

func (p *anttProxy) number() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.started
}

// gone gives every document back to our own answers.
func (p *anttProxy) gone(number int) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if number != p.started || p.client == nil {
		return
	}

	p.client, p.down = nil, true

	for uri := range p.fed {
		p.server.uncover(uri)
		p.server.show(sourceAntt, uri, nil, nil)
	}

	clear(p.fed)
	clear(p.outside)
	clear(p.holes)
	p.server.Refresh("tokens")
}

func (p *anttProxy) follow(method, path string) {
	if langOf(path) != LanguageAntt {
		return
	}

	if method == methodClose {
		p.closed(path)

		return
	}

	doc, open := p.server.opened(path)
	if !open || (method != methodOpen && method != methodChange && method != methodSave) {
		return
	}

	if method != methodChange {
		p.revive()
	}

	client := p.feed(&doc)
	if client != nil && method == methodSave {
		client.Notify(methodSave, map[string]any{documentKey: map[string]any{uriField: doc.URI}})
	}
}

func (p *anttProxy) closed(path string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	for uri := range p.fed {
		if p.fed[uri].Path != path {
			continue
		}

		delete(p.fed, uri)
		delete(p.outside, uri)
		delete(p.holes, uri)
		p.server.uncover(uri)
		p.server.show(sourceAntt, uri, nil, nil)

		if p.client != nil {
			p.client.Notify(methodClose, map[string]any{documentKey: map[string]any{uriField: uri}})
		}
	}
}

// heard takes what antt says of a file's errors. A file outside every antt project stays ours.
func (p *anttProxy) heard(method string, params json.RawMessage) {
	var said struct {
		URI   string           `json:"uri"`
		Found []map[string]any `json:"diagnostics"`
	}

	if method != methodDiagnose || json.Unmarshal(params, &said) != nil {
		return
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if _, known := p.fed[said.URI]; !known {
		return
	}

	outside := slices.ContainsFunc(said.Found, func(one map[string]any) bool {
		return one["code"] == outsideProject
	})
	p.outside[said.URI] = outside
	p.holes[said.URI] = holesOf(said.Found)

	var list []any

	if !outside {
		for _, one := range said.Found {
			list = append(list, p.recode(one, said.URI, UTF16, p.server.Encoding()))
		}
	}

	if outside {
		p.server.uncover(said.URI)
	} else {
		p.server.cover(said.URI)
	}

	p.server.show(sourceAntt, said.URI, list, nil)
}

// text is a file as antt was given it, else as it is on disk. The caller holds p.mu.
func (p *anttProxy) text(uri string) (Document, bool) {
	if doc, known := p.fed[uri]; known {
		return doc, true
	}

	path, ok := PathOf(uri)
	if !ok {
		return Document{URI: "", Path: "", Text: "", Version: 0}, false
	}

	body, err := os.ReadFile(path) //nolint:gosec // a file antt names in a trusted project

	return Document{URI: uri, Path: path, Text: string(body), Version: 0}, err == nil
}

// recode counts every position in value the other way. The caller holds p.mu.
func (p *anttProxy) recode(value any, uri string, from, into Encoding) any {
	if from == into {
		return value
	}

	switch held := value.(type) {
	case []any:
		for index := range held {
			held[index] = p.recode(held[index], uri, from, into)
		}
	case map[string]any:
		return p.recodeObject(held, uri, from, into)
	default:
	}

	return value
}

func (p *anttProxy) recodeObject(held map[string]any, uri string, from, into Encoding) any {
	if place, placed := positionOf(held); placed {
		doc, known := p.text(uri)
		if !known {
			return held
		}

		return doc.Position(doc.Offset(place, from), into)
	}

	for _, key := range []string{uriField, "targetUri"} {
		if named, found := held[key].(string); found {
			uri = named
		}
	}

	for key, one := range held {
		held[key] = p.recode(one, uri, from, into)
	}

	return held
}

func positionOf(held map[string]any) (Position, bool) {
	line, lined := held["line"].(float64)
	character, placed := held["character"].(float64)

	return Position{Line: int(line), Character: int(character)}, lined && placed
}

func (p *anttProxy) unread(uri string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.outside[uri]
}

// instead answers with antt for an .antt document while it runs, and with ours otherwise.
func (p *anttProxy) instead(method string, ours Handler) Handler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		theirs, err := p.ask(ctx, method, raw)

		switch {
		case err != nil:
			return nil, err
		case theirs.given:
			return theirs.result, nil
		case ours == nil:
			return nil, nil
		default:
			return ours(ctx, raw)
		}
	}
}

// request is what an editor asked of an .antt document that antt runs for.
type request struct {
	client *anttlsp.Client
	params map[string]any
	editor Encoding
	doc    Document
}

// passable gives the request to pass on, with its position counted as antt does.
func (p *anttProxy) passable(ctx context.Context, raw json.RawMessage) (*request, bool) {
	var params map[string]any

	var named asked

	if json.Unmarshal(raw, &params) != nil || json.Unmarshal(raw, &named) != nil {
		return nil, false
	}

	doc, open := p.server.Document(ctx, named.TextDocument.URI)
	if !open || langOf(doc.Path) != LanguageAntt {
		return nil, false
	}

	client := p.feed(&doc)
	if client == nil {
		return nil, false
	}

	editor := p.server.Encoding()
	if _, placed := params["position"]; placed {
		params["position"] = doc.Position(doc.Offset(named.Position, editor), UTF16)
	}

	return &request{client: client, params: params, doc: doc, editor: editor}, true
}

// answered is what antt says, which ours then does not have to.
type answered struct {
	result any
	given  bool
}

func nothing() answered { return answered{result: nil, given: false} }

func (p *anttProxy) ask(
	ctx context.Context,
	method string,
	raw json.RawMessage,
) (answered, error) {
	passed, ok := p.passable(ctx, raw)
	if !ok {
		return nothing(), nil
	}

	body, err := passed.client.Call(ctx, method, passed.params)
	if ctx.Err() != nil {
		return nothing(), fmt.Errorf("antt: %w", ctx.Err())
	}

	// antt can say what a name is only in a file of a project.
	ofProject := method == methodHover || method == methodDefinition

	var result any

	if err != nil || (ofProject && p.unread(passed.doc.URI)) ||
		json.Unmarshal(body, &result) != nil {
		return nothing(), nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if method == methodTokens {
		return answered{
			result: p.tokens(result, &passed.doc, passed.client.Legend(), passed.editor),
			given:  true,
		}, nil
	}

	return answered{
		result: p.recode(result, passed.doc.URI, UTF16, passed.editor),
		given:  true,
	}, nil
}

// numbers is nil when antt sent something else.
func numbers(data []any) []int {
	word := make([]int, 0, len(data))

	for _, one := range data {
		number, found := one.(float64)
		if !found {
			return nil
		}

		word = append(word, int(number))
	}

	return word
}

// tokens renumbers antt's token types into our legend and counts as the editor does.
func (p *anttProxy) tokens(result any, doc *Document, theirs []string, editor Encoding) any {
	held, found := result.(map[string]any)
	if !found {
		return result
	}

	data, found := held["data"].([]any)
	if !found {
		return result
	}

	ours := p.legend()
	out := []int{}

	var read, written Position

	for at := 0; at+tokenWords <= len(data); at += tokenWords {
		word := numbers(data[at : at+tokenWords])
		if word == nil {
			return result
		}

		if word[0] > 0 {
			read.Character = 0
		}

		read.Line += word[0]
		read.Character += word[1]

		kind := -1
		if word[3] >= 0 && word[3] < len(theirs) {
			kind = slices.Index(ours, theirs[word[3]])
		}

		if kind < 0 {
			continue
		}

		first := doc.Offset(read, UTF16)
		last := doc.Offset(Position{Line: read.Line, Character: read.Character + word[2]}, UTF16)
		start, end := doc.Position(first, editor), doc.Position(last, editor)

		column := start.Character
		if start.Line == written.Line {
			column -= written.Character
		}

		out = append(out, start.Line-written.Line, column, end.Character-start.Character, kind, 0)
		written = start
	}

	return map[string]any{"data": out}
}
