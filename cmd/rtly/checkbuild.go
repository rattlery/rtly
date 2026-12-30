package main

import (
	"context"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/say"
)

const (
	flagProofs  = "--proofs"
	testsSuffix = ".tests"
	testMarker  = "#[test]"
)

// proofsBefore asks ahead of the build what a plain check will build, and is nil for any other run.
func proofsBefore(ctx context.Context, todo job, flags []string) *proofSet {
	read := todo.read
	if todo.command != cmdCheck || len(read.targets)+len(read.excluded) > 0 || read.option != "" {
		return nil
	}

	found := askProofs(ctx, todo, flags)

	return &found
}

// proofsAfter is what the build checked, asked now where it was not asked ahead of it.
func proofsAfter(
	ctx context.Context, todo job, flags []string, before *proofSet, built *buildRecord,
) proofSet {
	if before == nil {
		found := askProofs(ctx, todo, flags)
		before = &found
	}

	return before.within(built)
}

// narrowed sets what the build takes and gives what was asked ahead of it.
func narrowed(ctx context.Context, deps env, todo job, flags []string) *proofSet {
	found := proofsBefore(ctx, todo, flags)
	narrow(ctx, deps, todo, flags, found)

	return found
}

// narrow sets what the build takes in place of everything. With --proofs that is the libraries and
// programs alone. Without it, only the empty test builds are left out, which Rattle fails on.
func narrow(ctx context.Context, deps env, todo job, flags []string, found *proofSet) {
	if found == nil || found.unknown != nil {
		return
	}

	names := slices.Clone(found.checked)
	if todo.read.proofsOnly {
		// Naming these would build what //... passes over.
		names = slices.DeleteFunc(names, func(name string) bool { return found.why[name] != "" })
		for _, one := range found.left {
			name, _, _ := strings.Cut(one, " (")
			names = append(names, name)
		}

		todo.read.only = names

		return
	}

	if len(todo.extra) > 0 {
		return
	}

	bare := slices.DeleteFunc(names, func(name string) bool {
		return !testless(todo.root, found.files[name])
	})
	if left := emptyTests(ctx, todo, flags, bare); len(left) > 0 {
		todo.read.only = []string{dashes, everything}
		for _, target := range left {
			todo.read.only = append(todo.read.only, "-"+target)
		}

		say.Printf(deps.stdout, "No tests in %s, so only proofs are checked there.\n", some(bare))
	}
}

// testless tells that no source of a crate holds a test. A source that cannot be read may.
func testless(root string, sources []string) bool {
	return len(sources) > 0 && !slices.ContainsFunc(sources, func(label string) bool {
		file := filepath.Join(root, filepath.FromSlash(labelPath(label)))
		text, err := os.ReadFile(file) //nolint:gosec // a source of the project being checked

		return err != nil || strings.Contains(string(text), testMarker)
	})
}

// emptyTests are the tests of the crates and the harnesses they build. The crate itself depends
// on its test build, so leaving out all that depends on it would leave out the crate.
func emptyTests(ctx context.Context, todo job, flags, bare []string) []string {
	if len(bare) == 0 {
		return nil
	}

	quoted := make([]string, 0, len(bare))
	for _, name := range bare {
		quoted = append(quoted, regexp.QuoteMeta(name+testsSuffix))
	}

	run, faked := ctx.Value(builderKey{}).(builder)
	if !faked {
		run = ownBazel(nil)
	}

	out, err := run.query(ctx, todo.root, slices.Concat(
		[]string{"query", noProgress, "--output=label"},
		flags,
		[]string{`let t = attr("crate", "^(` + strings.Join(quoted, "|") + `)$", //...) in ` +
			`$t + attr("generator_function", "^rattle_test$", deps($t, 1))`},
	)...)
	if err != nil {
		return nil
	}

	return strings.Fields(string(out))
}

// labelPath is the path below the project of a file that a label such as //a:src/b.rt names.
func labelPath(label string) string {
	pkg, name, _ := strings.Cut(strings.TrimPrefix(label, "//"), ":")

	return path.Join(pkg, name)
}

// sourcesOf are the Rattle and AnTT files a rule names in any of its attributes.
func sourcesOf(set map[string]ruleAttribute) []string {
	var found []string

	for _, name := range slices.Sorted(maps.Keys(set)) {
		for _, value := range append(set[name].StringListValue, set[name].StringValue) {
			if strings.HasPrefix(value, "//") &&
				(strings.HasSuffix(value, ".rt") || strings.HasSuffix(value, anttSuffix)) {
				found = append(found, value)
			}
		}
	}

	return found
}

// checkedFiles are the files whose proofs the build checked, never nil.
func (p proofSet) checkedFiles() []string {
	found := []string{}

	for _, name := range p.checked {
		for _, label := range p.files[name] {
			found = append(found, labelPath(label))
		}
	}

	slices.Sort(found)

	return slices.Compact(found)
}
