package claims

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/agent"
)

// Binary is a program target of a package.
type Binary struct {
	Dir, Name string
	// Sample is set for a program in a test, example or benchmark folder.
	Sample bool
	// Harness is set for a program a rattle_test runs.
	Harness bool
}

func (b Binary) Label() string { return "//" + b.Dir + ":" + b.Name }

// Path is where Bazel leaves the program, under the workspace.
func (b Binary) Path() string { return path.Join("bazel-bin", b.Dir, b.Name) }

// Querier runs a Bazel command and returns what it prints.
type Querier func(ctx context.Context, root string, args ...string) ([]byte, error)

type queried struct {
	Rule queriedRule `json:"rule"`
}

type queriedRule struct {
	Name      string   `json:"name"`
	RuleClass string   `json:"ruleClass"`
	RuleInput []string `json:"ruleInput"`
}

// Binaries asks Bazel for the program rules of the package in root. A binary that another one is made from,
// such as the input of a strip rule, is not a program of its own.
func Binaries(ctx context.Context, query Querier, root string) ([]Binary, error) {
	comp, err := installed()
	if err != nil {
		return nil, err
	}

	return QueryBinaries(ctx, query, root, comp.flags)
}

// ProjectFlags are what Bazel needs in the user's own project to find Rattle, beside its own files.
func ProjectFlags(root string) ([]string, error) {
	if servedRC(root) && !agent.LocalCompiler() {
		return nil, nil
	}

	comp, err := compilerFor(root)

	return comp.flags, err
}

// QueryBinaries is Binaries with the flags the caller builds with.
func QueryBinaries(
	ctx context.Context,
	query Querier,
	root string,
	flags []string,
) ([]Binary, error) {
	args := slices.Concat(
		[]string{"query", "--keep_going", "--noshow_progress", "--output=streamed_jsonproto"},
		flags,
		[]string{`kind("(_binary|_crate_test) rule$", //...)`},
	)

	out, queryErr := query(ctx, root, args...)

	found, err := readQuery(out)
	if len(found) == 0 && queryErr != nil {
		return nil, queryErr
	}

	return found, err
}

// RepoMapping asks Bazel which repository each name stands for in the root package of root.
func RepoMapping(ctx context.Context, query Querier, root string) (map[string]string, error) {
	comp, err := installed()
	if err != nil {
		return nil, err
	}

	args := slices.Concat([]string{"mod", "dump_repo_mapping"}, comp.flags, []string{""})

	out, err := query(ctx, root, args...)
	if err != nil {
		return nil, err
	}

	var names map[string]string

	err = json.Unmarshal(out, &names)
	if err != nil {
		return nil, fmt.Errorf("read what bazel mod printed: %w", err)
	}

	return names, nil
}

func readQuery(out []byte) ([]Binary, error) {
	var rules []queried

	used, harness := map[string]bool{}, map[string]bool{}
	lines := json.NewDecoder(bytes.NewReader(out))

	for {
		var next queried

		err := lines.Decode(&next)
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, fmt.Errorf("read what bazel query printed: %w", err)
		}

		marks := used
		// A test is no program, and the programs it runs stay ones --bin can name.
		if next.Rule.RuleClass == "_crate_test" {
			marks = harness
		} else {
			rules = append(rules, next)
		}

		for _, input := range next.Rule.RuleInput {
			marks[input] = true
		}
	}

	var found []Binary

	for _, rule := range rules {
		dir, name, ok := strings.Cut(strings.TrimPrefix(rule.Rule.Name, "@@"), ":")
		if !ok || used[rule.Rule.Name] {
			continue
		}

		dir = strings.TrimPrefix(dir, "//")
		found = append(found, Binary{
			Dir: dir, Name: name,
			Sample: sample(dir) || benchmark(dir), Harness: harness[rule.Rule.Name],
		})
	}

	slices.SortFunc(found, func(a, b Binary) int { return strings.Compare(a.Label(), b.Label()) })

	return found, nil
}

func benchmark(dir string) bool {
	return slices.ContainsFunc(strings.Split(dir, "/"), func(part string) bool {
		return part == "bench" || part == "benches" || part == "benchmark"
	})
}

// BuildBinary builds one program with the installed toolchain, whatever the package's override says.
func BuildBinary(ctx context.Context, run Runner, root string, program Binary) error {
	comp, err := installed()
	if err != nil {
		return err
	}

	return run(
		ctx,
		root,
		slices.Concat([]string{"build"}, comp.flags, []string{program.Label()})...)
}
