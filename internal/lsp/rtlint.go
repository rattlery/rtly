package lsp

import (
	"context"
	"path/filepath"
	"strings"
	"sync"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/lint"
)

const (
	sourceLint   = "rattlery lint"
	severityHint = 4
)

// linter warns in open files. shown holds the URI of each file that was marked.
type linter struct {
	server *Server
	shown  map[string]string
	mu     sync.Mutex
}

func registerLint(s *Server) {
	feature := &linter{server: s, shown: map[string]string{}, mu: sync.Mutex{}}
	s.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job: Errors, Langs: []string{LanguageRattle, LanguageAntt}, Changed: feature.mark,
	})
	s.Listeners = append(s.Listeners, feature.closed)
}

// levels holds what each rule is set to: off, hint or warning. The editor's setting wins over
// rtly.toml, and a value that is none of the three is left out.
func (l *linter) levels(uri string) map[string]string {
	out := map[string]string{}

	if dir, ok := l.server.ProjectDir(uri); ok {
		tables, err := config.Tables(dir)
		if err == nil {
			for rule, value := range tables["lint"] {
				out[rule] = strings.Trim(value, `"'`)
			}
		}
	}

	for rule, value := range l.server.Chosen().LintRules {
		if level, known := lintLevel(value); known {
			out[rule] = level
		}
	}

	return out
}

func lintSeverity(level string) (int, bool) {
	switch level {
	case config.LintOff:
		return 0, false
	case config.LintHint:
		return severityHint, true
	default:
		return severityWarning, true
	}
}

//nolint:gocritic // the signature is Feature's
func (l *linter) mark(ctx context.Context, here Place) {
	var found []Diagnostic

	wanted := l.server.Chosen().Lint
	installed := strings.Contains(filepath.ToSlash(here.Doc.Path), installedPackages)

	if (wanted == nil || *wanted) && !installed {
		levels := l.levels(here.Doc.URI)
		encoding := l.server.Encoding()

		for _, one := range lint.Check(here.File) {
			severity, shown := lintSeverity(levels[one.Rule])
			if !shown {
				continue
			}

			found = append(found, Diagnostic{
				Code: one.Rule, Source: sourceLint, Message: one.Message,
				Severity: severity,
				Range: Range{
					Start: here.Doc.Position(one.At.Start, encoding),
					End:   here.Doc.Position(one.At.End, encoding),
				},
			})
		}
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	// A later edit has its own reading, which must not be overwritten by this one.
	now, open := l.server.Document(ctx, here.Doc.URI)
	if !open || now.Version != here.Doc.Version {
		return
	}

	if _, marked := l.shown[here.Doc.Path]; !marked && len(found) == 0 {
		return
	}

	l.shown[here.Doc.Path] = here.Doc.URI
	l.server.Publish(sourceLint, here.Doc.URI, found)
}

func (l *linter) closed(method, path string) {
	if method != methodClose {
		return
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if uri, marked := l.shown[path]; marked {
		delete(l.shown, path)
		l.server.Publish(sourceLint, uri, []Diagnostic{})
	}
}
