package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

// wiring holds what rtly add may still write into a BUILD file once all of it went well.
type wiring struct {
	examples    map[string]string
	to          string
	added       []wanted
	failed      []error
	looked      time.Duration //exhaustruct:optional
	asked, done bool
}

type wanted struct {
	name, hint string
	unread     error
	labels     []string
}

type notWiredError string

func (e notWiredError) Error() string { return string(e) }

var (
	errNoPick    = errors.New("no single target to pick")
	errNoModule  = errors.New("there is no MODULE.bazel here")
	errNoTo      = errors.New("no target given")
	errNoLibrary = errors.New("it has no rattle_library to depend on")
	errNoTarget  = errors.New("no Rattle target")
)

type wiringKey struct{}

// addSpecs takes --to and the old wait flags out of args and remembers where packages are to go.
func addSpecs(ctx context.Context, args []string) (context.Context, []string, error) {
	asked := slices.ContainsFunc(args, func(arg string) bool {
		return arg == flagTo || strings.HasPrefix(arg, flagTo+"=")
	})

	args, target, err := takeFlag(args, flagTo)
	if err != nil {
		return ctx, nil, err
	}

	specs, err := dropWaitFlags(cmdAdd, args)
	if err == nil && target != "" {
		err = knownTarget(target)
	}

	plan := &wiring{
		to:       target,
		asked:    asked,
		done:     false,
		added:    nil,
		failed:   nil,
		examples: map[string]string{},
	}

	return context.WithValue(ctx, wiringKey{}, plan), specs, err
}

// knownTarget stops a mistyped --to before anything changes.
func knownTarget(typed string) error {
	if !bazel.IsProject(".") {
		return fmt.Errorf("%w for %s %s, so nothing was changed", errNoModule, flagTo, typed)
	}

	label := claims.TargetLabel(typed)

	var here []string

	for _, one := range claims.Targets(".") {
		if one.Label == label {
			return nil
		}

		here = append(here, one.Label+" ("+one.File+")")
	}

	list := "There is no Rattle target in a BUILD file here: write one first."
	if len(here) > 0 {
		list = "Run it again with one of: " + strings.Join(here, ", ") + "."
	}

	return fmt.Errorf("%w %s in a BUILD file, so nothing was changed. %s", errNoTarget, label, list)
}

// sayTestTarget names the one test target a dev package can go to.
func sayTestTarget(ctx context.Context, deps env, wish *wiring, one wanted) {
	if wish.asked || !isDev(ctx) || len(one.labels) == 0 {
		return
	}

	tests := slices.DeleteFunc(claims.Targets("."), func(t claims.Target) bool { return !t.Test })
	if len(tests) != 1 {
		return
	}

	plan, err := claims.PlanDeps(".", tests[0], one.labels)
	if err == nil && isLibrary(plan.Into) {
		say.Printf(
			deps.stdout,
			"To use it in the tests in %s, add it without --dev, since Bazel builds %s "+
				"with the library %s and your users need it too: rtly add %s --to %s\n",
			tests[0].File,
			tests[0].Label,
			plan.Into,
			one.name,
			tests[0].Label,
		)

		return
	}

	say.Printf(deps.stdout, "To use it in the tests, %s in %s: rtly add --dev %s --to %s\n",
		tests[0].Label, tests[0].File, one.name, tests[0].Label)
}

func isLibrary(label string) bool {
	libs, err := claims.Libraries(".")

	return err == nil && slices.Contains(libs, label)
}

func dependent(ctx context.Context) string {
	if isDev(ctx) {
		return "a target that only your tests use (never a library)"
	}

	return yourTarget
}

// useOrWire keeps an added package for wireAdded, or says how to use it.
func useOrWire(ctx context.Context, deps env, res *fetch.Result) {
	plan, ok := ctx.Value(wiringKey{}).(*wiring)
	if !ok || !bazel.IsProject(".") {
		printUseHint(deps, res)

		return
	}

	var hint bytes.Buffer

	example := codeExample(ctx, deps, res, &plan.looked)
	reportLabel(&hint, res, example, dependent(ctx))

	plan.examples[res.Name] = example

	owner, name := lock.SplitName(res.Name)

	libs, err := claims.Libraries(filepath.Join(packagesDir, owner, name, res.Version))
	for i := range libs {
		libs[i] = "@" + res.ModuleName() + libs[i]
	}

	plan.added = append(plan.added, wanted{
		name: res.Name, hint: hint.String(), unread: err, labels: libs,
	})
}

// wireAnyway wires a package that stays added although a later step failed.
func wireAnyway(ctx context.Context, deps env, kind addKind, failed error) error {
	if failed != nil && kind == addDirect && !isDry(ctx) {
		wireAdded(ctx, deps)
	}

	return failed
}

// wireAdded writes each added package into the deps of one target, where it is clear which.
func wireAdded(ctx context.Context, deps env) {
	plan, ok := ctx.Value(wiringKey{}).(*wiring)
	if !ok || plan.done {
		return
	}

	plan.done = true

	if plan.asked && len(plan.added) == 0 {
		plan.fail(ctx, "the package", errNoModule)
	}

	for _, one := range plan.added {
		err := wireOne(ctx, deps, plan, one)
		if err == nil {
			sayInCode(deps.stdout, one.name, plan.examples[one.name])

			continue
		}

		if plan.asked {
			plan.fail(ctx, one.name, err)
		}

		say.Printf(deps.stdout, "%s", one.hint)
		sayTestTarget(ctx, deps, plan, one)
	}
}

func (w *wiring) fail(ctx context.Context, name string, why error) {
	added, done := "was added", "was not done"
	if isDry(ctx) {
		added, done = "would be added", "would not be done"
	}

	w.failed = append(w.failed, notWiredError(fmt.Sprintf(
		"%s %s, but %s %s %s: %s", name, added, flagTo, w.to, done, why)))
}

// notWired says why --to was not honoured.
func notWired(ctx context.Context) error {
	plan, ok := ctx.Value(wiringKey{}).(*wiring)
	if !ok {
		return nil
	}

	return errors.Join(plan.failed...)
}

func wireOne(ctx context.Context, deps env, wish *wiring, one wanted) error {
	target, err := pickTarget(ctx, wish, one)
	if err != nil {
		return err
	}

	plan, err := claims.PlanDeps(".", target, one.labels)
	if err == nil && !isDry(ctx) {
		err = plan.Write()
	}

	if err != nil {
		if !wish.asked {
			say.Printf(deps.stdout, "Left %s as it is: %s.\n", target.Label,
				strings.TrimSuffix(err.Error(), "."))
		}

		return err //nolint:wrapcheck // worded by claims
	}

	if len(plan.Added) == 0 {
		say.Printf(deps.stdout, "%s already has %s in its %s.\n",
			plan.Into, strings.Join(one.labels, ", "), plan.Attr)
	}

	for _, dep := range plan.Added {
		deps.add("wired", wiredJSON(dep))

		verb, where := "", dep.Target
		if isDry(ctx) {
			verb = would(ctx, "Added") + " to "
		}

		if dep.Attr != "deps" {
			where = "the " + dep.Attr + " of " + dep.Target
		}

		say.Printf(
			deps.stdout,
			"  %s%s line %d: %q in %s\n",
			verb,
			dep.File,
			dep.Line,
			dep.Label,
			where,
		)
	}

	sayDevLibrary(ctx, deps, one.name, plan.Into, plan.Attr, plan.Added)

	return nil
}

func sayDevLibrary(
	ctx context.Context, deps env, name, into, attr string, added []claims.Dep,
) {
	if !isDev(ctx) || len(added) == 0 || !isLibrary(into) {
		return
	}

	if attr == "test_deps" {
		say.Printf(
			deps.stdout,
			"Warning: Bazel builds the tests of %s with it, and people who use your package "+
				"do not get a dev dependency, so their build would stop. Before you publish, "+
				"run: rtly add %s\n",
			into, name,
		)

		return
	}

	say.Printf(
		deps.stdout,
		"Warning: %s is a library, and people who use your package do not get a dev dependency.\n",
		into,
	)
}

// pickTarget gives the target that --to names, or the only one there is.
func pickTarget(ctx context.Context, wish *wiring, one wanted) (claims.Target, error) {
	if wish.asked {
		return namedTarget(wish.to, one)
	}

	// A dev package in the only library would break it for its users.
	if len(one.labels) == 1 && !isDev(ctx) {
		targets := slices.DeleteFunc(
			claims.Targets("."),
			func(t claims.Target) bool { return t.OfCrate },
		)
		if len(targets) == 1 {
			return targets[0], nil
		}
	}

	return claims.Target{}, errNoPick //nolint:exhaustruct // none is what an error comes with
}

func namedTarget(typed string, one wanted) (claims.Target, error) {
	var none claims.Target

	switch {
	case typed == "":
		return none, errNoTo
	case one.unread != nil:
		return none, one.unread
	case len(one.labels) == 0:
		return none, errNoLibrary
	}

	label := claims.TargetLabel(typed)
	targets := claims.Targets(".")

	found := slices.IndexFunc(targets, func(t claims.Target) bool { return t.Label == label })
	if found < 0 {
		return none, fmt.Errorf("%w %s in a BUILD file", errNoTarget, label)
	}

	return targets[found], nil
}

// unwire takes the packages that MODULE.bazel no longer declares out of the plain deps lists.
func unwire(deps env, before lock.File, names []string) {
	slices.Sort(names)

	for _, name := range slices.Compact(slices.Clone(names)) {
		row, found := before.Find(name)
		if !found || len(bazel.Uses(".", row.ModuleName())) == 0 {
			continue
		}

		dropped, err := claims.DropDeps(".", row.ModuleName())
		sayDropped(deps, dropped, err)
	}
}

func sayDropped(deps env, dropped []claims.Dep, err error) {
	if err != nil {
		for line := range strings.SplitSeq(err.Error(), "\n") {
			say.Printf(deps.stdout, "Warning: %s.\n", line)
		}
	}

	for _, dep := range dropped {
		deps.add("unwired", wiredJSON(dep))
		say.Printf(deps.stdout, "Removed from %s line %d, in the %s of %s: %q\n",
			dep.File, dep.Line, dep.Attr, dep.Target, dep.Label)
	}
}

func wiredJSON(dep claims.Dep) map[string]any {
	return map[string]any{
		keyFile: dep.File, "line": dep.Line, "target": dep.Target, "label": dep.Label,
	}
}
