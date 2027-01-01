package lsp

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/goals"
)

const (
	checkOnTyping  = "typing"
	sourceTyping   = "typing"
	sourceFunction = "function"
	// A Bazel server of the copy leaves after this, so that typing stays quick and nothing stays.
	idleBazel = "--max_idle_secs=600"
)

var errNoPackage = errors.New("no BUILD file holds this file")

// live checks unsaved text in a private copy of a project, one run at a time.
type live struct {
	server  *Server
	checker *checker
	// bazel runs Bazel in dir, and prove the line of one of its actions. Each gives what it printed.
	bazel func(ctx context.Context, dir string, args ...string) (printed, error)
	prove func(ctx context.Context, dir string, env, line []string) ([]byte, error)
	// parent holds the copies.
	parent func() (string, error)
	// removeAll and alive are how a left copy is taken away.
	removeAll func(string) error
	alive     func(pid string) bool
	turn      chan struct{}
	stops     map[string]context.CancelFunc
	// shown holds what typing marked in each project, by file.
	shown map[string]map[string]typedMark
	// tried holds what Check this function marked in each project.
	tried map[string][]string
	told  map[string]bool
	// marked holds the URI each source marked a file under.
	marked map[string]string
	// copies holds the copy of each project, which only the run that has the turn touches.
	copies map[string]*projectCopy
	// aspect is the folder of a trial's aspect, by a name no project can guess.
	aspect string
	mu     sync.Mutex
	trials atomic.Int64
}

// typedMark is an error that typing shows, with the build that found it and the text it is in.
type typedMark struct{ uri, target, text string }

func newLive(server *Server, found *checker) *live {
	return &live{
		server: server, checker: found, bazel: ownBazel, prove: runTrial,
		parent: func() (string, error) {
			cache, err := os.UserCacheDir()

			return filepath.Join(cache, "rtly", "typing"), err
		},
		turn: make(chan struct{}, 1), stops: map[string]context.CancelFunc{},
		shown: map[string]map[string]typedMark{}, tried: map[string][]string{},
		told: map[string]bool{}, marked: map[string]string{}, copies: map[string]*projectCopy{},
		aspect: aspectPrefix + rand.Text(), mu: sync.Mutex{}, trials: atomic.Int64{},
		removeAll: os.RemoveAll, alive: procRuns,
	}
}

// printed is what Bazel wrote to its standard output and to its standard error.
type printed struct{ out, said []byte }

func (c *checker) registerLive() {
	made := newLive(c.server, c)
	c.server.Listeners = append(c.server.Listeners, made.listen)
	c.server.Starting = append(c.server.Starting, made.sweep)
	c.server.Configured = append(c.server.Configured, made.configured)
	c.server.Ending = append(c.server.Ending, made.close)
	c.server.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job:      Errors,
		Langs:    []string{LanguageRattle},
		Lenses:   made.lenses,
		Commands: map[string]Handler{commandCheckFunction: made.function},
	})
}

func (l *live) listen(method, file string) {
	if langOf(file) != LanguageRattle {
		return
	}

	switch method {
	case methodClose:
		l.unmark(sourceTyping, fileURI(file))
		l.unmark(sourceFunction, fileURI(file))
	case methodChange:
		l.unmark(sourceFunction, fileURI(file))

		if root, known := l.checker.dir(fileURI(file)); known {
			l.publishFunction(root, nil)
		}

		l.typed(file)
	default:
	}
}

// fileOf is the one form a marked file is known by, however its URI was written.
func fileOf(uri string) string {
	if file, ok := PathOf(uri); ok {
		return filepath.Clean(file)
	}

	return uri
}

// mark publishes the diagnostics of one file and remembers it, so that only a file with some is
// ever cleared, and under the URI that showed them.
func (l *live) mark(source, uri string, found []Diagnostic) {
	l.mu.Lock()
	defer l.mu.Unlock()

	key := source + " " + fileOf(uri)

	if old := l.marked[key]; old != "" && (old != uri || len(found) == 0) {
		delete(l.marked, key)
		l.server.Publish(source, old, nil)
	}

	if len(found) > 0 {
		l.marked[key] = uri
		l.server.Publish(source, uri, found)
	}
}

func (l *live) unmark(source, uri string) { l.mark(source, uri, nil) }

func (l *live) typed(file string) {
	uri := fileURI(file)

	root, known := l.checker.dir(uri)
	if !known {
		return
	}

	if l.checker.settings().On != checkOnTyping {
		l.dropTyping(root)

		return
	}

	l.server.paused(sourceTyping+" "+root, func(ctx context.Context) {
		if l.server.silenced(Errors, LanguageRattle) || !l.runs(file) ||
			l.checker.settings().On != checkOnTyping {
			return
		}

		l.typing(ctx, root, file)
	})
}

// dropTyping takes away what typing showed, once the user no longer chooses it.
func (l *live) dropTyping(root string) {
	l.mu.Lock()
	if stop := l.stops[sourceTyping+" "+root]; stop != nil {
		stop()
	}

	gone := l.shown[root]
	delete(l.shown, root)
	l.mu.Unlock()

	for _, one := range gone {
		l.unmark(sourceTyping, one.uri)
	}
}

// configured takes the typing errors away as soon as the user chooses something else.
func (l *live) configured() {
	if l.checker.settings().On == checkOnTyping {
		return
	}

	l.mu.Lock()
	roots := slices.Collect(maps.Keys(l.shown))

	for key := range l.stops {
		if root, typing := strings.CutPrefix(key, sourceTyping+" "); typing {
			roots = append(roots, root)
		}
	}
	l.mu.Unlock()

	for _, root := range roots {
		l.dropTyping(root)
	}
}

// runs tells whether a program may be started for the file.
func (l *live) runs(file string) bool {
	return !l.checker.inCargo(file) && l.checker.blocked(file) == ""
}

// enter ends the older run under key and waits for its turn.
func (l *live) enter(ctx context.Context, key string) (context.Context, func(), bool) {
	ctx, stop := context.WithCancel(ctx)

	l.mu.Lock()
	if older := l.stops[key]; older != nil {
		older()
	}

	l.stops[key] = stop
	l.mu.Unlock()

	select {
	case l.turn <- struct{}{}:
	case <-ctx.Done():
		stop()

		return ctx, func() {}, false
	}

	left := func() {
		<-l.turn

		stop()
	}

	if ctx.Err() != nil {
		left()

		return ctx, func() {}, false
	}

	return ctx, left, true
}

// copied is one private copy of a project.
type copied struct {
	// read is the text the copy was made from, keyed by the slash path below the project.
	read map[string]string
	dir  string
}

// packageOf is the pattern of the targets in the package of a file.
func packageOf(root, file string) (string, error) {
	name, err := filepath.Rel(root, file)
	if err != nil {
		return "", fmt.Errorf("find the file in the project: %w", err)
	}

	for pkg := path.Dir(filepath.ToSlash(name)); ; pkg = path.Dir(pkg) {
		for _, build := range []string{"BUILD", buildName} {
			at := filepath.Join(root, filepath.FromSlash(pkg), build)

			_, err = os.Stat(at)
			if err == nil {
				return "//" + strings.TrimPrefix(pkg, ".") + ":all", nil
			}
		}

		if pkg == "." || pkg == ".." || pkg == "/" {
			return "", errNoPackage
		}
	}
}

// buildArgs is a build that compiles and does not prove: Rattle's rules leave the proofs out of
// the code output group, and validations are what would prove a program.
func buildArgs(set CheckSettings, groups string, targets ...string) []string {
	args := []string{"build", "--output_groups=" + groups, "--norun_validations", "--keep_going"}
	if set.Threads > 0 {
		args = append(args, "--jobs="+strconv.Itoa(set.Threads))
	}

	return append(append(args, set.Arguments...), targets...)
}

// bounded applies the user's time limit.
func bounded(ctx context.Context, set CheckSettings) (context.Context, context.CancelFunc) {
	if set.Timeout > 0 {
		return context.WithTimeout(ctx, time.Duration(set.Timeout)*time.Second)
	}

	return context.WithCancel(ctx)
}

// dropped says that a typing run's result is no longer wanted.
func (l *live) dropped(ctx context.Context, root string, made *copied) bool {
	return ctx.Err() != nil || l.stale(ctx, root, made) ||
		l.checker.settings().On != checkOnTyping
}

// typing compiles the unsaved text and shows the compiler's errors. It proves nothing.
func (l *live) typing(ctx context.Context, root, file string) {
	target, err := packageOf(root, file)
	if err != nil {
		return
	}

	ctx, left, entered := l.enter(ctx, sourceTyping+" "+root)
	if !entered {
		return
	}

	defer left()

	set := l.checker.settings()

	limit, done := bounded(ctx, set)
	defer done()

	made, drop, err := l.private(limit, root)
	if err != nil {
		if !errors.Is(err, errTooBig) {
			l.server.log(logWarning, "rtly: the copy for typing: "+err.Error())
			err = errNoCopy
		}

		l.once(root, "Errors are not checked while you type: "+err.Error()+". Save to check.")

		return
	}

	defer drop()

	built, err := l.bazel(limit, made.dir, buildArgs(set, "code", target)...)
	if l.dropped(ctx, root, &made) {
		return
	}

	_, problems := goals.Read(string(built.said))
	if err != nil && len(problems) == 0 {
		l.server.log(logWarning, "rtly: the errors of unsaved text could not be read: "+err.Error())
	}

	found := map[string][]Diagnostic{}

	for index := range problems {
		one := &problems[index]
		l.diagnose(ctx, found, root, &made, one.File, one.Line, severityError, one.Text)
	}

	l.publish(root, target, made.read, found)
}

func (l *live) once(root, message string) {
	l.mu.Lock()
	told := l.told[root]
	l.told[root] = true
	l.mu.Unlock()

	if !told {
		l.server.Notify(methodShowMessage, shownMessage{Type: logWarning, Message: message})
	}
}

// diagnose leaves out a place in no source file of the project.
func (l *live) diagnose(
	ctx context.Context, found map[string][]Diagnostic, root string, made *copied,
	name string, line, severity int, message string,
) {
	// The compiler names a file from the workspace, which is the copy.
	inside, err := filepath.Rel(made.dir, name)
	if filepath.IsAbs(name) && err == nil {
		name = filepath.ToSlash(inside)
	}

	text, known := made.read[name]
	if !known {
		return
	}

	uri, span := l.checker.spot(ctx, root, name, text, line)
	found[uri] = append(found[uri], Diagnostic{
		Code: "", Source: DiagnosticName, Message: message, Range: span, Severity: severity,
	})
}

// publish shows what one build found. An error it did not report stays while the build did not
// compile its file and the file reads as before.
func (l *live) publish(
	root, target string, read map[string]string, found map[string][]Diagnostic,
) {
	now := map[string]typedMark{}

	for uri := range found {
		file := fileOf(uri)
		now[file] = typedMark{uri: uri, target: target, text: read[below(root, file)]}
	}

	var gone []string

	l.mu.Lock()
	for file, old := range l.shown[root] {
		if _, again := now[file]; again {
			continue
		}

		//nolint:errcheck // a file in no package is in no target either
		own, _ := packageOf(root, file)

		if old.target != target && own != target && read[below(root, file)] == old.text {
			now[file] = old
		} else {
			gone = append(gone, old.uri)
		}
	}

	l.shown[root] = now
	l.mu.Unlock()

	for _, uri := range gone {
		l.unmark(sourceTyping, uri)
	}

	for _, uri := range slices.Sorted(maps.Keys(found)) {
		l.mark(sourceTyping, uri, found[uri])
	}
}

// publishFunction shows what a trial found, in place of what the one before showed.
func (l *live) publishFunction(root string, found map[string][]Diagnostic) {
	l.mu.Lock()
	gone := l.tried[root]
	l.tried[root] = slices.Sorted(maps.Keys(found))
	l.mu.Unlock()

	for _, uri := range gone {
		if found[uri] == nil {
			l.unmark(sourceFunction, uri)
		}
	}

	for _, uri := range slices.Sorted(maps.Keys(found)) {
		l.mark(sourceFunction, uri, found[uri])
	}
}

// shownAs is what two diagnostics are compared by.
type shownAs struct {
	Message  string `json:"message"`
	Range    Range  `json:"range"`
	Severity int    `json:"severity"`
}

func readShown(raw json.RawMessage) shownAs {
	var out shownAs

	_ = json.Unmarshal(raw, &out) //nolint:errcheck // what cannot be read matches nothing

	return out
}

// byCompiler gives what each of the compiler's sources is repeated by, and the lines where it finds
// an error in unsaved text.
func byCompiler(
	sources map[string][]json.RawMessage,
) (newer map[string]map[shownAs]bool, lines map[int]bool) { //nolint:nonamedreturns // gocritic
	newer, lines = map[string]map[shownAs]bool{}, map[int]bool{}
	seen := map[shownAs]bool{}

	for _, name := range []string{sourceTyping, sourceFunction, sourceCheck} {
		newer[name] = maps.Clone(seen)

		for _, raw := range sources[name] {
			one := readShown(raw)
			seen[one] = true

			if name != sourceCheck && one.Severity == severityError {
				lines[one.Range.Start.Line] = true
			}
		}
	}

	return newer, lines
}

// eachOnce shows each error one time: the compiler's newest text of it, and not the fast reader's
// on a line where the compiler finds an error in the same unsaved text. It keeps the order of the
// sources.
func eachOnce(sources map[string][]json.RawMessage) []json.RawMessage {
	newer, lines := byCompiler(sources)
	out := []json.RawMessage{}

	for _, name := range slices.Sorted(maps.Keys(sources)) {
		for _, raw := range sources[name] {
			switch {
			case name == sourceSyntax && lines[readShown(raw).Range.Start.Line]:
			case newer[name] != nil && newer[name][readShown(raw)]:
			default:
				out = append(out, raw)
			}
		}
	}

	return out
}

// ownBazel runs Bazel on a copy. An interrupt makes its server end the command and its actions.
func ownBazel(ctx context.Context, dir string, args ...string) (printed, error) {
	tool, err := exec.LookPath("bazel")
	if err != nil {
		return printed{out: nil, said: nil}, claims.ErrNoBazel
	}

	line := append([]string{idleBazel}, claims.Args(dir, args)...)
	cmd := exec.CommandContext(ctx, tool, line...) //nolint:gosec // path from LookPath

	var stdout, stderr bytes.Buffer

	cmd.Dir, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = dir, &stdout, &stderr, stopWaitBazel
	cmd.Cancel = func() error {
		if cmd.Process.Signal(os.Interrupt) != nil {
			return cmd.Process.Kill()
		}

		return nil
	}

	noWindow(cmd)

	err = cmd.Run()
	if err != nil {
		err = fmt.Errorf("bazel %s: %w", args[0], err)
	}

	return printed{out: stdout.Bytes(), said: stderr.Bytes()}, err
}

const stopWaitBazel = 30 * time.Second

// runTrial runs the compiler as Bazel's action would. A stop ends its whole process group.
func runTrial(ctx context.Context, dir string, env, line []string) ([]byte, error) {
	//nolint:gosec // the compiler Bazel itself runs for this project, which its user trusts
	cmd := exec.CommandContext(ctx, line[0], line[1:]...)

	var said bytes.Buffer

	cmd.Dir, cmd.WaitDelay = dir, pipeWait

	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = &said, &said

	noWindow(cmd)
	ownGroup(cmd)

	err := cmd.Run()
	if err != nil {
		err = fmt.Errorf("rattle theorem: %w", err)
	}

	return said.Bytes(), err
}
