package lsp

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rattlery/rtly/internal/calls"
	"github.com/rattlery/rtly/internal/doctor"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/judge"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	// A save asks again for what is older than this, and a hover for what is older than an hour.
	afterSave = time.Minute
	hourly    = time.Hour
	// hoverWait is how long a hover waits for a proof state, since no hover can be sent later.
	hoverWait = 300 * time.Millisecond
)

type packageKey struct{ dir, name, version, sum string }

type proofState struct {
	read  time.Time
	stamp string
	// module stamps the files whose overrides the judge doubts.
	module string
	pkg    judge.Package
	linked bool
}

// rattle holds what is known for the .rt files of the open projects.
type rattle struct {
	server   *Server
	client   Connect
	projects map[string]*rtProject
	proofs   map[packageKey]*proofState
	// warm holds the folders to index, true where the proofs are asked for again.
	warm    map[string]bool
	queued  map[packageKey]lock.Package
	loading map[packageKey]bool
	wake    chan struct{}
	// settled is closed and made anew whenever a read ends.
	settled chan struct{}
	mu      sync.Mutex
}

func newRattle(server *Server, client Connect) *rattle {
	return &rattle{
		server: server, client: client, projects: map[string]*rtProject{},
		proofs: map[packageKey]*proofState{}, warm: map[string]bool{},
		queued: map[packageKey]lock.Package{}, loading: map[packageKey]bool{},
		wake: make(chan struct{}, 1), settled: make(chan struct{}), mu: sync.Mutex{},
	}
}

func (r *rattle) project(dir string) *rtProject {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.projects[dir] == nil {
		r.projects[dir] = &rtProject{
			own:      nil,
			memo:     calls.Memo{},
			packages: map[string]*kept{},
			index:    nil,
			dir:      dir,
			lockText: nil,
			rows:     nil,
			mu:       sync.Mutex{}, stale: atomic.Bool{},
		}
	}

	return r.projects[dir]
}

// changed hears of the served files. It only notes what is to do.
func (r *rattle) changed(method, path string) {
	if method == methodFolders {
		r.forget(path)

		return
	}

	if method == methodClose {
		return
	}

	dir, ok := r.server.ProjectDir(fileURI(path))
	if !ok {
		return
	}

	if method != methodChange {
		r.mu.Lock()
		for root, project := range r.projects {
			if _, inside := within(root, path); inside {
				project.stale.Store(true)
			}
		}
		r.mu.Unlock()
	}

	r.mu.Lock()
	r.warm[dir] = r.warm[dir] || method != methodChange
	r.mu.Unlock()

	if method == methodChange {
		r.server.paused("calls", func(context.Context) { r.signal() })

		return
	}

	r.signal()
}

// forget drops what is known of the projects in a folder.
func (r *rattle) forget(folder string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	maps.DeleteFunc(
		r.projects,
		func(dir string, _ *rtProject) bool { return inFolder(folder, dir) },
	)
	maps.DeleteFunc(r.proofs, func(key packageKey, _ *proofState) bool {
		return inFolder(folder, key.dir)
	})
	maps.DeleteFunc(r.warm, func(dir string, _ bool) bool { return inFolder(folder, dir) })
}

func (r *rattle) signal() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// proofsChanged asks the editor to replace what it shows of proofs.
func (s *Server) proofsChanged() {
	s.Refresh("hints")

	if s.walked.Load() {
		s.Refresh(viewPrefix + viewContracts)
	}
}

// run indexes and reads proofs, so that no hover waits for the network.
func (r *rattle) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		}

		r.turn(ctx)
	}
}

func (r *rattle) turn(ctx context.Context) {
	defer r.server.rescue(nil)

	r.mu.Lock()
	warm := maps.Clone(r.warm)
	clear(r.warm)
	r.mu.Unlock()

	for dir, again := range warm {
		older := hourly
		if again {
			older = afterSave
		}

		r.index(dir, older)
	}

	r.load(ctx)
}

// index reads a project's calls and queues the proofs of the packages it calls.
func (r *rattle) index(dir string, older time.Duration) {
	project := r.project(dir)

	project.mu.Lock()
	defer project.mu.Unlock()

	index, err := project.read(r.server.openSources(dir))
	if err != nil {
		return
	}

	for idx := range project.rows {
		row := &project.rows[idx]
		files := project.packages[row.Name+"@"+row.Version]

		if files == nil || !slices.ContainsFunc(index.found.Used, func(used calls.Used) bool {
			return used.Name == row.Name && used.Version == row.Version
		}) {
			continue
		}

		key := packageKey{dir: dir, name: row.Name, version: row.Version, sum: row.SHA256}

		r.mu.Lock()

		state := r.proofs[key]
		if state == nil || state.stamp != files.stamp ||
			time.Since(state.read) > older {
			r.queued[key] = *row
		}
		r.mu.Unlock()
	}
}

// proof answers from memory and queues what is missing or old.
func (r *rattle) proof(dir string, found *called) judge.Answer {
	key := packageKey{
		dir: dir, name: found.row.Name, version: found.row.Version, sum: found.row.SHA256,
	}

	r.mu.Lock()
	state := r.proofs[key]
	current := state != nil && state.stamp == found.stamp && state.module == moduleStamp(dir)

	if (!current || time.Since(state.read) > hourly) && !r.loading[key] {
		r.queued[key] = found.row
		r.signal()
	}
	r.mu.Unlock()

	// A state is never written again, and judging it reads the project, so no lock is held.
	if !current {
		var out judge.Answer

		out.Word, out.Why.Kind = judge.NotKnown, judge.Reading

		return out
	}

	found.linked = state.linked

	return state.pkg.Proof(&found.item)
}

// moduleStamp changes when a file that may override a package is written, added or removed.
func moduleStamp(dir string) string {
	var out []string

	for _, name := range []string{"rtly.lock", "MODULE.bazel", ".rtly/override.bazelrc"} {
		// A link is stamped as it is, since its target may be on another host.
		info, err := os.Lstat( //nolint:gosec // a folder the editor opened
			filepath.Join(dir, filepath.FromSlash(name)),
		)
		if err == nil {
			out = append(out, name+" "+info.ModTime().String()+" "+
				strconv.FormatInt(info.Size(), 10)+"\n")
		}
	}

	return strings.Join(out, "")
}

// load reads the queued proofs with one client, so they share what they ask.
func (r *rattle) load(ctx context.Context) {
	r.mu.Lock()
	jobs := maps.Clone(r.queued)
	clear(r.queued)

	for key := range jobs {
		r.loading[key] = true
	}
	r.mu.Unlock()

	if len(jobs) == 0 {
		return
	}

	// A project that gives no client is tried again at the next hover.
	clients := map[string]*fetch.Client{}
	news := false

	for key, row := range jobs {
		if ctx.Err() != nil {
			break
		}

		client := clients[key.dir]
		if client == nil {
			made, err := r.client(key.dir)
			if err != nil {
				continue
			}

			made.Reuse = true
			client, clients[key.dir] = made, made
		}

		news = r.read(ctx, client, key, &row) || news
	}

	r.mu.Lock()
	for key := range jobs {
		delete(r.loading, key)
	}

	r.settle()
	r.mu.Unlock()

	// Only for what differs: the editor's next question may queue the same read again.
	if news {
		r.server.proofsChanged()
	}
}

// settle wakes those who wait for a read. The lock is held.
func (r *rattle) settle() {
	close(r.settled)
	r.settled = make(chan struct{})
}

// await gives a proof state that is queued or being read a short time to arrive, and tells
// whether it is there.
func (r *rattle) await(ctx context.Context, dir string, found *called) bool {
	key := packageKey{
		dir: dir, name: found.row.Name, version: found.row.Version, sum: found.row.SHA256,
	}
	limit := time.NewTimer(hoverWait)

	defer limit.Stop()

	for {
		r.mu.Lock()
		state := r.proofs[key]
		current := state != nil && state.stamp == found.stamp && state.module == moduleStamp(dir)
		_, queued := r.queued[key]
		pending := queued || r.loading[key]
		settled := r.settled
		r.mu.Unlock()

		if current || !pending {
			return current
		}

		select {
		case <-settled:
		case <-limit.C:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

// read keeps what is known of one package, unless its folder was written during the read,
// and tells whether that differs from what was known.
func (r *rattle) read(
	ctx context.Context,
	client *fetch.Client,
	key packageKey,
	row *lock.Package,
) bool {
	folder := graph.Folder(key.dir, row.Name, row.Version)
	state := &proofState{
		read: time.Now(), stamp: stampOf(folder),
		module: moduleStamp(key.dir), pkg: judge.Package{},
		linked: strings.TrimRight(client.HubURL, "/") == doctor.DefaultAPI,
	}
	state.pkg = judge.Load(fetch.LeaveProject(ctx), client, key.dir, row)

	r.mu.Lock()
	defer r.mu.Unlock()

	news := false

	if stampOf(folder) == state.stamp && ctx.Err() == nil {
		old := r.proofs[key]
		news = old == nil || old.stamp != state.stamp || old.module != state.module ||
			!reflect.DeepEqual(old.pkg, state.pkg)
		r.proofs[key] = state
	}

	delete(r.loading, key)
	r.settle()

	return news
}
