package lsp

import (
	"context"
	"path/filepath"
	"sync"
)

const (
	sourceSyntax  = "rattlery syntax"
	severityError = 1
)

// syntax marks the slips of open files. shown holds the URI of each file that was marked.
type syntax struct {
	server *Server
	shown  map[string]string
	mu     sync.Mutex
}

func (s *Server) registerSyntax() {
	feature := &syntax{server: s, shown: map[string]string{}, mu: sync.Mutex{}}
	s.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job: Errors, Langs: []string{LanguageRattle}, Changed: feature.mark,
	})
	s.Listeners = append(s.Listeners, feature.closed)
}

//nolint:gocritic // the signature is Feature's
func (f *syntax) mark(ctx context.Context, here Place) {
	slips := here.File.Slips()
	found := make([]Diagnostic, 0, len(slips))
	encoding := f.server.Encoding()

	for _, one := range slips {
		found = append(found, Diagnostic{
			Code: "", Source: sourceSyntax, Message: one.Message, Severity: severityError,
			Range: Range{
				Start: here.Doc.Position(one.At.Start, encoding),
				End:   here.Doc.Position(one.At.End, encoding),
			},
		})
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	// A later edit has its own reading, which must not be overwritten by this one.
	now, open := f.server.Document(ctx, here.Doc.URI)
	if !open || now.Version != here.Doc.Version {
		return
	}

	if _, marked := f.shown[here.Doc.Path]; !marked && len(found) == 0 {
		return
	}

	f.shown[here.Doc.Path] = here.Doc.URI
	f.server.Publish(sourceSyntax, here.Doc.URI, found)
}

func (f *syntax) closed(method, path string) {
	if method != methodClose || filepath.Ext(path) != RattleExtension {
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if uri, marked := f.shown[path]; marked {
		delete(f.shown, path)
		f.server.Publish(sourceSyntax, uri, []Diagnostic{})
	}
}
