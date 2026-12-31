package lsp

import (
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	methodHints      = "textDocument/inlayHint"
	methodActions    = "textDocument/codeAction"
	methodCompletion = "textDocument/completion"
	methodDiagnose   = "textDocument/publishDiagnostics"
	methodRehint     = "workspace/inlayHint/refresh"
	uriField         = "uri"
	keyDeps          = "dependencies"
	keyMinTier       = "min_tier"
	freshFor         = time.Hour
)

// Connect gives a client of the hub for the project in dir. Each read takes a new one, so it
// follows the settings.
type Connect func(dir string) (*fetch.Client, error)

type tomlFeature struct {
	server   *Server
	connect  Connect
	projects map[string]*tomlProject
	answers  map[string]*tomlAnswer
	// typed is the last word asked for of each kind.
	typed map[string]string
	// reads bounds the requests to the hub in flight, over all projects.
	reads chan struct{}
	// calls reads the calls of a project, and lost holds what an update takes from them.
	calls *rattle
	lost  sync.Map
	// flagged holds the files that show a mark on a call.
	flagged sync.Map
	rehints int
	mu      sync.Mutex
	// shown says that a package view was asked for, so there is one to read again.
	shown atomic.Bool
	// unread says that a page was answered before its project was read.
	unread atomic.Bool
}

type tomlProject struct {
	facts          *tomlFacts
	running, again bool
}

// ServeToml adds what the server says of rtly.toml: hover, hints, problems, fixes and completion.
func ServeToml(server *Server, connect Connect) {
	feature := new(tomlFeature)
	feature.server, feature.connect = server, server.guarded(connect)
	feature.projects = map[string]*tomlProject{}
	feature.answers = map[string]*tomlAnswer{}
	feature.typed = map[string]string{}
	feature.reads = make(chan struct{}, hubReads)
	feature.calls = newRattle(server, nil)
	server.toml = feature

	server.Capabilities["hoverProvider"] = true
	server.Capabilities["inlayHintProvider"] = true
	server.Capabilities["codeActionProvider"] = true
	server.Capabilities["completionProvider"] = map[string]any{
		"triggerCharacters": []string{`"`, "@", "="},
	}
	server.Requests[methodHover] = tomlHandler(feature.hover)
	server.Requests[methodHints] = tomlHandler(feature.hints)
	server.Requests[methodActions] = tomlHandler(feature.actions)
	server.Requests[methodCompletion] = tomlHandler(feature.complete)
	server.Listeners = append(server.Listeners, feature.heard)
}

type tomlParams struct {
	TextDocument textDocument `json:"textDocument"`
	Range        tomlRange    `json:"range"`
	Position     Position     `json:"position"`
}

func tomlHandler(answer func(context.Context, *Document, *tomlParams) any) Handler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var params tomlParams

		err := json.Unmarshal(raw, &params)
		if err != nil {
			return nil, &Error{Code: codeInvalidParams, Message: err.Error()}
		}

		return answer(
			ctx,
			&Document{URI: params.TextDocument.URI, Path: "", Text: "", Version: 0},
			&params,
		), nil
	}
}

// opened fills a request's document with the open text. Only rtly.toml is answered for.
func (t *tomlFeature) opened(ctx context.Context, doc *Document) bool {
	open, ok := t.server.Document(ctx, doc.URI)
	if !ok || filepath.Base(open.Path) != config.FileName {
		return false
	}

	*doc = open

	return true
}

func (t *tomlFeature) tomls(dir string) []Document {
	t.server.mu.Lock()
	open := make([]Document, 0, len(t.server.open))

	for _, doc := range t.server.open {
		if filepath.Base(doc.Path) == config.FileName {
			open = append(open, doc)
		}
	}
	t.server.mu.Unlock()

	return slices.DeleteFunc(open, func(doc Document) bool {
		return t.server.projectDir(filepath.Dir(doc.Path)) != dir
	})
}

func (t *tomlFeature) heard(method, path string) {
	if method == methodFolders {
		t.forget(path)

		return
	}

	name := filepath.Base(path)

	if method != methodClose {
		t.edited(method, path)

		if filepath.Ext(path) == RattleExtension {
			t.remark(method, t.server.projectDir(filepath.Dir(path)))
		}
	}

	if name != config.FileName && name != lock.FileName {
		return
	}

	dir := t.server.projectDir(filepath.Dir(path))

	switch method {
	case methodChange:
		t.publish(dir)
	case methodClose:
		if name == config.FileName {
			t.clear(path)
		}
	default:
		t.refresh(dir)
	}
}

// forget drops what is known of the projects in a folder.
func (t *tomlFeature) forget(folder string) {
	t.calls.forget(folder)

	t.mu.Lock()
	defer t.mu.Unlock()

	maps.DeleteFunc(
		t.projects,
		func(dir string, _ *tomlProject) bool { return inFolder(folder, dir) },
	)
}

// remark is marked, once the typing pauses where the file was edited.
func (t *tomlFeature) remark(method, dir string) {
	if method != methodChange {
		t.marked(dir)

		return
	}

	//nolint:contextcheck // it outlives the request
	t.server.paused("marks "+dir, func(context.Context) { t.marked(dir) })
}

// refresh reads the project again in the background. Asks during a read make one more read.
func (t *tomlFeature) refresh(dir string) {
	t.mu.Lock()
	defer t.mu.Unlock()

	project := t.project(dir)
	if project.running {
		project.again = true

		return
	}

	project.running = true

	t.server.background(func(ctx context.Context) { t.read(ctx, dir) })
}

func (t *tomlFeature) project(dir string) *tomlProject {
	project := t.projects[dir]
	if project == nil {
		project = new(tomlProject)
		t.projects[dir] = project
	}

	return project
}

func (t *tomlFeature) read(ctx context.Context, dir string) {
	for again := true; again; {
		facts := t.gather(ctx, dir, t.known(dir))

		t.mu.Lock()
		project := t.project(dir)
		project.facts = facts
		again, project.again = project.again, false
		project.running = again
		t.mu.Unlock()

		t.publish(dir)
		t.rehint()
		t.server.Refresh("lenses")

		if t.shown.Load() {
			t.server.Refresh(refreshPackages)
		}

		// Only a page that said it was still reading: the editor brings a redrawn page to the front.
		if t.unread.Swap(false) {
			t.server.Refresh(viewPrefix + viewPage)
		}

		t.markCalls(dir)
	}
}

// known is what was last read of a project, or nil.
func (t *tomlFeature) known(dir string) *tomlFacts {
	t.mu.Lock()
	defer t.mu.Unlock()

	return t.project(dir).facts
}

// asked is known for a request, which also has an hour-old answer read again.
func (t *tomlFeature) asked(path string) (string, *tomlFacts) {
	dir := t.server.projectDir(filepath.Dir(path))
	facts := t.known(dir)

	if facts != nil && time.Since(facts.when) > freshFor {
		t.refresh(dir)
	}

	return dir, facts
}

func (t *tomlFeature) rehint() {
	if !t.server.hints() {
		return
	}

	t.mu.Lock()
	t.rehints++
	id := "rtly-hints-" + strconv.Itoa(t.rehints)
	t.mu.Unlock()

	t.server.send(map[string]any{jsonRPCKey: jsonRPC, "id": id, methodKey: methodRehint})
}

// dependencies are the entries of the text that name a package.
func dependencies(text string) []config.Entry {
	entries, _ := config.Positions(text)

	return slices.DeleteFunc(entries, func(entry config.Entry) bool {
		return entry.Key != keyDeps || !strings.Contains(entry.Name, "/")
	})
}
