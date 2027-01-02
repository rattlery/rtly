package lsp

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/foldertrust"
	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pkgdir"
)

const commandTrust = "rattlery.server.trustFolder"

const (
	// trustCommand is what a person runs to trust a folder.
	trustCommand = "rtly editor trust"
	titleTrust   = "Trust this folder"
)

// editorTrust is what the editor said of the folders. Where it said nothing, the folders the
// person trusted themselves count.
type editorTrust uint8

const (
	trustUnsaid editorTrust = iota
	trustGiven
	trustDenied
)

func trustSaid(raw json.RawMessage) editorTrust {
	var (
		given struct {
			Trusted json.RawMessage `json:"trusted"`
		}
		settings Settings
		yes      bool
	)

	if json.Unmarshal(raw, &given) != nil {
		return trustUnsaid
	}

	switch {
	case len(given.Trusted) == 0 || string(given.Trusted) == "null":
		return trustUnsaid
	case json.Unmarshal(given.Trusted, &yes) != nil || !yes:
		return trustDenied
	case json.Unmarshal(raw, &settings) != nil:
		return trustUnsaid
	default:
		return trustGiven
	}
}

// trust takes what the client says of the folders at start.
func (s *Server) trust(raw json.RawMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.said = trustSaid(raw)
}

// distrust takes a later "trusted": false. Nothing later gives trust.
func (s *Server) distrust(raw json.RawMessage) {
	if trustSaid(raw) != trustDenied {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.said = trustDenied
}

func (s *Server) editorSaid() editorTrust {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.said
}

// trusts says that every one of the folders is trusted.
func (s *Server) trusts(dirs ...string) bool {
	said := s.editorSaid()
	if said != trustUnsaid {
		return said == trustGiven
	}

	for _, dir := range dirs {
		if !foldertrust.Covers(dir) {
			return false
		}
	}

	return true
}

// trustsAt covers the folder of path, its project and where a check of it runs.
func (s *Server) trustsAt(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		path = filepath.Dir(path)
	}

	dir := s.projectDir(path)

	return s.trusts(path, dir, bazel.RunDir(dir))
}

func (s *Server) trustsDocument(uri string) bool {
	path, ok := PathOf(uri)

	return ok && s.trustsAt(path)
}

// childEnv keeps a command in a folder that is not trusted from the mirror a project names.
func (s *Server) childEnv(dir string) string {
	if s.trusts(dir) {
		return ""
	}

	return fetch.OwnMirrorEnv()
}

// howToTrust follows a message about trust, unless the editor decides it.
func (s *Server) howToTrust() string {
	if s.editorSaid() != trustUnsaid {
		return ""
	}

	return " In a terminal, run `" + trustCommand + "` in the project folder."
}

// remindTrust says once per session why nothing is run.
func (s *Server) remindTrust(uri, dir string) {
	if s.editorSaid() != trustUnsaid || s.trustsDocument(uri) ||
		!s.reminded.CompareAndSwap(false, true) {
		return
	}

	action := ""
	if _, ok := s.offered(uri); ok {
		action = ", or pick the code action \"" + titleTrust + "\""
	}

	s.Notify(methodShowMessage, shownMessage{
		Type: logWarning,
		Message: "rtly has run nothing, since this folder is not trusted: " + foldertrust.Shown(
			dir,
		) +
			". Trusting it lets rtly run its code. If you want that, run `" + trustCommand +
			"` in that folder" + action + ". Then save again.",
	})
}

// offered is the folder that the person can be asked to trust for the file, if any.
func (s *Server) offered(uri string) (string, bool) {
	dir, known := s.ProjectDir(uri)
	path, _ := PathOf(uri)

	if !known || s.editorSaid() != trustUnsaid || !s.inWorkspace(uri) || s.trustsAt(path) {
		return "", false
	}

	root := bazel.RunDir(dir)
	for _, name := range []string{config.FileName, lock.FileName} {
		_, err := os.Lstat(filepath.Join(root, name))
		if err == nil {
			return root, true
		}
	}

	return root, bazel.IsProject(root)
}

func registerTrust(s *Server) {
	s.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job: Packages, Langs: []string{LanguageRattle, LanguageAntt},
		Actions:  s.trustActions,
		Commands: map[string]Handler{commandTrust: s.trustFolder},
	})
}

//nolint:gocritic // Feature fixes the signature
func (s *Server) trustActions(_ context.Context, here Place, _ ide.Span) []Action {
	root, ok := s.offered(here.Doc.URI)
	if !ok {
		return nil
	}

	title := titleTrust + " (" + foldertrust.Shown(root) + ")"

	return []Action{{
		Edit: nil, Title: title, Kind: "", Preferred: false,
		Command: &Command{
			Title: title, Command: commandTrust,
			Arguments: []any{argsOf(here.Doc.URI)},
		},
	}}
}

func (s *Server) trustFolder(ctx context.Context, raw json.RawMessage) (any, error) {
	var params commandParams

	err := json.Unmarshal(raw, &params)
	if err != nil || len(params.Arguments) != 1 {
		return nil, &Error{Code: codeInvalidParams, Message: oneArgument}
	}

	root, ok := s.offered(params.Arguments[0].Folder)
	if !ok {
		return nil, &Error{Code: codeInvalidParams, Message: "nothing was trusted"}
	}

	change, err := foldertrust.Add(ctx, root)
	if err != nil {
		return nil, &Error{Code: codeInternal, Message: err.Error()}
	}

	message := "Trusted " + foldertrust.Shown(change.Folder) + ". Save a file to check it. " +
		"To take it back, run `rtly editor untrust` in that folder."
	kind := logInfo

	if warning := foldertrust.Warning(change.Folder); warning != "" {
		message, kind = message+" "+warning, logWarning
	}

	s.Notify(methodShowMessage, shownMessage{Type: kind, Message: message})

	return struct{}{}, nil
}

// guarded asks for a client without a project's folder unless that project is trusted, so that no
// file of it names a host.
func (s *Server) guarded(connect Connect) Connect {
	return func(dir string) (*fetch.Client, error) {
		trusted := s.trusts(dir)

		// The vendored archives are the project's own, not those of where the server runs.
		vendor := ""
		if pkgdir.Strange(dir) == "" {
			vendor = filepath.Join(dir, fetch.VendorPath)
		}

		if !trusted || pkgdir.Strange(dir, "rtly.toml") != "" {
			dir = ""
		}

		client, err := connect(dir)
		if err == nil {
			client.VendorDir = vendor
			// The editor's log is read by nobody, so nothing there counts as told to a person.
			client.Warnings = io.Discard
		}

		return client, err
	}
}
