package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/login"
	"github.com/rattlery/rtly/internal/ownerkey"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
)

const (
	alreadyOut    = "already published"
	toPublish     = "to publish"
	published     = "published"
	logUnchecked  = "published, but the log check failed"
	cannotPublish = "cannot publish"
	notTried      = "not tried"
	statusKey     = "status"
)

type localPackage struct {
	stop              error
	dir, name, module string
	// shown is the digest of what the question listed, said the warnings that go with it.
	shown, said, status string
	needs               []string
	packed              pack.Result
	public              bool
}

func (p *localPackage) taken() bool {
	var refused takenError

	return errors.As(p.stop, &refused)
}

// blocks tells whether what needs p has to wait for it. One with an incomplete rattlery.json is
// left out of what needs it instead.
func (p *localPackage) blocks() bool {
	_, wrong := siblingIn(p.dir)

	return wrong == "" && !p.taken()
}

// spec is empty where the folder cannot be packed.
func (p *localPackage) spec() string {
	if p.packed.Version == "" {
		return ""
	}

	return p.name + "@" + p.packed.Version
}

func (p *localPackage) title() string {
	return strings.TrimSpace(p.name + " " + p.packed.Version)
}

type (
	runnerKey struct{}
	shownKey  struct{}
)

// shownOf is the digest publish --all listed, empty for a single publish.
func shownOf(ctx context.Context) string {
	if shown, ok := ctx.Value(shownKey{}).(string); ok {
		return shown
	}

	return ""
}

func sameAsListed(ctx context.Context, packed *pack.Result) error {
	shown := shownOf(ctx)
	if shown == "" || len(packed.Archive) == 0 {
		return nil
	}

	sum, _, err := ownerkey.ArchiveSum(packed.Archive)
	if err == nil && sum == shown {
		return nil
	}

	return refuse("nothing was uploaded: the files changed after they were listed. " +
		"Run the publish again")
}

func thisRun(deps env, inCI bool) publishRun {
	return publishRun{
		ci: inCI, gitlab: os.Getenv("GITLAB_CI") != "", archive: false, signed: false,
		elsewhere: !deps.canPublish,
	}
}

// runnerFor keeps one login for every package of publish --all.
func runnerFor(ctx context.Context, deps env) *login.Login {
	if runner, ok := ctx.Value(runnerKey{}).(*login.Login); ok {
		return runner
	}

	return newLogin(deps.client, deps.stdout)
}

type notAllError struct {
	first         error
	failed, total int
}

func (e *notAllError) Error() string {
	return fmt.Sprintf("%d of %s were not published", e.failed, packageCount(e.total))
}

func (e *notAllError) Unwrap() error { return e.first }

type stoppedError struct {
	cause error
	left  int
}

func (e *stoppedError) Error() string {
	if errors.Is(e.cause, hub.ErrLimit) {
		return fmt.Sprintf("stopped at the hub's limit with %s left to publish: "+
			"a rerun carries on where it stopped", packageCount(e.left))
	}

	return fmt.Sprintf("stopped, so %s not tried", wereNot(e.left))
}

func (e *stoppedError) Unwrap() error { return e.cause }

func wereNot(count int) string {
	if count == 1 {
		return "1 package was"
	}

	return packageCount(count) + " were"
}

func publishAll(ctx context.Context, deps env, args []string) error {
	rest := slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == flagAll })

	opts, ok := parsePublish(rest)
	if !ok || opts.bundle != nil {
		return usageError(publishUsage)
	}

	err := needFolder(opts.dir)
	if err != nil {
		return err
	}

	ctx, run := withSiblings(ctx)
	run.all = true
	keep := map[string]bool{}

	defer run.restore(deps, keep)

	found, err := localPackages(ctx, deps, opts.dir)
	if err != nil {
		return err
	}

	opts.inCI = login.InCI(os.Getenv)

	err = planAll(ctx, deps, &opts, found)
	if err != nil {
		return err
	}

	if opts.dryRun {
		return sayOrder(ctx, deps, &opts, found)
	}

	ctx, err = askOnce(ctx, deps, &opts, found)
	if err != nil {
		return err
	}

	warnMemory(ctx, deps, dirsToPublish(found)...)

	err = publishEach(ctx, deps, found, opts.inCI)
	keepStated(keep, found)

	return err
}

func dirsToPublish(found []*localPackage) []string {
	var dirs []string

	for _, one := range found {
		if one.status == toPublish {
			dirs = append(dirs, one.dir)
		}
	}

	return dirs
}

// keepStated marks the folders whose rattlery.json is now the published one.
func keepStated(keep map[string]bool, found []*localPackage) {
	for _, one := range found {
		if one.status == published || one.status == alreadyOut || one.status == logUnchecked {
			keep[one.dir] = true
		}
	}
}

// planAll settles for each package what a publish of it would do, before anything is sent.
func planAll(ctx context.Context, deps env, opts *publishOpts, found []*localPackage) error {
	lost := map[string]bool{}

	for _, one := range found {
		if !one.public {
			checkLocal(ctx, deps, opts, one)
		}

		if ctx.Err() != nil {
			return &stoppedError{cause: ctx.Err(), left: len(found)}
		}

		needed := slices.IndexFunc(one.needs, func(name string) bool { return lost[name] })

		switch {
		case one.public:
			one.status = alreadyOut
		case needed >= 0:
			one.status = "skipped, needs " + one.needs[needed]
			lost[one.name] = true
		case one.stop != nil:
			one.status = cannotPublish
			// The hub holds that version, so what needs it can still go out.
			lost[one.name] = one.blocks()
		default:
			one.status = toPublish
		}

		if one.status == toPublish {
			spec := one.name + "@" + one.packed.Version
			siblingsOf(ctx).built[spec] = manifest.Hash(one.packed.Manifest)
		}
	}

	return nil
}

// checkLocal runs what a publish of one package checks before it asks.
func checkLocal(ctx context.Context, deps env, opts *publishOpts, one *localPackage) {
	sayPackageOverrides(say.Safe(deps.errlog.Writer()), one.dir)

	var said strings.Builder

	quiet := deps
	quiet.stdout = &said

	packed, err := prepare(ctx, quiet, &publishOpts{
		bundle: nil, confirm: "", dir: one.dir, yes: true, inCI: opts.inCI, dryRun: false,
	})

	// A dry run only warns of what this machine lacks, since CI can publish.
	var blocked blockedError
	if opts.dryRun && errors.As(err, &blocked) {
		err = nil

		var rest blockedError

		for _, blocker := range blocked {
			if errors.Is(blocker, errUnsupported) || errors.Is(blocker, claims.ErrNoPrograms) ||
				noToolchain(blocker) {
				warn(quiet, []string{strings.TrimSuffix(blocker.Error(), ".")})
			} else {
				rest = append(rest, blocker)
			}
		}

		if len(rest) > 0 {
			err = rest
		}
	}

	// Many packages are checked in one run, so each warning names its own.
	one.said = strings.ReplaceAll(said.String(), "Warning: ", "Warning: "+one.name+": ")
	one.stop = err

	if packed.Version != "" {
		one.packed = packed
	}

	if err == nil {
		one.shown, _, one.stop = ownerkey.ArchiveSum(one.packed.Archive)
	}
}

// askOnce asks and signs in once for all the packages that will go out.
func askOnce(
	ctx context.Context, deps env, opts *publishOpts, found []*localPackage,
) (context.Context, error) {
	todo := sayUnpublishable(deps, found)

	err := confirmedAll(opts.confirm, todo)
	if err != nil || len(todo) == 0 {
		return ctx, err
	}

	err = consent(deps, opts, todo)
	if err != nil {
		return ctx, err
	}

	runner := newLogin(deps.client, deps.stdout)

	if !opts.inCI {
		_, err = signIn(ctx, runner)
		if err != nil {
			return ctx, err
		}
	}

	return context.WithValue(ctx, runnerKey{}, runner), nil
}

// sayUnpublishable says what stops a package, and returns those that will go out.
func sayUnpublishable(deps env, found []*localPackage) []*localPackage {
	var todo []*localPackage

	for _, one := range found {
		if one.status == toPublish {
			todo = append(todo, one)
		}

		if one.status == cannotPublish {
			sayStopped(deps, one)
		}
	}

	return todo
}

func consent(deps env, opts *publishOpts, todo []*localPackage) error {
	if !opts.yes && !opts.inCI {
		return confirmAll(deps, todo)
	}

	for _, one := range todo {
		say.Printf(deps.stdout, "%s", one.said)
	}

	return nil
}

func sayStopped(deps env, one *localPackage) {
	say.Printf(deps.stdout, "%s", one.said)
	deps.errlog.Println(
		"rtly: " + one.title() + ": " + withFix(
			one.stop,
			thisRun(deps, login.InCI(os.Getenv)),
		).Error(),
	)
}

// confirmedAll holds --confirm against every name@version that would go out.
func confirmedAll(confirmed string, todo []*localPackage) error {
	if confirmed == "" {
		return nil
	}

	specs := make([]string, 0, len(todo))
	for _, one := range todo {
		specs = append(specs, one.spec())
	}

	want := strings.Split(strings.ReplaceAll(confirmed, " ", ""), ",")

	slices.Sort(specs)
	slices.Sort(want)

	if slices.Equal(specs, want) {
		return nil
	}

	return refuse("nothing was uploaded: this would publish " +
		cmp.Or(strings.Join(specs, ","), "nothing") + ", not the confirmed " + confirmed)
}

func localPackages(ctx context.Context, deps env, dir string) ([]*localPackage, error) {
	if dir == "." {
		top, err := pack.Git(ctx, dir, "rev-parse", "--show-cdup")
		if err == nil {
			dir = cmp.Or(strings.TrimSpace(string(top)), ".")
		}
	}

	folders, err := sourceFolders(ctx, dir)
	if err != nil {
		return nil, err
	}

	if len(folders) == 0 {
		return nil, usageError("no folder with both " + moduleFile + " and " + pack.ManifestFile +
			" in " + dir + withoutModule(ctx, dir))
	}

	found := make([]*localPackage, 0, len(folders))
	for _, folder := range folders {
		found = append(found, readLocal(ctx, deps, folder))
	}

	err = oneFolderEach(found)
	if err != nil {
		return nil, err
	}

	return inOrder(deps, found), nil
}

// withoutModule names a package that publish --all passes over, and the two ways to publish it.
func withoutModule(ctx context.Context, top string) string {
	files, err := repoFiles(ctx, top)
	if err != nil {
		return ""
	}

	for _, file := range files {
		folder := path.Dir(file)
		if path.Base(file) != pack.ManifestFile || folder == "." {
			continue
		}

		full := filepath.ToSlash(filepath.Join(top, filepath.FromSlash(folder)))

		return "; " + full + " has " + pack.ManifestFile + " but no " + moduleFile +
			": publish it alone with rtly publish " + full + ", or publish the root as one package"
	}

	return ""
}

// sourceFolders leaves out what git ignores and what rtly vendor wrote.
func sourceFolders(ctx context.Context, top string) ([]string, error) {
	files, err := repoFiles(ctx, top)
	if err != nil {
		return nil, err
	}

	var folders []string

	for _, file := range files {
		folder := path.Dir(file)
		vendored := strings.Contains("/"+folder+"/", "/"+fetch.VendorPath+"/")
		full := filepath.Join(top, filepath.FromSlash(folder))

		if path.Base(file) == pack.ManifestFile && !vendored && bazel.IsProject(full) {
			folders = append(folders, full)
		}
	}

	slices.Sort(folders)

	// git lists an unmerged file once for each side.
	return slices.Compact(folders), nil
}

// repoFiles walks the folder where git cannot list it.
func repoFiles(ctx context.Context, top string) ([]string, error) {
	out, err := pack.Git(ctx, top, "ls-files", "-z", "-co", "--exclude-standard")
	if err == nil {
		return strings.Split(string(out), "\x00"), nil
	}

	var files []string

	err = fs.WalkDir(os.DirFS(top), ".", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() && name != "." && strings.HasPrefix(entry.Name(), ".") {
			return fs.SkipDir
		}

		files = append(files, name)

		return err
	})
	if err != nil {
		return nil, fmt.Errorf("look for packages: %w", err)
	}

	return files, nil
}

// oneFolderEach refuses two folders with one package name: the first would take the version.
func oneFolderEach(found []*localPackage) error {
	seen := map[string]*localPackage{}

	for _, one := range found {
		name := strings.ToLower(one.name)
		if other, ok := seen[name]; ok {
			return refuse("nothing was sent: " + filepath.ToSlash(other.dir) + " and " +
				filepath.ToSlash(one.dir) + " are both " + one.name +
				": rename one or remove its " + pack.ManifestFile)
		}

		seen[name] = one
	}

	return nil
}

func readLocal(ctx context.Context, deps env, dir string) *localPackage {
	fetchDepsAlone(ctx, deps, cmdPublish, dir)
	// The check of each package states them again, and stops on what fails there.
	_, _ = stateSiblings(ctx, deps, dir) //nolint:errcheck // see above

	module := bazel.ReadModule(bazel.WholeModule(dir))

	var none pack.Result

	found := &localPackage{
		packed: none, dir: dir, name: "", module: module.Repo,
		needs: pack.DepNames(dir), public: false,
		shown: "", said: "", status: "", stop: nil,
	}

	for _, dep := range module.Deps {
		found.needs = append(found.needs, cmp.Or(bazel.PackageName(dep.Name), dep.Name))
	}

	packed, err := pack.Pack(dir)
	if err != nil {
		var stated struct {
			Name string `json:"name"`
		}

		raw, readErr := pack.ReadManifest(dir)
		if readErr == nil && json.Unmarshal(raw, &stated) == nil {
			found.name = lock.Moved(stated.Name)
		}

		found.name = cmp.Or(found.name, filepath.ToSlash(dir))

		return found
	}

	asReleased(ctx, deps, dir, &packed)
	found.packed, found.name = packed, packed.Name
	sum, _, err := ownerkey.ArchiveSum(packed.Archive)
	found.public = err == nil && askReleased(ctx, deps, packed.Name, packed.Version).SHA256 == sum

	return found
}

// inOrder puts each package after the ones beside it that it needs, and keeps only those in needs.
func inOrder(deps env, found []*localPackage) []*localPackage {
	byName := map[string]*localPackage{}
	for _, one := range found {
		byName[one.name] = one

		if one.module != "" {
			byName[one.module] = one
		}
	}

	out := make([]*localPackage, 0, len(found))
	seen, open := map[*localPackage]bool{}, map[*localPackage]bool{}

	var visit func(*localPackage)

	visit = func(one *localPackage) {
		if seen[one] {
			return
		}

		seen[one], open[one] = true, true
		defer delete(open, one)

		var needs []string

		for _, name := range one.needs {
			if dep, ok := byName[name]; ok && dep != one {
				if open[dep] {
					warn(deps, []string{dep.name + " and " + one.name +
						" need each other, so one is published before what it needs"})
				}

				visit(dep)

				needs = append(needs, dep.name)
			}
		}

		slices.Sort(needs)
		one.needs = slices.Compact(needs)
		out = append(out, one)
	}

	for _, one := range found {
		visit(one)
	}

	return out
}

func sayOrder(ctx context.Context, deps env, opts *publishOpts, found []*localPackage) error {
	deps.put("dry_run", true)
	rows := sayChecked(ctx, deps, opts, found)
	warnConfirmAll(deps, opts.confirm, found)
	say.Printf(deps.stdout, "Publish order:\n")

	var first error

	failed := 0

	for at, one := range found {
		sayPlanned(deps, at+1, one, rows[at])

		// As a single dry run does, a used version only foretells the refusal.
		if one.status != toPublish && !one.public && !one.taken() {
			failed++
			first = cmp.Or(first, one.stop)
		}
	}

	say.Printf(deps.stdout, "Dry run: nothing was sent.\n")

	if failed > 0 {
		return &notAllError{first: first, failed: failed, total: len(found)}
	}

	return nil
}

func warnConfirmAll(deps env, confirmed string, found []*localPackage) {
	var todo []*localPackage

	var specs []string

	for _, one := range found {
		if one.status == toPublish {
			todo = append(todo, one)
			specs = append(specs, one.spec())
		}
	}

	if confirmedAll(confirmed, todo) != nil {
		warn(deps, []string{
			otherConfirm(confirmed, cmp.Or(strings.Join(specs, ","), "what would go out")),
		})
	}
}

// sayChecked shows each package as its own dry run does, and returns what that adds to its row.
func sayChecked(
	ctx context.Context, deps env, opts *publishOpts, found []*localPackage,
) []map[string]any {
	rows := make([]map[string]any, len(found))

	for place, one := range found {
		rows[place] = map[string]any{}

		if one.status == cannotPublish {
			sayStopped(deps, one)

			continue
		}

		var said strings.Builder

		each, single := deps, *opts
		each.stdout = replyInto(&said, rows[place])
		single.dir = one.dir

		// planAll has already settled what stops a package.
		_ = dryShow(ctx, each, &single) //nolint:errcheck // see above

		say.Printf(deps.stdout, "%s (%s)\n%s\n", one.title(), filepath.ToSlash(one.dir),
			strings.ReplaceAll(said.String(), "Warning: ", "Warning: "+one.name+": "))
	}

	return rows
}

func sayPlanned(deps env, place int, one *localPackage, row map[string]any) {
	line := fmt.Sprintf("%d. %s (%s)", place, one.title(), filepath.ToSlash(one.dir))
	row[keyName], row[cmdVersion], row[statusKey] = one.name, one.packed.Version, one.status
	row["dir"] = filepath.ToSlash(one.dir)

	if len(one.needs) > 0 {
		line += ", needs " + strings.Join(one.needs, ", ")
	}

	if one.status != toPublish {
		line += ": " + one.status
	}

	if one.status == cannotPublish {
		row[keyError] = one.stop.Error()
	}

	say.Printf(deps.stdout, "%s\n", line)
	deps.add(packagesKey, row)
}

func confirmAll(deps env, todo []*localPackage) error {
	for _, one := range todo {
		say.Printf(deps.stdout, "%s (%s)\n", one.title(), filepath.ToSlash(one.dir))

		for _, file := range one.packed.Files {
			say.Printf(deps.stdout, "%10d  %s\n", file.Size, file.Path)
		}

		if one.packed.Description != "" {
			say.Printf(deps.stdout, "Description: %s\n", one.packed.Description)
		}

		sayDeps(deps.stdout, one.packed.Deps)

		if claimed := claimCount(one.dir); claimed != "" {
			say.Printf(deps.stdout, "%s\n", claimed)
		}

		say.Printf(deps.stdout, "%s", one.said)
	}

	question := "Publish these " + packageCount(len(todo))
	if _, yes := askPublish(deps.stdin, deps.stdout, question); !yes {
		return errAborted
	}

	return nil
}

type tally struct {
	first, halt  error
	lost         map[string]bool
	failed, left int
}

func publishEach(ctx context.Context, deps env, found []*localPackage, inCI bool) error {
	sum := tally{first: nil, halt: nil, lost: map[string]bool{}, failed: 0, left: 0}
	summary := make([]string, 0, len(found))

	for _, one := range found {
		row := map[string]any{keyName: one.name, cmdVersion: one.packed.Version}
		status := sum.settle(ctx, rowed(deps, row), one, row, inCI)
		row[statusKey] = status
		one.status = status

		if status == published || status == logUnchecked {
			siblingsOf(ctx).uploaded[one.name+"@"+one.packed.Version] = true
		}

		summary = append(summary, one.title()+": "+status)

		deps.add(packagesKey, row)
	}

	say.Printf(deps.stdout, "\nSummary:\n  %s\n", strings.Join(summary, "\n  "))

	switch {
	case sum.halt != nil:
		return &stoppedError{cause: sum.halt, left: sum.left}
	case sum.failed > 0:
		return &notAllError{first: sum.first, failed: sum.failed, total: len(found)}
	default:
		return nil
	}
}

// settle publishes one package where the run still can, and returns what the summary says of it.
func (t *tally) settle(
	ctx context.Context, deps env, one *localPackage, row map[string]any, inCI bool,
) string {
	if t.halt == nil {
		t.halt = ctx.Err()
	}

	needed := slices.IndexFunc(one.needs, func(name string) bool { return t.lost[name] })

	switch {
	case one.public:
		return one.status
	case one.status == cannotPublish:
		t.lost[one.name] = one.blocks()
		t.failed++
		t.first = cmp.Or(t.first, one.stop)
		row[keyError] = one.stop.Error()

		return one.status
	case one.status == toPublish && t.halt != nil:
		t.failed++
		t.left++

		return notTried
	case needed >= 0:
		t.lost[one.name] = true
		t.failed++

		return "skipped, needs " + one.needs[needed]
	case one.status != toPublish:
		t.lost[one.name] = true
		t.failed++

		return one.status
	default:
		return t.publish(ctx, deps, one, row, inCI)
	}
}

func (t *tally) publish(
	ctx context.Context, deps env, one *localPackage, row map[string]any, inCI bool,
) string {
	status, err := publishOne(ctx, deps, one, inCI)
	if err == nil {
		return status
	}

	t.lost[one.name] = true
	t.first = cmp.Or(t.first, err)
	row[keyError] = err.Error()

	deps.errlog.Println("rtly: " + one.title() + ": " + withFix(err, thisRun(deps, inCI)).Error())

	// An answer that fails a check stops the run, whatever else failed before it.
	if exitCode(err, exitRefused) == exitVerify {
		t.halt = err
	}

	if errors.Is(err, hub.ErrLimit) {
		t.halt = err
		t.left++
	}

	if _, unlogged := errors.AsType[*receiptError](err); unlogged {
		return logUnchecked
	}

	t.failed++

	return status
}

// rowed sends what one publish reports in JSON to that package's own row.
func rowed(deps env, row map[string]any) env {
	if out, ok := deps.stdout.(replyWriter); ok {
		deps.stdout = replyWriter{Writer: out.Writer, reply: row}
	}

	return deps
}

// publishOne returns what the summary says of the package.
func publishOne(ctx context.Context, deps env, one *localPackage, inCI bool) (string, error) {
	say.Printf(deps.stdout, "\nPublishing %s (%s)\n", one.title(), filepath.ToSlash(one.dir))

	ctx = context.WithValue(ctx, shownKey{}, one.shown)
	warnings, err := publishProject(ctx, deps, &publishOpts{
		bundle: nil, confirm: one.spec(), dir: one.dir, yes: true, inCI: inCI, dryRun: false,
	})
	sayFork(deps, one.dir, warnings)

	if err != nil {
		return "failed", err
	}

	if out, ok := deps.stdout.(replyWriter); ok && out.reply["already_published"] != nil {
		return alreadyOut, nil
	}

	return published, nil
}
