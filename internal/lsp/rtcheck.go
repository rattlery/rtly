package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/ide"
)

const (
	checkOnSave   = "save"
	sourceCheck   = "check"
	severityError = 1
	severityOpen  = 2
	noCheckSystem = "Goals and errors need x86-64 Linux: open the folder in WSL or over SSH, " +
		"or let your CI check it with `rtly init --ci`."
	noCheckTrust = "Trust this folder, then save a file to check it."
	noCheckTools = "No Rattle toolchain yet: run `rtly check` once in a terminal, then save a file."
)

// checker runs rtly check, one at a time where the newest wins, and keeps what it said.
type checker struct {
	server *Server
	run    func(ctx context.Context, dir string, args ...string) (json.RawMessage, error)
	can    func(uri string) Can
	stop   context.CancelFunc
	turn   chan struct{}
	roots  map[string]*checked
	mu     sync.Mutex
}

// checked is one project's last run.
type checked struct {
	// source is what the run read, keyed by the slash path below the project.
	source   map[string]string
	failed   string
	shown    []string
	history  goals.History
	checking bool
}

func newChecker(server *Server) *checker {
	return &checker{
		server: server,
		run: func(ctx context.Context, dir string, args ...string) (json.RawMessage, error) {
			return server.Child.stoppable(ctx, dir, args...)
		},
		can:   server.Can,
		stop:  func() {},
		turn:  make(chan struct{}, 1),
		roots: map[string]*checked{},
		mu:    sync.Mutex{},
	}
}

func registerGoals(s *Server) {
	found := newChecker(s)
	s.Listeners = append(s.Listeners, found.listen)
	s.Register(Feature{
		Hover: found.hover, Complete: nil, Actions: found.actions, Lenses: nil, Hints: nil,
		Changed: nil, Requests: nil, Commands: nil,
		Views: map[string]func(context.Context, ViewAsk) (Page, error){"goals": found.view},
		Langs: []string{LanguageRattle, LanguageAntt}, Job: Errors,
	})
}

func (c *checker) listen(method, file string) {
	on := c.settings().On
	if method != methodSave || (on != "" && on != checkOnSave) ||
		c.server.silenced(Errors, langOf(file)) {
		return
	}

	c.server.background(func(ctx context.Context) { c.check(ctx, file) })
}

func (c *checker) settings() CheckSettings {
	if set := c.server.Chosen().Check; set != nil {
		return *set
	}

	return CheckSettings{On: "", Arguments: nil, Timeout: 0, Threads: 0}
}

// blocked is why nothing is run for the file, or empty.
func (c *checker) blocked(file string) string {
	can := c.can(fileURI(file))

	switch {
	case !can.Linux:
		return noCheckSystem
	case !can.Trusted:
		return noCheckTrust
	case !can.Toolchain:
		return noCheckTools
	default:
		return ""
	}
}

func (c *checker) check(ctx context.Context, file string) {
	root, known := c.server.ProjectDir(fileURI(file))
	if !known || c.blocked(file) != "" {
		return
	}

	ctx, stop := context.WithCancel(ctx)
	defer stop()

	c.mu.Lock()
	c.stop()
	c.stop = stop
	c.mu.Unlock()

	select {
	case c.turn <- struct{}{}:
	case <-ctx.Done():
		return
	}

	defer func() { <-c.turn }()

	if ctx.Err() == nil {
		c.runIn(ctx, root)
	}
}

func (c *checker) runIn(ctx context.Context, root string) {
	set := c.settings()
	source := diskSources(root)

	c.mu.Lock()
	if c.roots[root] == nil {
		c.roots[root] = &checked{
			history: goals.History{Report: emptyReport()},
			source:  nil, shown: nil, failed: "", checking: false,
		}
	}

	run := c.roots[root]
	run.checking = true
	c.mu.Unlock()
	c.server.Refresh(viewPrefix + "goals")

	limit := ctx

	if set.Timeout > 0 {
		var done context.CancelFunc

		limit, done = context.WithTimeout(ctx, time.Duration(set.Timeout)*time.Second)
		defer done()
	}

	report := emptyReport()

	said, err := c.run(limit, root, checkArgs(set)...)
	if err == nil {
		err = json.Unmarshal(said, &report) //nolint:musttag // rtly reads its own report
	}

	c.mu.Lock()
	run.checking = false

	switch {
	case ctx.Err() != nil:
		c.mu.Unlock()

		return
	case limit.Err() != nil:
		run.failed = fmt.Sprintf("The check was stopped after %d seconds.", set.Timeout)
	case err != nil:
		run.failed = err.Error()
	default:
		run.failed = ""
		run.take(root, &report, source)
	}

	c.mu.Unlock()
	c.publish(ctx, root)
	c.server.Refresh(viewPrefix + "goals")
}

func emptyReport() goals.Report {
	return goals.Report{
		Goals:    nil,
		Errors:   nil,
		Tests:    nil,
		Targets:  nil,
		Raw:      "",
		At:       time.Time{},
		Complete: false,
	}
}

func checkArgs(set CheckSettings) []string {
	var extra []string
	if set.Threads > 0 {
		extra = append(extra, "--jobs="+strconv.Itoa(set.Threads))
	}

	extra = append(extra, set.Arguments...)
	if len(extra) == 0 {
		return []string{sourceCheck}
	}

	return append([]string{sourceCheck, "--"}, extra...)
}

func (p *checked) take(root string, report *goals.Report, source map[string]string) {
	for index := range report.Goals {
		report.Goals[index].File = below(root, report.Goals[index].File)
	}

	for index := range report.Errors {
		report.Errors[index].File = below(root, report.Errors[index].File)
	}

	read := make(map[string]*ide.File, len(source))
	for name, text := range source {
		read[name] = ide.Read(name, text)
	}

	p.source = source
	p.history.Add(report, read, covered(root, report.Targets))
}

// below is the path of a file from the project folder, as the sources are keyed.
func below(root, file string) string {
	if !filepath.IsAbs(file) {
		return file
	}

	relative, err := filepath.Rel(root, file)
	if err != nil {
		return file
	}

	return filepath.ToSlash(relative)
}

// covered tells whether a target of the run holds a file.
func covered(root string, targets []string) func(string) bool {
	return func(file string) bool {
		pkg := path.Dir(file)
		for pkg != "." {
			_, err := os.Stat(filepath.Join(root, filepath.FromSlash(pkg), buildName))
			if err == nil {
				break
			}

			pkg = path.Dir(pkg)
		}

		if pkg == "." {
			pkg = ""
		}

		return slices.ContainsFunc(targets, func(target string) bool {
			return target == "//..." || strings.HasPrefix(target, "//"+pkg+":")
		})
	}
}

// diskSources reads the Rattle and AnTT files of a project.
func diskSources(root string) map[string]string {
	found := map[string]string{}
	disk := os.DirFS(root)

	//nolint:errcheck // what cannot be read is left out
	_ = fs.WalkDir(disk, ".", func(name string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil //nolint:nilerr // left out
		case entry.IsDir() && name != "." &&
			(strings.HasPrefix(entry.Name(), ".") || strings.HasPrefix(entry.Name(), "bazel-")):
			return fs.SkipDir
		case entry.IsDir() || (langOf(name) != LanguageRattle && langOf(name) != LanguageAntt):
			return nil
		}

		text, err := fs.ReadFile(disk, name)
		if err == nil {
			found[name] = string(text)
		}

		return nil
	})

	return found
}

// sources is what diskSources reads, with the editor's text for the files it has open.
func (c *checker) sources(ctx context.Context, root string) map[string]string {
	found := diskSources(root)

	for _, doc := range c.server.documents(ctx) {
		if name := below(root, doc.Path); found[name] != "" {
			found[name] = doc.Text
		}
	}

	return found
}

// stale says that a file changed since the run read it.
func (c *checker) stale(ctx context.Context, root string, run *checked) bool {
	return !maps.Equal(run.source, c.sources(ctx, root))
}

func (c *checker) publish(ctx context.Context, root string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	run := c.roots[root]
	found := map[string][]Diagnostic{}

	for index := range run.history.Report.Goals {
		goal := &run.history.Report.Goals[index]
		c.diagnose(ctx, found, root, run, goal.File, goal.Line, severityOpen, said(goal))
	}

	for index := range run.history.Report.Errors {
		one := &run.history.Report.Errors[index]
		c.diagnose(ctx, found, root, run, one.File, one.Line, severityError, one.Text)
	}

	for _, uri := range run.shown {
		if found[uri] == nil {
			c.server.Publish(sourceCheck, uri, nil)
		}
	}

	run.shown = slices.Sorted(maps.Keys(found))
	for _, uri := range run.shown {
		c.server.Publish(sourceCheck, uri, found[uri])
	}
}

// diagnose leaves a place in no source file to the goals view.
func (c *checker) diagnose(
	ctx context.Context, found map[string][]Diagnostic, root string, run *checked,
	name string, line, severity int, message string,
) {
	text, known := run.source[name]
	if !known {
		return
	}

	uri, span := c.spot(ctx, root, name, text, line)
	found[uri] = append(found[uri], Diagnostic{
		Code: "", Source: DiagnosticName, Message: message, Range: span, Severity: severity,
	})
}

// spot is the URI of a file, as the editor names it where it is open, and the range of a line.
func (c *checker) spot(
	ctx context.Context, root, name, text string, line int,
) (string, Range) {
	file := filepath.Join(root, filepath.FromSlash(name))
	uri := fileURI(file)

	for _, doc := range c.server.documents(ctx) {
		if doc.Path == file {
			uri, text = doc.URI, doc.Text
		}
	}

	start := 0

	for range line - 1 {
		next := strings.IndexByte(text[start:], '\n')
		if next < 0 {
			break
		}

		start += next + 1
	}

	row, _, _ := strings.Cut(text[start:], "\n")
	row = strings.TrimRight(row, "\r")
	indent := len(row) - len(strings.TrimLeft(row, " \t"))
	doc := Document{URI: uri, Path: file, Text: text, Version: 0}
	encoding := c.server.Encoding()

	return uri, Range{
		Start: doc.Position(start+indent, encoding),
		End:   doc.Position(start+len(row), encoding),
	}
}

func said(goal *goals.Goal) string {
	message := "open goal"
	if goal.Name != "" {
		message += " " + goal.Name
	}

	message += ": " + goal.Statement

	values := make([]string, 0, len(goal.Example))
	for _, value := range goal.Example {
		values = append(values, value.Name+" = "+value.Text)
	}

	if len(values) > 0 {
		message += "\nbreaks with " + strings.Join(values, ", ")
	}

	return message
}

// stoppable runs a command that is told to stop on cancel, so that Bazel ends with it.
func (c Child) stoppable(ctx context.Context, dir string, args ...string) (json.RawMessage, error) {
	run := c.command(context.WithoutCancel(ctx), dir, args)
	run.cmd.Env = append(run.cmd.Environ(), closeCancelsEnv+"=1")

	stdin, err := run.cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("rtly %s: %w", args[0], err)
	}

	err = run.cmd.Start()
	if err != nil {
		return nil, fmt.Errorf("rtly %s: %w", args[0], err)
	}

	ended := make(chan struct{})
	stopper := c
	stopper.leave = ctx.Done()

	go stopper.endWhenLeft(ended, stdin, run.cmd.Process)

	err = run.cmd.Wait()

	close(ended)

	if ctx.Err() != nil {
		return nil, fmt.Errorf("rtly %s: %w", args[0], ctx.Err())
	}

	return answerOf(args[0], run, err)
}
