package lsp

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/pkgdir"
)

const (
	languageOn    = "on"
	languageOff   = "off"
	viewPrefix    = "view:"
	diagnosticsOf = "diagnostics"
	sourceToml    = "toml"
	paramsKey     = "params"

	installedPackages = "/.rtly/pkgs/"
)

// state is what the features share.
type state struct {
	projects map[string]*ide.Project
	// shown holds the diagnostics of each document by their source.
	shown map[string]map[string][]json.RawMessage
	// covered names the documents whose errors another checker answers for now.
	covered map[string]bool
	chosen  Settings
	asked   int
	mu      sync.Mutex
}

func newState() *state {
	return &state{
		projects: map[string]*ide.Project{},
		shown:    map[string]map[string][]json.RawMessage{},
		covered:  map[string]bool{},
		chosen: Settings{
			Offline: nil, Trusted: nil, Language: "", Others: nil, Check: nil, Hints: nil,
			Lint: nil, LintRules: nil, Prereleases: nil, Path: "",
		},
		asked: 0,
		mu:    sync.Mutex{},
	}
}

// Chosen is what the editor has set.
func (s *Server) Chosen() Settings {
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()

	return s.shared.chosen
}

// Publish shows the diagnostics of one source, which replace only its own.
func (s *Server) Publish(source, uri string, found []Diagnostic) {
	list := make([]any, 0, len(found))
	for index := range found {
		list = append(list, found[index])
	}

	s.show(source, uri, list, nil)
}

// Refresh asks the editor to ask again, for "lenses", "hints", "tokens" or "view:goals".
func (s *Server) Refresh(what ...string) {
	for _, one := range what {
		view, isView := strings.CutPrefix(one, viewPrefix)

		switch {
		case isView:
			s.Notify(methodViewChanged, map[string]any{"id": view})
		case one == "lenses" && s.relens:
			s.tellToAsk("workspace/codeLens/refresh")
		case one == "hints" && s.rehints:
			s.tellToAsk(methodRehint)
		case one == "tokens" && s.retoken:
			s.tellToAsk("workspace/semanticTokens/refresh")
		default:
		}
	}
}

// Can tells what may be done for a document.
func (s *Server) Can(uri string) Can {
	dir, known := s.ProjectDir(uri)
	can := Can{
		Trusted:   known && s.trustsDocument(uri) && pkgdir.Strange(dir, "rtly.toml") == "",
		Offline:   os.Getenv(agent.OfflineEnv) != "",
		Linux:     runtime.GOOS == "linux" && runtime.GOARCH == "amd64",
		Toolchain: false,
	}

	// An untrusted folder may name any path as its compiler, so only a trusted one is looked into.
	if can.Trusted && can.Linux {
		root, _ := s.checkDir(uri)
		can.Toolchain = claims.HasToolchain(root)
	}

	return can
}

// checkDir is the folder a check of uri runs in. A project without rtly.toml gets the folder of
// the file from ProjectDir, and the compiler names files from the Bazel project.
func (s *Server) checkDir(uri string) (string, bool) {
	dir, known := s.ProjectDir(uri)
	if !known {
		return dir, false
	}

	return bazel.RunDir(dir), true
}

// choose takes the settings the editor sent and tells those who act on a change.
func (s *Server) choose(raw json.RawMessage) {
	s.lay(raw)

	for _, configured := range s.Configured {
		configured()
	}
}

// lay lays the settings the editor sent over those it sent before.
func (s *Server) lay(raw json.RawMessage) {
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()

	chosen := s.shared.chosen
	chosen.Check, chosen.LintRules = nil, nil

	if json.Unmarshal(raw, &chosen) != nil {
		return
	}

	if chosen.Check == nil {
		chosen.Check = s.shared.chosen.Check
	}

	if chosen.LintRules == nil {
		chosen.LintRules = s.shared.chosen.LintRules
	}

	s.shared.chosen = chosen
}

// silenced says that another extension, or the user, has taken a job over.
func (s *Server) silenced(job Job, lang string) bool {
	if job == Packages || (lang != LanguageRattle && lang != LanguageAntt) {
		return false
	}

	chosen := s.Chosen()

	return chosen.Language == languageOff ||
		chosen.Language != languageOn && len(chosen.Others) > 0
}

// project is the one a file belongs to. An installed package belongs to the project that
// installed it.
//
//nolint:contextcheck,nolintlint // the load outlives the request, and this clears its callers
func (s *Server) project(path string) *ide.Project {
	dir, _, inside := strings.Cut(filepath.ToSlash(path), installedPackages)
	if !inside {
		dir = s.projectDir(filepath.Dir(path))
	}

	dir = filepath.Clean(dir)

	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()

	if found := s.shared.projects[dir]; found != nil {
		return found
	}

	made := ide.Open(dir)
	s.shared.projects[dir] = made
	s.readAhead(made)

	return made
}

// readAhead prepares what is being read, then has the editor replace what it was told before.
func (s *Server) readAhead(project *ide.Project) {
	s.background(func(ctx context.Context) {
		read, err := project.Wait(ctx)
		if err == nil {
			read.Prepare()
			s.Refresh("hints", "tokens")
		}
	})
}

func (s *Server) cover(uri string) {
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()

	s.shared.covered[uri] = true
}

func (s *Server) uncover(uri string) {
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()

	delete(s.shared.covered, uri)
}

func (s *Server) show(source, uri string, found []any, version any) {
	list := make([]json.RawMessage, 0, len(found))

	for _, one := range found {
		body, err := json.Marshal(one)
		if err == nil {
			list = append(list, body)
		}
	}

	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()

	sources := s.shared.shown[uri]
	if sources == nil {
		sources = map[string][]json.RawMessage{}
		s.shared.shown[uri] = sources
	}

	sources[source] = list

	kept := maps.Clone(sources)
	if s.shared.covered[uri] {
		delete(kept, sourceSyntax)
		delete(kept, sourceCheck)
	}

	all := eachOnce(kept)

	params := map[string]any{uriField: uri, diagnosticsOf: all}
	if version != nil {
		params["version"] = version
	}

	s.send(map[string]any{jsonRPCKey: jsonRPC, methodKey: methodDiagnose, paramsKey: params})
}

// merged takes diagnostics sent as a plain notification into the sources of their document.
func (s *Server) merged(method string, params any) bool {
	fields, mapped := params.(map[string]any)
	if !mapped || method != methodDiagnose || len(s.features) == 0 {
		return false
	}

	uri, named := fields[uriField].(string)
	if !named {
		return false
	}

	body, err := json.Marshal(fields[diagnosticsOf])
	if err != nil {
		return false
	}

	var list []any

	if json.Unmarshal(body, &list) != nil {
		return false
	}

	s.show(sourceToml, uri, list, fields["version"])

	return true
}

func (s *Server) tellToAsk(method string) {
	s.shared.mu.Lock()
	s.shared.asked++
	id := "rtly-ask-" + strconv.Itoa(s.shared.asked)
	s.shared.mu.Unlock()

	s.send(map[string]any{jsonRPCKey: jsonRPC, "id": id, methodKey: method})
}
