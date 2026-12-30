package lsp

import (
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/lock"
)

// The requests of the protocol that names answer.
const (
	methodDefinition  = "textDocument/definition"
	methodDeclaration = "textDocument/declaration"
	methodTypeOf      = "textDocument/typeDefinition"
	methodImpls       = "textDocument/implementation"
	methodReferences  = "textDocument/references"
	methodHighlight   = "textDocument/documentHighlight"
	methodPrepare     = "textDocument/prepareCallHierarchy"
	methodIncoming    = "callHierarchy/incomingCalls"
	methodOutgoing    = "callHierarchy/outgoingCalls"
	methodSymbols     = "workspace/symbol"
)

const (
	installed   = "/.rtly/pkgs/"
	mostSymbols = 500
)

// place is a Location that also says when the name is not certain.
type place struct {
	URI       string `json:"uri"`
	Certainty string `json:"certainty,omitempty"`
	Range     Range  `json:"range"`
}

type symbol struct {
	Name          string `json:"name"`
	ContainerName string `json:"containerName,omitempty"`
	Location      place  `json:"location"`
	Kind          int    `json:"kind"`
}

type callItem struct {
	Name           string `json:"name"`
	Detail         string `json:"detail,omitempty"`
	URI            string `json:"uri"`
	Range          Range  `json:"range"`
	SelectionRange Range  `json:"selectionRange"`
	Kind           int    `json:"kind"`
}

type incoming struct {
	FromRanges []Range  `json:"fromRanges"`
	From       callItem `json:"from"`
}

type outgoing struct {
	FromRanges []Range  `json:"fromRanges"`
	To         callItem `json:"to"`
}

type nameParams struct {
	TextDocument textDocument `json:"textDocument"`
	Query        string       `json:"query"`
	Item         callItem     `json:"item"`
	Position     Position     `json:"position"`
	Context      nameContext  `json:"context"`
}

type nameContext struct {
	IncludeDeclaration bool `json:"includeDeclaration"`
}

// navigator answers from the names of each project that has a file open.
type navigator struct {
	server   *Server
	projects map[string]*ide.Project
	mu       sync.Mutex
}

// registerNames adds everything that rests on knowing what a name means.
func registerNames(server *Server) {
	names := &navigator{server: server, projects: map[string]*ide.Project{}, mu: sync.Mutex{}}

	for _, name := range []string{
		"definitionProvider", "declarationProvider", "typeDefinitionProvider",
		"implementationProvider", "referencesProvider", "documentHighlightProvider",
		"callHierarchyProvider", "workspaceSymbolProvider",
	} {
		server.Capabilities[name] = true
	}

	server.Listeners = append(server.Listeners, names.follow)
	server.Register(Feature{
		Job:      Navigate,
		Langs:    []string{LanguageRattle, LanguageAntt},
		Hover:    hoverName,
		Complete: nil,
		Actions:  nil,
		Lenses:   nil,
		Hints:    nil,
		Changed:  nil,
		Commands: nil,
		Views:    nil,
		Requests: map[string]Handler{
			methodDefinition:  names.at(names.definitions),
			methodDeclaration: names.at(names.definitions),
			methodTypeOf:      names.at(names.types),
			methodImpls:       names.at(names.implementations),
			methodReferences:  names.at(names.references),
			methodHighlight:   names.at(names.highlights),
			methodPrepare:     names.at(names.prepare),
			methodIncoming:    names.calls(names.incoming),
			methodOutgoing:    names.calls(names.outgoing),
			methodSymbols:     names.symbols,
		},
	})
}

// project is the one a file or folder belongs to. An installed package belongs to the project
// that installed it.
func (n *navigator) project(path string) *ide.Project {
	dir, _, inside := strings.Cut(filepath.ToSlash(path), installed)
	if !inside {
		dir = n.server.projectDir(filepath.Dir(path))
	}

	dir = filepath.Clean(dir)

	n.mu.Lock()
	defer n.mu.Unlock()

	if found := n.projects[dir]; found != nil {
		return found
	}

	made := ide.Open(dir)
	n.projects[dir] = made
	n.server.background(
		func(ctx context.Context) {
			read, err := made.Wait(ctx)
			if err == nil {
				read.Prepare()
			}
		},
	)

	return made
}

func (n *navigator) follow(method, path string) {
	if ext := filepath.Ext(path); ext != RattleExtension && ext != ".antt" &&
		filepath.Base(path) != lock.FileName {
		return
	}

	project := n.project(path)

	switch method {
	case methodOpen, methodChange:
		for _, doc := range n.server.documents(context.Background()) {
			if doc.Path == path {
				project.Edit(path, doc.Text)
			}
		}
	case methodClose:
		project.Close(path)
	default:
		project.Changed(path)
	}
}

// spotted is one request at a word: what was read, and where.
type spotted struct {
	now    *ide.Snapshot
	params *nameParams
	path   string
	offset int
}

func (n *navigator) read(ctx context.Context, path string) (*ide.Snapshot, error) {
	now, err := n.project(path).Wait(ctx) //nolint:contextcheck // the first read outlives it
	if err != nil {
		return nil, &Error{Code: codeInternal, Message: err.Error()}
	}

	return now, nil
}

func decode(raw json.RawMessage) (*nameParams, error) {
	params := new(nameParams)

	err := json.Unmarshal(raw, params)
	if err != nil {
		return nil, &Error{Code: codeInvalidParams, Message: err.Error()}
	}

	return params, nil
}

func (n *navigator) at(answer func(*spotted) any) Handler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		params, err := decode(raw)
		if err != nil {
			return nil, err
		}

		doc, open := n.server.Document(ctx, params.TextDocument.URI)
		if !open {
			return nil, nil
		}

		now, err := n.read(ctx, doc.Path)
		if err != nil {
			return nil, err
		}

		return answer(&spotted{
			now: now, path: doc.Path, params: params,
			offset: doc.Offset(params.Position, n.server.Encoding()),
		}), nil
	}
}

// lines turns offsets of one snapshot into positions without reading a file from its start.
type lines struct {
	now      *ide.Snapshot
	starts   map[string][]int
	encoding Encoding
}

func (n *navigator) lines(now *ide.Snapshot) *lines {
	return &lines{now: now, starts: map[string][]int{}, encoding: n.server.Encoding()}
}

func (l *lines) position(path string, offset int) Position {
	file := l.now.File(path)
	if file == nil {
		return Position{Line: 0, Character: 0}
	}

	starts, known := l.starts[path]
	if !known {
		starts = []int{0}

		for index := range len(file.Text) {
			char := file.Text[index]
			if char == '\n' || char == '\r' && !strings.HasPrefix(file.Text[index+1:], "\n") {
				starts = append(starts, index+1)
			}
		}

		l.starts[path] = starts
	}

	line, exact := slices.BinarySearch(starts, offset)
	if !exact {
		line--
	}

	doc := Document{URI: "", Path: path, Text: file.Text[starts[line]:], Version: 0}

	return Position{Line: line, Character: doc.Position(offset-starts[line], l.encoding).Character}
}

func (l *lines) span(path string, at ide.Span) Range {
	return Range{Start: l.position(path, at.Start), End: l.position(path, at.End)}
}

func doubt(sure ide.Certainty) string {
	return map[ide.Certainty]string{ide.Likely: "likely", ide.Unknown: "unknown"}[sure]
}

func (l *lines) place(path string, at ide.Span, sure ide.Certainty) place {
	return place{
		URI: fileURI(path), Certainty: doubt(sure), Range: l.span(path, at),
	}
}

func (n *navigator) places(now *ide.Snapshot, found []ide.Target) []place {
	lines := n.lines(now)
	out := make([]place, 0, len(found))

	for index := range found {
		one := &found[index]
		out = append(out, lines.place(one.File, one.Item.At, one.Sure))
	}

	return out
}

func (n *navigator) definitions(spot *spotted) any {
	return n.places(spot.now, spot.now.At(spot.path, spot.offset))
}

func (n *navigator) types(spot *spotted) any {
	return n.places(spot.now, spot.now.TypeOf(spot.path, spot.offset))
}

func (n *navigator) implementations(spot *spotted) any {
	var out []ide.Target

	found := spot.now.At(spot.path, spot.offset)
	for index := range found {
		others := spot.now.Implementations(found[index])
		for other := range others {
			others[other].Sure = max(others[other].Sure, found[index].Sure)
		}

		out = append(out, others...)
	}

	return n.places(spot.now, out)
}

func (n *navigator) references(spot *spotted) any {
	lines := n.lines(spot.now)
	out := []place{}
	seen := map[Location]bool{}
	add := func(one place) {
		key := Location{URI: one.URI, Range: one.Range}
		if !seen[key] {
			seen[key] = true

			out = append(out, one)
		}
	}

	found := spot.now.At(spot.path, spot.offset)
	for index := range found {
		one := &found[index]
		if spot.params.Context.IncludeDeclaration {
			add(lines.place(one.File, one.Item.At, one.Sure))
		}

		for _, ref := range spot.now.References(*one) {
			add(lines.place(ref.File, ref.At, max(ref.Sure, one.Sure)))
		}
	}

	return out
}

func (n *navigator) highlights(spot *spotted) any {
	lines := n.lines(spot.now)
	seen := map[ide.Span]bool{}

	found := spot.now.At(spot.path, spot.offset)
	for index := range found {
		if found[index].File == spot.path {
			seen[found[index].Item.At] = true
		}

		for _, ref := range spot.now.References(found[index]) {
			if ref.File == spot.path {
				seen[ref.At] = true
			}
		}
	}

	out := make([]map[string]Range, 0, len(seen))
	for _, at := range slices.SortedFunc(maps.Keys(seen), func(one, other ide.Span) int {
		return one.Start - other.Start
	}) {
		out = append(out, map[string]Range{"range": lines.span(spot.path, at)})
	}

	return out
}

// The protocol's numbers for the kinds of a symbol.
const (
	symbolModule     = 2
	symbolAlias      = 5
	symbolField      = 8
	symbolEnum       = 10
	symbolTrait      = 11
	symbolFunction   = 12
	symbolVariable   = 13
	symbolConstant   = 14
	symbolEnumMember = 22
	symbolStruct     = 23
)

func symbolKind(kind ide.Kind) int {
	numbers := map[ide.Kind]int{
		ide.Func: symbolFunction, ide.Struct: symbolStruct, ide.Enum: symbolEnum,
		ide.Variant: symbolEnumMember, ide.Field: symbolField, ide.Trait: symbolTrait,
		ide.Module: symbolModule, ide.Const: symbolConstant, ide.Alias: symbolAlias,
		ide.Macro: symbolFunction, ide.Spec: symbolFunction, ide.Lemma: symbolFunction,
		ide.Proof: symbolFunction, ide.Param: symbolVariable, ide.Local: symbolVariable,
	}

	return numbers[kind]
}

// item is how the call hierarchy shows a declaration.
func (l *lines) item(found *ide.Target) callItem {
	detail := found.Item.Signature
	if found.Sure != ide.Exact {
		detail = "not certain: " + detail
	}

	return callItem{
		Name:   found.Item.Path,
		Detail: detail,
		URI:    fileURI(found.File),
		Kind:   symbolKind(found.Item.Kind),
		Range: l.span(
			found.File,
			found.Item.Whole,
		),
		SelectionRange: l.span(found.File, found.Item.At),
	}
}

func (n *navigator) prepare(spot *spotted) any {
	lines := n.lines(spot.now)
	out := []callItem{}

	found := spot.now.At(spot.path, spot.offset)
	callable := []ide.Kind{ide.Func, ide.Spec, ide.Lemma, ide.Proof, ide.Macro}

	for index := range found {
		if slices.Contains(callable, found[index].Item.Kind) {
			out = append(out, lines.item(&found[index]))
		}
	}

	return out
}

// calls finds the declaration of an item again, which need not be in an open file.
func (n *navigator) calls(answer func(*ide.Snapshot, *ide.Target) any) Handler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		params, err := decode(raw)
		if err != nil {
			return nil, err
		}

		path, ok := PathOf(params.Item.URI)
		if !ok {
			return nil, &Error{Code: codeInvalidParams, Message: "the item names no file"}
		}

		now, err := n.read(ctx, path)
		if err != nil {
			return nil, err
		}

		file := now.File(path)
		if file == nil {
			return nil, nil
		}

		doc := Document{URI: params.Item.URI, Path: path, Text: file.Text, Version: 0}
		found := now.At(path, doc.Offset(params.Item.SelectionRange.Start, n.server.Encoding()))

		if len(found) == 0 {
			return nil, nil
		}

		return answer(now, &found[0]), nil
	}
}

// grouped keeps the order in which each declaration first appears.
func (l *lines) grouped(
	calls []ide.Call, other func(*ide.Call) *ide.Target, file func(*ide.Call) string,
) ([]callItem, [][]Range) {
	items, ranges := []callItem{}, [][]Range{}
	slots := map[Location]int{}

	for index := range calls {
		call := &calls[index]
		found := other(call)
		start := Position{Line: found.Item.At.Start, Character: 0}
		key := Location{URI: found.File, Range: Range{Start: start, End: start}}

		slot, known := slots[key]
		if !known {
			slot = len(items)
			slots[key] = slot

			items, ranges = append(items, l.item(found)), append(ranges, nil)
		}

		ranges[slot] = append(ranges[slot], l.span(file(call), call.At))
	}

	return items, ranges
}

func (n *navigator) incoming(now *ide.Snapshot, found *ide.Target) any {
	items, ranges := n.lines(now).grouped(now.Callers(*found),
		func(call *ide.Call) *ide.Target { return &call.From },
		func(call *ide.Call) string { return call.From.File })
	out := make([]incoming, len(items))

	for index := range items {
		out[index] = incoming{From: items[index], FromRanges: ranges[index]}
	}

	return out
}

func (n *navigator) outgoing(now *ide.Snapshot, found *ide.Target) any {
	items, ranges := n.lines(now).grouped(now.Calls(*found),
		func(call *ide.Call) *ide.Target { return &call.To },
		func(call *ide.Call) string { return call.From.File })
	out := make([]outgoing, len(items))

	for index := range items {
		out[index] = outgoing{To: items[index], FromRanges: ranges[index]}
	}

	return out
}

// symbols searches every project that was read, or the folders of the editor before that.
func (n *navigator) symbols(ctx context.Context, raw json.RawMessage) (any, error) {
	params, err := decode(raw)
	if err != nil {
		return nil, err
	}

	n.mu.Lock()
	open := slices.Sorted(maps.Keys(n.projects))
	n.mu.Unlock()

	if len(open) == 0 {
		n.server.mu.Lock()
		open = slices.Clone(n.server.folders)
		n.server.mu.Unlock()
	}

	out := []symbol{}

	for _, dir := range open {
		now, err := n.read(ctx, filepath.Join(dir, "rtly.toml"))
		if err != nil {
			return nil, err
		}

		lines := n.lines(now)

		symbols := now.Symbols(params.Query, mostSymbols-len(out))
		for index := range symbols {
			found := &symbols[index]
			out = append(out, symbol{
				Name: found.Item.Name, ContainerName: found.Item.Container,
				Kind:     symbolKind(found.Item.Kind),
				Location: lines.place(found.File, found.Item.At, found.Sure),
			})
		}

		if len(out) >= mostSymbols {
			break
		}
	}

	return out, nil
}

// hover warns when the word could name something else.
func hoverName(_ context.Context, asked Place) string { //nolint:gocritic // Feature.Hover
	if asked.Now == nil {
		return ""
	}

	found := asked.Now.At(asked.Doc.Path, asked.Offset)
	if len(found) == 0 || found[0].Sure == ide.Exact {
		return ""
	}

	if found[0].Sure == ide.Likely {
		return "Not certain: likely `" + found[0].Item.Path + "`, the only match by name."
	}

	return "Not certain: several declarations have this name."
}
