package lsp

import (
	"context"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/lock"
)

const packagePage = "https://rattlery.dev/packages/"

type documentLink struct {
	Target string `json:"target"`
	Range  Range  `json:"range"`
}

var (
	packageName = regexp.MustCompile(`[a-z0-9.-]+\.[a-z]+/[\w.-]+/[\w-]+`)
	sourcePath  = regexp.MustCompile(`[\w./-]*[\w-]\.(?:rt|antt)\b`)
)

type linking struct {
	doc *shaped
	now *ide.Snapshot
	// packages holds the full name of a locked package by each of its names.
	packages map[string]string
	root     string
	out      []documentLink
}

func (s *Server) links(ctx context.Context, doc *shaped, _ *shapeParams) any {
	now, err := s.project(doc.doc.Path).
		Wait(ctx)
	if err != nil {
		return nil
	}

	self := &linking{
		doc: doc, now: now, packages: map[string]string{},
		root: s.projectDir(filepath.Dir(doc.doc.Path)), out: []documentLink{},
	}

	locked, err := lock.Read(self.root)
	if err == nil {
		for index := range locked.Packages {
			row := &locked.Packages[index]
			short, long := lock.Modules(row.Name)

			for _, name := range []string{row.Name, row.ModuleName(), short, long} {
				self.packages[name] = row.Name
			}
		}
	}

	for _, one := range doc.lexemes {
		if one.Class == lexComment {
			self.comment(one.At)
		}
	}

	self.imports()

	return self.out
}

func (l *linking) add(at ide.Span, target string) {
	l.out = append(l.out, documentLink{Target: target, Range: l.doc.rangeOf(at)})
}

func (l *linking) comment(within ide.Span) {
	text := l.doc.text(within)

	for _, found := range packageName.FindAllStringIndex(text, -1) {
		name := strings.TrimRight(text[found[0]:found[1]], ".")
		// The editor links a URL by itself.
		if full, ok := l.packages[name]; ok && !strings.HasSuffix(text[:found[0]], "://") {
			l.add(
				ide.Span{Start: within.Start + found[0], End: within.Start + found[0] + len(name)},
				packagePage+full,
			)
		}
	}

	for _, found := range sourcePath.FindAllStringIndex(text, -1) {
		name := filepath.FromSlash(text[found[0]:found[1]])
		for _, dir := range []string{filepath.Dir(l.doc.doc.Path), l.root} {
			full := filepath.Join(dir, name)
			if l.now.File(full) != nil {
				l.add(
					ide.Span{Start: within.Start + found[0], End: within.Start + found[1]},
					fileURI(full),
				)

				break
			}
		}
	}
}

// imports links the package a use declaration starts from, and each name to its declaration.
func (l *linking) imports() {
	for _, one := range l.doc.uses() {
		l.packageRoots(one)
	}

	for _, use := range l.doc.file.Uses {
		targets := l.now.At(l.doc.file.Path, use.At.Start)
		if len(targets) != 1 || use.Name == "*" {
			continue
		}

		target := &targets[0]

		file := l.now.File(target.File)
		if file != nil {
			line := strings.Count(file.Text[:target.Item.At.Start], "\n") + 1
			l.add(use.At, fileURI(target.File)+"#L"+strconv.Itoa(line))
		}
	}
}

func (l *linking) packageRoots(use ide.Span) {
	for place := l.doc.lexemeAt(use.Start); place < len(l.doc.lexemes) &&
		l.doc.lexemes[place].At.Start < use.End; place++ {
		full, ok := l.packages[l.doc.word(place)]
		if ok && l.doc.sign(place+1) == "::" && l.doc.sign(place-1) != "::" {
			l.add(l.doc.lexemes[place].At, packagePage+full)
		}
	}
}
