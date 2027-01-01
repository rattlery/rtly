package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/record"
)

// The commands that start and stop a check by hand. Each takes CommandArgs.
const (
	commandCheck     = "rattlery.server.check"
	commandStopCheck = "rattlery.server.stopCheck"
)

const (
	flagProofsOnly = "--proofs"
	checkStopped   = "stopped"
	checkOnSave    = "save"
	sourceCheck    = "check"
	severityError  = 1
	severityOpen   = 2
	noCheckSystem  = "Goals and errors need x86-64 Linux: open the folder in WSL or over SSH, " +
		"or let your CI check it with `rtly init --ci`."
	noCheckTrust = "Trust this folder, then save a file to check it."
	noWindowsRun = "Proofs and tests need x86-64 Linux. Open the folder in WSL."
	noCheckTools = "No Rattle toolchain yet: run `rtly toolchain install` or the install action, then save a file."
)

var errCheckTimeout = errors.New("the check was stopped")

// noTools names no install where only the user's own compiler may be used.
func noTools(install, after string) string {
	if agent.LocalCompiler() {
		return "rtly uses only your own compiler: " + claims.SetOwn + after
	}

	return install
}

// checker runs rtly check, one at a time where the newest wins, and keeps what it said.
type checker struct {
	server *Server
	run    func(ctx context.Context, dir string, args ...string) (json.RawMessage, error)
	cargo  func(ctx context.Context, dir string, args ...string) ([]byte, error)
	lacks  func() string
	can    func(uri string) Can
	turn   chan struct{}
	roots  map[string]*checked
	// stops ends the newest check of each project.
	stops map[string]context.CancelFunc
	mu    sync.Mutex
	// windows is true on native Windows, where a save is told once to use WSL.
	windows bool
	told    atomic.Bool
}

// checked is one project's last run.
type checked struct {
	// source is what the run read, keyed by the slash path below the project.
	source map[string]string
	// build is the other files it read, which decide how the source is built.
	build    map[string]string
	failed   string
	shown    []string
	history  goals.History
	checking bool
	// took is how long the run that gave the report ran.
	took     time.Duration
	tookAtMs int64
}

func newChecker(server *Server) *checker {
	return &checker{
		server: server,
		run: func(ctx context.Context, dir string, args ...string) (json.RawMessage, error) {
			return server.Child.stoppable(ctx, dir, args...)
		},
		cargo: cargo,
		lacks: noFoundation,
		can:   server.Can,
		stops: map[string]context.CancelFunc{},
		turn:  make(chan struct{}, 1),
		roots: map[string]*checked{},
		mu:    sync.Mutex{},

		windows: runtime.GOOS == "windows",
		told:    atomic.Bool{},
	}
}

func registerGoals(s *Server) {
	found := newChecker(s)
	s.Listeners = append(s.Listeners, found.listen)
	s.judged = found.judged
	s.Register(Feature{
		Hover: found.hover, Complete: nil, Actions: found.actions, Lenses: found.lenses, Hints: nil,
		Changed: nil, Requests: nil,
		Commands: map[string]Handler{commandCheck: found.byHand, commandStopCheck: found.byHand},
		Views:    map[string]func(context.Context, ViewAsk) (Page, error){"goals": found.view},
		Langs:    []string{LanguageRattle, LanguageAntt}, Job: Errors,
	})
	found.registerLive()
}

func (c *checker) listen(method, file string) {
	switch {
	case method == methodFolders:
		c.stopBelow(file)

		return
	case method == methodWatched && goals.Reads(file):
		c.server.Refresh(viewPrefix + "goals")

		return
	}

	on := c.settings().On
	if method != methodSave || (on != "" && on != checkOnSave && on != checkOnTyping) ||
		c.server.silenced(Errors, langOf(file)) {
		return
	}

	c.server.background(func(ctx context.Context) {
		c.remind(file)

		_, _ = c.check(ctx, file) //nolint:errcheck // the view says what failed
	})
}

// remind tells why a save ran nothing, where trust is missing or the folder is trusted on Windows.
func (c *checker) remind(file string) {
	can := c.can(fileURI(file))
	root, known := c.dir(fileURI(file))

	switch {
	case !known:
	case can.Linux && !can.Trusted:
		c.server.remindTrust(fileURI(file), root)
	case c.windows && !can.Linux && can.Trusted && c.told.CompareAndSwap(false, true):
		c.server.Notify(methodShowMessage, shownMessage{Type: logWarning, Message: noWindowsRun})
	default:
	}
}

// stopBelow ends the checks of the projects in a folder.
func (c *checker) stopBelow(folder string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	for root, stop := range c.stops {
		if inFolder(folder, root) {
			stop()
		}
	}

	maps.DeleteFunc(c.roots, func(root string, _ *checked) bool { return inFolder(folder, root) })
}

// byHand starts or stops the check of a trusted folder. A check answers with the report that
// rtly check --json prints, or {"stopped": true} where it was stopped or a newer one took over.
func (c *checker) byHand(ctx context.Context, raw json.RawMessage) (any, error) {
	var params commandParams

	err := json.Unmarshal(raw, &params)
	if err != nil || len(params.Arguments) != 1 {
		return nil, &Error{
			Code:    codeInvalidParams,
			Message: oneArgument,
		}
	}

	folder := params.Arguments[0].Folder
	root, known := c.dir(folder)
	file, _ := PathOf(folder)

	switch {
	case !known || !c.server.inWorkspace(folder):
		return nil, &Error{
			Code:    codeInvalidParams,
			Message: "nothing was run: the folder is not one open in the editor",
		}
	case !c.can(folder).Trusted:
		return nil, &Error{Code: codeInvalidParams, Message: noCheckTrust + c.server.howToTrust()}
	case params.Command == commandStopCheck:
		c.mu.Lock()
		if stop := c.stops[root]; stop != nil {
			stop()
		}
		c.mu.Unlock()

		return struct{}{}, nil
	}

	if why := c.blocked(file); why != "" {
		return nil, &Error{Code: codeInvalidParams, Message: why}
	}

	return c.check(ctx, file)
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
	foundation := c.inCargo(file)

	switch {
	case !can.Linux:
		return noCheckSystem
	case !can.Trusted:
		return noCheckTrust + c.server.howToTrust()
	case foundation:
		return c.lacks()
	case !can.Toolchain:
		return noTools(noCheckTools, ", then save a file.")
	default:
		return ""
	}
}

// inCargo tells whether a file is in a cargo rattle project.
func (c *checker) inCargo(file string) bool {
	dir, known := c.server.ProjectDir(fileURI(file))
	if !known {
		return false
	}

	_, found := goals.FoundationRoot(dir)

	return found
}

// dir is the folder that a check of uri runs in.
func (c *checker) dir(uri string) (string, bool) {
	dir, known := c.server.ProjectDir(uri)
	if !known {
		return "", false
	}

	if root, ok := goals.FoundationRoot(dir); ok {
		return root, true
	}

	return c.server.checkDir(uri)
}

// check checks the project of file and gives what rtly said of it.
func (c *checker) check(ctx context.Context, file string) (any, error) {
	stopped := map[string]bool{checkStopped: true}

	root, known := c.dir(fileURI(file))
	if !known || c.blocked(file) != "" {
		return stopped, nil
	}

	ctx, stop := context.WithCancel(ctx)
	defer stop()

	c.mu.Lock()
	if older := c.stops[root]; older != nil {
		older()
	}

	c.stops[root] = stop
	c.mu.Unlock()

	select {
	case c.turn <- struct{}{}:
	case <-ctx.Done():
		return stopped, nil
	}

	defer func() { <-c.turn }()

	if ctx.Err() != nil {
		return stopped, nil
	}

	said, err := c.runIn(ctx, root)

	switch {
	case ctx.Err() != nil:
		return stopped, nil
	case err != nil:
		return nil, &Error{Code: codeInternal, Message: err.Error()}
	default:
		return said, nil
	}
}

func (c *checker) runIn(ctx context.Context, root string) (json.RawMessage, error) {
	set := c.settings()
	source, build := diskSources(root), diskBuild(root)

	c.mu.Lock()
	if c.roots[root] == nil {
		c.roots[root] = &checked{
			took: 0, tookAtMs: 0, history: goals.History{Report: emptyReport()},
			source: nil, build: nil, shown: nil, failed: "", checking: false,
		}
	}

	run := c.roots[root]
	run.checking = true
	c.mu.Unlock()
	c.server.Refresh(viewPrefix + "goals")

	limit, done := limited(ctx, set.Timeout)
	defer done()

	report := emptyReport()

	said, took, err := c.timed(limit, root, set)
	if err == nil {
		err = readReport(said, &report)
	}

	c.mu.Lock()
	run.checking = false

	switch {
	case ctx.Err() != nil:
		c.mu.Unlock()
		c.server.Refresh(viewPrefix + "goals")

		return nil, fmt.Errorf("the check ended: %w", ctx.Err())
	case limit.Err() != nil:
		run.failed = fmt.Sprintf("The check was stopped after %d seconds.", set.Timeout)
		err = fmt.Errorf("%w after %d seconds", errCheckTimeout, set.Timeout)
	case err != nil:
		run.failed = err.Error()
	default:
		run.failed = ""
		run.build, run.took, run.tookAtMs = build, took, time.Now().UnixMilli()
		run.take(root, &report, source)
	}

	c.mu.Unlock()

	c.server.keeps.checked(root, err, &record.Run{
		Report: report, Took: took, Digest: record.Digest(source, build),
	})
	c.publish(ctx, root)
	c.server.Refresh(viewPrefix+"goals", "lenses")

	return said, err
}

// limited ends ctx after the seconds set for a check, where any are.
func limited(ctx context.Context, seconds int) (context.Context, context.CancelFunc) {
	if seconds <= 0 {
		return ctx, func() {}
	}

	return context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
}

// timed runs the check and measures it.
func (c *checker) timed(
	ctx context.Context, root string, set CheckSettings,
) (json.RawMessage, time.Duration, error) {
	start := time.Now()
	said, err := c.reported(ctx, root, set)

	return said, time.Since(start), err
}

// reported is rtly's report of a check of root: its own, or from cargo rattle.
func (c *checker) reported(
	ctx context.Context, root string, set CheckSettings,
) (json.RawMessage, error) {
	if found, ok := goals.FoundationRoot(root); ok && found == root {
		return c.foundation(ctx, root)
	}

	return c.run(ctx, root, checkArgs(set)...)
}

// readReport reads what --json printed, with complete saying again that the run finished.
func readReport(said []byte, report *goals.Report) error {
	err := json.Unmarshal(said, report) //nolint:musttag // rtly reads its own report
	report.Finished()

	return err //nolint:wrapcheck // the callers word their own
}

func emptyReport() goals.Report {
	return goals.Report{
		Left: nil, Nothing: "",
		Goals:    nil,
		Errors:   nil,
		Tests:    nil,
		Targets:  nil,
		Files:    nil,
		Raw:      "",
		At:       time.Time{},
		Complete: false,
		CutOff:   false,

		CheckTimes: nil,
	}
}

func checkArgs(set CheckSettings) []string {
	var extra []string
	if set.Threads > 0 {
		extra = append(extra, "--jobs="+strconv.Itoa(set.Threads))
	}

	extra = append(extra, set.Arguments...)
	if len(extra) == 0 {
		return []string{sourceCheck, flagProofsOnly}
	}

	return append([]string{sourceCheck, flagProofsOnly, "--"}, extra...)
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
	p.history.Add(report, read, covered(root, report))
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

// covered tells whether the run checked a file: one it lists, or else one in a package of a target.
func covered(root string, report *goals.Report) func(string) bool {
	targets := report.Targets

	return func(file string) bool {
		if report.Files != nil {
			return slices.Contains(report.Files, file)
		}

		pkg := path.Dir(file)
		for pkg != "." {
			at := filepath.Join(root, filepath.FromSlash(pkg), buildName)

			_, err := os.Stat(at) //nolint:gosec // only asks whether a build file is there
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
func diskSources(root string) map[string]string { return diskFiles(root, isSource) }

// diskBuild reads what else a check of a project reads.
func diskBuild(root string) map[string]string {
	found := diskFiles(root, func(name string) bool { return !isSource(name) && goals.Reads(name) })
	disk := os.DirFS(root)
	own, _ := fs.Glob(disk, goals.OwnRC) //nolint:errcheck // a fixed pattern

	for _, name := range own {
		text, err := fs.ReadFile(disk, name)
		if err == nil {
			found[name] = string(text)
		}
	}

	return found
}

func isSource(name string) bool {
	return langOf(name) == LanguageRattle || langOf(name) == LanguageAntt
}

func diskFiles(root string, keep func(string) bool) map[string]string {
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
		case entry.IsDir() || !keep(name):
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
		if name := below(root, doc.Path); name != "" {
			if _, there := found[name]; there {
				found[name] = doc.Text
			}
		}
	}

	return found
}

// stale says that a file changed since the run read it, given what is there now.
func (p *checked) stale(source, build map[string]string) bool {
	return !maps.Equal(p.source, source) || !maps.Equal(p.build, build)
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

	// The buffer may have gained or lost lines while the run read the disk.
	file := filepath.Join(root, filepath.FromSlash(name))
	for _, doc := range c.server.documents(ctx) {
		if doc.Path == file {
			line = moved(text, doc.Text, line)
		}
	}

	uri, span := c.spot(ctx, root, name, text, line)
	found[uri] = append(found[uri], Diagnostic{
		Code: "", Source: DiagnosticName, Message: message, Range: span, Severity: severity,
	})
}

// moved is where a line of old is in now, for a line outside what changed between them.
func moved(old, now string, line int) int {
	was, current := strings.Split(old, "\n"), strings.Split(now, "\n")

	tail := 0
	for tail < min(len(was), len(current)) && was[len(was)-1-tail] == current[len(current)-1-tail] {
		tail++
	}

	if line > len(was)-tail {
		return line + len(current) - len(was)
	}

	return line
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

	if values := breaking(goal); values != "" {
		message += "\n" + values
	}

	return message
}

// stoppable runs a command that is told to stop on cancel, so that Bazel ends with it.
func (c Child) stoppable(ctx context.Context, dir string, args ...string) (json.RawMessage, error) {
	run := c.command(context.WithoutCancel(ctx), dir, args)
	run.cmd.Env = append(run.cmd.Environ(), closeCancelsEnv+"="+endStops)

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
